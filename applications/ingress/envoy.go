package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/lua/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/router/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	_ "github.com/envoyproxy/go-control-plane/envoy/extensions/string_matcher/lua/v3"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	transport "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

// Real cluster names always include a namespace, service and port.
// This name deliberately has no CDS entry so Envoy returns 500 for its share.
const invalidBackend = "invalid-backend"

type backend struct {
	grant   *serviceRef
	filters []gw.HTTPRouteFilter
	name    string
	targets []object
	local   map[string][]object
}

type rule struct {
	regex                   bool
	timeout, backendTimeout time.Duration
	method                  bool
	headers, query          []object
	filters                 []gw.HTTPRouteFilter
	path                    string
	exact                   bool
	backends                []backend
	weights                 []int32
}

type site struct {
	sni       []string // TLS passthrough
	transport string
	port      int32 // HTTP port, defaults to 80
	secret    string
	host      string
	rules     []rule
	tls       bool
	leaf      *x509.Certificate
	cert, key []byte
}

type machine map[string][]site // address -> virtual hosts

func socket(ip string, port int32) object {
	return object{"socket_address": object{"address": ip, "port_value": port}}
}

func (r rule) route(s site) object {
	match := object{}
	switch {
	case r.regex:
		match["safe_regex"] = object{"regex": r.path}
	case r.exact:
		match["path"] = r.path
	case r.path == "/":
		match["prefix"] = "/"
	default:
		match["path_separated_prefix"] = r.path
	}
	if len(r.headers) > 0 {
		match["headers"] = r.headers
	}
	if len(r.query) > 0 {
		match["query_parameters"] = r.query
	}
	result := object{"match": match}
	action := object{}
	for _, f := range r.filters {
		switch f.Type {
		case gw.HTTPRouteFilterRequestHeaderModifier:
			headers(result, "request", f.RequestHeaderModifier)
		case gw.HTTPRouteFilterResponseHeaderModifier:
			headers(result, "response", f.ResponseHeaderModifier)
		case gw.HTTPRouteFilterRequestRedirect:
			result["redirect"] = s.redirectAction(r.path, f.RequestRedirect)
		case gw.HTTPRouteFilterURLRewrite:
			if host := f.URLRewrite.Hostname; host != nil {
				action["host_rewrite_literal"] = *host
			}
			rewritePath(action, r.path, f.URLRewrite.Path)
		}
	}
	if result["redirect"] != nil {
		return result
	}
	var weighted []object
	for i, b := range r.backends {
		cluster := object{"name": b.name, "weight": r.weights[i]}
		for _, f := range b.filters {
			switch f.Type {
			case gw.HTTPRouteFilterRequestHeaderModifier:
				headers(cluster, "request", f.RequestHeaderModifier)
			case gw.HTTPRouteFilterResponseHeaderModifier:
				headers(cluster, "response", f.ResponseHeaderModifier)
			case gw.HTTPRouteFilterURLRewrite:
				cluster["host_rewrite_literal"] = *f.URLRewrite.Hostname
			}
		}
		weighted = append(weighted, cluster)
	}
	action["cluster_not_found_response_code"] = "INTERNAL_SERVER_ERROR"
	action["weighted_clusters"] = object{"clusters": weighted}
	action["timeout"] = fmt.Sprintf("%d.%03ds", r.timeout/time.Second, r.timeout.Milliseconds()%1000)
	// The router consumes this header before applying route header modifiers.
	// Set it before the router so the upstream timer includes streaming uploads.
	if r.backendTimeout > 0 {
		limit := object{"header": object{"key": "x-envoy-upstream-stream-duration-ms", "value": strconv.FormatInt(r.backendTimeout.Milliseconds(), 10)}, "append_action": "OVERWRITE_IF_EXISTS_OR_ADD"}
		result["typed_per_filter_config"] = object{mutationFilter: object{
			"@type":     mutationType + "PerRoute",
			"mutations": object{"request_mutations": []object{{"append": limit}}},
		}}
	}
	result["route"] = action
	return result
}

func virtualHost(s site, redirect bool) object {
	var routes []object
	if redirect {
		routes = []object{{"match": object{"prefix": "/"}, "redirect": object{"https_redirect": true, "response_code": "PERMANENT_REDIRECT"}}}
	} else {
		for _, r := range s.rules {
			routes = append(routes, r.route(s))
		}
	}
	// Without a host or port override Envoy copies the entire authority.
	// Strip the client port only after selecting the redirect. Forwarding
	// routes and Host header matches must still see the original authority.
	for _, route := range routes {
		if d, ok := route["redirect"].(object); ok && d["host_redirect"] == nil && d["port_redirect"] == nil {
			route["typed_per_filter_config"] = object{redirectFilter: object{
				"@type":       typePrefix + "filters.http.lua.v3.LuaPerRoute",
				"source_code": object{"inline_string": stripRedirectPort},
			}}
		}
	}
	return object{"name": s.host, "domains": []string{s.host}, "routes": routes}
}

const typePrefix = "type.googleapis.com/envoy.extensions."

const redirectFilter = "envoy.filters.http.lua"
const stripRedirectPort = `function envoy_on_request(handle)
  local headers = handle:headers()
  local host = headers:get(":authority")
  headers:replace(":authority", (host:gsub(":%d+$", "")))
end`

const mutationFilter = "envoy.filters.http.header_mutation"
const mutationType = typePrefix + "filters.http.header_mutation.v3.HeaderMutation"

func chain(hosts []object) object {
	hcm := object{
		"@type":       typePrefix + "filters.network.http_connection_manager.v3.HttpConnectionManager",
		"stat_prefix": "ingress", "use_remote_address": true, "normalize_path": true,
		"route_config": object{"name": "http", "ignore_port_in_host_matching": true, "validate_clusters": false, "virtual_hosts": hosts},
		"http_filters": []object{
			{"name": redirectFilter, "disabled": true, "typed_config": object{"@type": typePrefix + "filters.http.lua.v3.Lua", "clear_route_cache": false}},
			{"name": mutationFilter, "typed_config": object{"@type": mutationType}},
			{"name": "envoy.filters.http.router", "typed_config": object{"@type": typePrefix + "filters.http.router.v3.Router"}}},
	}
	return object{"filters": []object{{"name": "envoy.filters.network.http_connection_manager", "typed_config": hcm}}}
}

// LDS and SDS update independently. Pin each route table to the certificate
// whose names it was built from, even when a Secret is rotated in place.
func (s site) sdsName() string {
	return fmt.Sprintf("%s/%x", s.secret, sha256.Sum256(s.cert))
}

// Envoy already matched the virtual host suffix. Check that exactly one
// label precedes it without compiling a potentially long suffix into RE2.
const wildcardLabel = `function envoy_match(authority)
  local host = authority:gsub(":[0-9]+$", "")
  local label = host:match("^([^.:]+)[.]")
  return label ~= nil and #label + 1 + %d == #host
end`

func secureChain(s site, sites []site) object {
	var names []string
	var hosts []object
	reject := object{"status": 421}
	for _, target := range sites {
		if target.secret == s.secret {
			names = append(names, target.host)
		} else if s.leaf.VerifyHostname(target.host) != nil {
			continue
		}
		v := virtualHost(target, false)
		if suffix, wildcard := strings.CutPrefix(target.host, "*."); wildcard {
			authority := object{"name": ":authority", "invert_match": true, "string_match": object{
				"custom": object{"name": "envoy.string_matcher.lua", "typed_config": object{
					"@type":       typePrefix + "string_matcher.lua.v3.Lua",
					"source_code": object{"inline_string": fmt.Sprintf(wildcardLabel, len(suffix))},
				}},
			}}
			guard := object{"match": object{"prefix": "/", "headers": []object{authority}}, "direct_response": reject}
			v["routes"] = append([]object{guard}, v["routes"].([]object)...)
		}
		hosts = append(hosts, v)
	}
	// Ask clients to retry uncovered authorities with the correct SNI.
	misdirected := object{"name": "*", "domains": []string{"*"}, "routes": []object{
		{"match": object{"prefix": "/"}, "direct_response": reject},
	}}
	c := chain(append(hosts, misdirected))
	c["filter_chain_match"] = object{"server_names": names}
	c["transport_socket"] = object{"name": "envoy.transport_sockets.tls", "typed_config": object{
		"@type": typePrefix + "transport_sockets.tls.v3.DownstreamTlsContext",
		"common_tls_context": object{"alpn_protocols": []string{"h2", "http/1.1"},
			"tls_certificate_sds_secret_configs": []object{{"name": s.sdsName(), "sds_config": object{"ads": object{}, "resource_api_version": "V3"}}}},
	}}
	return c
}

// Encode the Envoy API's typed extension configs through its protobuf JSON
// mapping. Validate before replacing a node's last usable snapshot.
func (m machine) snapshot(node string) (*cache.Snapshot, error) {
	resources := map[string][]types.Resource{xds.ClusterType: nil, xds.ListenerType: nil, xds.SecretType: nil}
	hash := sha256.New()
	add := func(kind string, config object, msg interface {
		proto.Message
		ValidateAll() error
	}) error {
		data, err := json.Marshal(config)
		if err != nil {
			return err
		}
		if err = protojson.Unmarshal(data, msg); err != nil {
			return fmt.Errorf("decode %s: %w", kind, err)
		}
		if err = msg.ValidateAll(); err != nil {
			return fmt.Errorf("invalid %s: %w", kind, err)
		}
		hash.Write(data)
		resources[kind] = append(resources[kind], msg)
		return nil
	}
	clusters := map[string]backend{}
	keys := map[string]site{}
	for _, ip := range slices.Sorted(maps.Keys(m)) {
		hosts := map[int32][]object{}
		secure := map[int32][]object{}
		var https []site
		secrets := map[string]site{}
		for _, s := range m[ip] {
			if s.transport != "" {
				if s.rules[0].backends[0].name == invalidBackend {
					continue
				}
				if len(s.sni) > 0 {
					chain := tcpChain(s.rules[0].backends[0].name)
					chain["filter_chain_match"] = object{"server_names": s.sni}
					secure[s.port] = append(secure[s.port], chain)
				} else if err := add(xds.ListenerType, s.transportListener(ip), &listener.Listener{}); err != nil {
					return nil, err
				}
			} else {
				port := cmp.Or(s.port, 80)
				hosts[port] = append(hosts[port], virtualHost(s, s.tls))
				if s.tls {
					if len(s.key) == 0 {
						continue
					}
					https = append(https, s)
					secrets[s.secret] = s
				}
			}
			for _, r := range s.rules {
				for _, b := range r.backends {
					if b.name != invalidBackend {
						clusters[b.name] = b
					}
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(secrets)) {
			s := secrets[name]
			keys[s.sdsName()] = s
			secure[443] = append(secure[443], secureChain(s, https))
		}
		for _, port := range slices.Sorted(maps.Keys(hosts)) {
			name := ip + "/http"
			if port != 80 {
				name += fmt.Sprint("/", port)
			}
			if err := add(xds.ListenerType, object{"name": name, "address": socket(ip, port), "filter_chains": []object{chain(hosts[port])}}, &listener.Listener{}); err != nil {
				return nil, err
			}
		}
		for _, port := range slices.Sorted(maps.Keys(secure)) {
			name := ip + "/https"
			if port != 443 {
				name = fmt.Sprintf("%s/tls/%d", ip, port)
			}
			if err := add(xds.ListenerType, object{"name": name, "address": socket(ip, port), "filter_chains": secure[port],
				"listener_filters": []object{{"name": "envoy.filters.listener.tls_inspector", "typed_config": object{"@type": typePrefix + "filters.listener.tls_inspector.v3.TlsInspector"}}}}, &listener.Listener{}); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(clusters)) {
		targets := clusters[name].targets
		if local := clusters[name].local; local != nil {
			targets = local[node]
		}
		if err := add(xds.ClusterType, object{"name": name, "type": "STATIC", "connect_timeout": "5s", "load_assignment": object{
			"cluster_name": name, "endpoints": []object{{"lb_endpoints": targets}},
		}}, &cluster.Cluster{}); err != nil {
			return nil, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		s := keys[name]
		if err := add(xds.SecretType, object{"name": name, "tls_certificate": object{
			"certificate_chain": object{"inline_bytes": s.cert}, "private_key": object{"inline_bytes": s.key},
		}}, &transport.Secret{}); err != nil {
			return nil, err
		}
	}
	return cache.NewSnapshot(fmt.Sprintf("%x", hash.Sum(nil)), resources)
}

func (r *reconciler) publish(ctx context.Context, nodes map[string]machine) error {
	// A connected node that lost its last route must receive explicit empty lists.
	for _, name := range slices.AppendSeq(r.cache.GetStatusKeys(), maps.Keys(r.previous)) {
		if nodes[name] == nil {
			nodes[name] = machine{}
		}
	}
	return r.publishMachines(ctx, nodes)
}

func (r *reconciler) publishMachines(ctx context.Context, nodes map[string]machine) error {
	if r.previous == nil {
		r.previous = map[string]machine{}
		r.pending = map[string]machine{}
	}
	var failures error
	for name, m := range nodes {
		snapshot, err := m.snapshot(name)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("build snapshot for %s: %w", name, err))
			continue
		}
		// SetSnapshot stores the new version before it notifies watches. Track
		// the corresponding grants even if notification returns an error.
		r.previous[name] = m
		_, retry := r.pending[name]
		old, _ := r.cache.GetSnapshot(name)
		if !retry && old != nil && old.GetVersion(xds.ListenerType) == snapshot.GetVersion(xds.ListenerType) {
			continue
		}
		if err := r.cache.SetSnapshot(ctx, name, snapshot); err != nil {
			r.pending[name] = m
			failures = errors.Join(failures, fmt.Errorf("publish snapshot for %s: %w", name, err))
			continue
		}
		delete(r.pending, name)
	}
	return failures
}

// Track ACKs only for the lifetime of the authenticated stream. A reconnect
// must establish its own evidence that the node accepted the current version.
type streamState struct {
	node     string
	versions map[string]string
}

type acknowledgements struct {
	sync.Mutex
	streams map[*streamState]bool
}

func (r *reconciler) programmed(node string) bool {
	snap, err := r.cache.GetSnapshot(node)
	if err != nil {
		return false
	}
	r.acks.Lock()
	defer r.acks.Unlock()
	for stream := range r.acks.streams {
		if stream.node != node {
			continue
		}
		if stream.versions[xds.ListenerType] != snap.GetVersion(xds.ListenerType) || stream.versions[xds.ClusterType] != snap.GetVersion(xds.ClusterType) {
			continue
		}
		if len(snap.GetResources(xds.SecretType)) == 0 || stream.versions[xds.SecretType] == snap.GetVersion(xds.SecretType) {
			return true
		}
	}
	return false
}
