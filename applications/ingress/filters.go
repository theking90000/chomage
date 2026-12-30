package main

import (
	"regexp"
	"strings"

	"golang.org/x/net/http/httpguts"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

var redirectCodes = map[int]string{
	301: "MOVED_PERMANENTLY", 302: "FOUND", 303: "SEE_OTHER",
	307: "TEMPORARY_REDIRECT", 308: "PERMANENT_REDIRECT",
}

func supportedFilters(spec gw.HTTPRouteRule) bool {
	for _, ref := range spec.BackendRefs {
		if !validFilters(ref.Filters, nil) {
			return false
		}
	}
	return validFilters(spec.Filters, &spec)
}

// A nil rule restricts filters to Envoy's weighted cluster fields.
func validFilters(filters []gw.HTTPRouteFilter, rule *gw.HTTPRouteRule) bool {
	seen := map[gw.HTTPRouteFilterType]bool{}
	var path *gw.HTTPPathModifier
	for _, f := range filters {
		if seen[f.Type] {
			return false
		}
		seen[f.Type] = true
		switch f.Type {
		case gw.HTTPRouteFilterRequestHeaderModifier:
			if !validHeaders(f.RequestHeaderModifier) {
				return false
			}
		case gw.HTTPRouteFilterResponseHeaderModifier:
			if !validHeaders(f.ResponseHeaderModifier) {
				return false
			}
		case gw.HTTPRouteFilterRequestRedirect:
			d := f.RequestRedirect
			if rule == nil || d == nil || redirectCodes[ptr.Deref(d.StatusCode, 302)] == "" || (d.Scheme != nil && *d.Scheme != "https" && *d.Scheme != "http") {
				return false
			}
			path = d.Path
		case gw.HTTPRouteFilterURLRewrite:
			if f.URLRewrite == nil || (rule == nil && (f.URLRewrite.Hostname == nil || f.URLRewrite.Path != nil)) {
				return false
			}
			path = f.URLRewrite.Path
		default:
			return false
		}
	}
	if rule == nil {
		return true
	}
	if seen[gw.HTTPRouteFilterRequestRedirect] {
		if len(rule.BackendRefs) != 0 || seen[gw.HTTPRouteFilterURLRewrite] {
			return false
		}
	} else if len(rule.BackendRefs) == 0 {
		return false
	}
	if path == nil {
		return true
	}
	switch path.Type {
	case gw.FullPathHTTPPathModifier:
		return path.ReplacePrefixMatch == nil && validPath(path.ReplaceFullPath)
	case gw.PrefixMatchHTTPPathModifier:
		return path.ReplaceFullPath == nil && path.ReplacePrefixMatch != nil &&
			(*path.ReplacePrefixMatch == "" || validPath(path.ReplacePrefixMatch)) &&
			len(rule.Matches) == 1 && rule.Matches[0].Path != nil &&
			ptr.Deref(rule.Matches[0].Path.Type, gw.PathMatchPathPrefix) == gw.PathMatchPathPrefix
	}
	return false
}

func validPath(p *string) bool {
	return p != nil && strings.HasPrefix(*p, "/") && !strings.ContainsAny(*p, "?#\r\n\x00")
}

func validHeaders(h *gw.HTTPHeaderFilter) bool {
	if h == nil {
		return false
	}
	seen := map[string]bool{}
	valid := func(name string) bool {
		name = strings.ToLower(name)
		// Envoy reserves :authority (Host) for host_rewrite_literal.
		if name == "host" || seen[name] || !httpguts.ValidHeaderFieldName(name) {
			return false
		}
		seen[name] = true
		return true
	}
	for _, name := range h.Remove {
		if !valid(name) {
			return false
		}
	}
	for _, list := range [][]gw.HTTPHeader{h.Set, h.Add} {
		for _, v := range list {
			if !valid(string(v.Name)) || !httpguts.ValidHeaderFieldValue(v.Value) {
				return false
			}
		}
	}
	return true
}

func headers(route object, direction string, h *gw.HTTPHeaderFilter) {
	var add []object
	appendHeaders := func(list []gw.HTTPHeader, mode string) {
		for _, v := range list {
			// Envoy interprets percent-delimited format strings. Gateway values are literal.
			value := strings.ReplaceAll(v.Value, "%", "%%")
			add = append(add, object{"header": object{"key": v.Name, "value": value}, "append_action": mode})
		}
	}
	appendHeaders(h.Set, "OVERWRITE_IF_EXISTS_OR_ADD")
	appendHeaders(h.Add, "APPEND_IF_EXISTS_OR_ADD")
	route[direction+"_headers_to_add"] = add
	route[direction+"_headers_to_remove"] = h.Remove
}

func (s site) redirectAction(prefix string, d *gw.HTTPRequestRedirectFilter) object {
	action := object{"response_code": redirectCodes[ptr.Deref(d.StatusCode, 302)]}
	// The listeners use standard ports. A client-supplied Host port must
	// never become the redirect port, even when the hostname is unchanged.
	scheme := "http"
	if s.tls {
		scheme = "https"
	}
	if d.Scheme != nil {
		scheme = *d.Scheme
		action["scheme_redirect"] = scheme
	}
	standard := gw.PortNumber(80)
	if scheme == "https" {
		standard = 443
	}
	host := string(ptr.Deref(d.Hostname, gw.PreciseHostname(s.host)))
	port := ptr.Deref(d.Port, standard)
	if strings.HasPrefix(host, "*.") {
		// Keep the concrete request hostname and override its port.
		action["port_redirect"] = port
	} else {
		action["host_redirect"] = host
		if port != standard {
			action["port_redirect"] = port
		}
	}
	if d.Path != nil && d.Path.Type == gw.FullPathHTTPPathModifier {
		action["path_redirect"] = *d.Path.ReplaceFullPath
	} else {
		rewritePath(action, prefix, d.Path)
	}
	return action
}

// Envoy rewrites the path separately from the query. Match literal path
// elements and consume one slash when stripping a prefix, including /foo itself.
func rewritePath(action object, prefix string, p *gw.HTTPPathModifier) {
	if p == nil {
		return
	}
	pattern, value := "^/.*$", ""
	if p.Type == gw.FullPathHTTPPathModifier {
		value = *p.ReplaceFullPath
	} else {
		pattern = "^" + regexp.QuoteMeta(prefix)
		value = strings.TrimSuffix(*p.ReplacePrefixMatch, "/")
		if prefix == "/" {
			value += "/"
		} else if value == "" {
			pattern += "/?"
			value = "/"
		}
	}
	action["regex_rewrite"] = object{"pattern": object{"regex": pattern}, "substitution": strings.ReplaceAll(value, `\`, `\\`)}
}
