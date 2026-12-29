package main

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/certs/request"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

var errAmbiguous = errors.New("multiple matching Certificates")

type secretRef struct{ namespace, name string }
type candidate struct {
	secretRef
	request *u.Unstructured
}
type material struct {
	cert, key []byte
	pair      tls.Certificate
}

type certificateIndex struct {
	loaded             map[secretRef]material
	declared           map[string][]candidate
	automatic          map[string]candidate
	previous, selected map[string]secretRef
	err                error
}

// Gateway API authorization is distinct from the controller's RBAC permission
// to read a Secret. Never try a foreign Secret without a matching grant.
func grantsForGateways(list *u.UnstructuredList) (map[secretRef]bool, error) {
	allowed := map[secretRef]bool{}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		var grant gw.ReferenceGrant
		if err := convert.FromUnstructured(obj.Object, &grant); err != nil {
			return nil, err
		}
		for _, from := range grant.Spec.From {
			if from.Group != group || from.Kind != "Gateway" || from.Namespace != ns {
				continue
			}
			for _, to := range grant.Spec.To {
				if to.Group != "" || to.Kind != "Secret" {
					continue
				}
				ref := secretRef{namespace: grant.Namespace}
				if to.Name != nil {
					ref.name = string(*to.Name)
				}
				allowed[ref] = true
			}
		}
	}
	return allowed, nil
}

func (p *pass) discoverCertificates(existing *u.UnstructuredList) *certificateIndex {
	idx := &certificateIndex{
		loaded:    map[secretRef]material{},
		declared:  map[string][]candidate{},
		automatic: map[string]candidate{},
		previous:  map[string]secretRef{},
		selected:  map[string]secretRef{},
	}
	list, err := p.client.Resource(certificates).List(p, meta.ListOptions{})
	if err != nil {
		idx.err = err
		return idx
	}
	permissions, err := p.api(grants).List(p, meta.ListOptions{})
	if err != nil {
		idx.err = err
		return idx
	}
	allowed, err := grantsForGateways(permissions)
	if err != nil {
		idx.err = err
		return idx
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		secret, _, _ := u.NestedString(obj.Object, "spec", "secretName")
		names, _, _ := u.NestedStringSlice(obj.Object, "spec", "dnsNames")
		if !request.Valid(secret, names) {
			continue
		}
		ref := secretRef{obj.GetNamespace(), secret}
		c := candidate{ref, obj}
		if obj.GetLabels()[owner] == "true" {
			if ref.namespace == ns && len(names) == 1 && obj.GetName() == hostnameID(names[0]) && secret == obj.GetName() {
				idx.automatic[names[0]] = c
			}
			continue
		}
		if ref.namespace != ns && !allowed[ref] && !allowed[secretRef{namespace: ref.namespace}] {
			continue
		}
		for _, name := range names {
			idx.declared[name] = append(idx.declared[name], c)
		}
	}
	// A previous listener is only a hint. Revalidate its declaration, grant,
	// readiness and key before continuing to serve it during a transition.
	for _, gateway := range existing.Items {
		if gateway.GetLabels()[owner] != "true" {
			continue
		}
		listeners, _, _ := u.NestedSlice(gateway.Object, "spec", "listeners")
		for _, raw := range listeners {
			l := raw.(object)
			refs, _, _ := u.NestedSlice(l, "tls", "certificateRefs")
			if len(refs) != 1 {
				continue
			}
			target := refs[0].(object)
			namespace, _ := target["namespace"].(string)
			if namespace == "" {
				namespace = ns
			}
			name, _ := target["name"].(string)
			host, _ := l["hostname"].(string)
			idx.previous[host] = secretRef{namespace, name}
		}
	}
	return idx
}

func (p *pass) keepAutomatic(host string) {
	if p.wanted[certificates] == nil {
		p.wanted[certificates] = map[string]bool{}
	}
	p.wanted[certificates][hostnameID(host)] = true
}

func (p *pass) certificate(s *site) error {
	idx := p.tlsIndex
	if idx.err != nil {
		return idx.err
	}
	host := s.host
	exact := idx.declared[host]
	var wildcard []candidate
	if label, suffix, ok := strings.Cut(host, "."); ok && label != "*" {
		wildcard = idx.declared["*."+suffix]
	}
	matches := exact
	if len(matches) == 0 {
		matches = wildcard
	}
	if len(matches) == 0 {
		name := hostnameID(host)
		ref := secretRef{ns, name}
		idx.selected[host] = ref
		obj, err := p.ensure(certificates, "Certificate", name, object{"secretName": name, "dnsNames": []any{host}})
		if err != nil {
			return err
		}
		return p.loadTLS(s, candidate{ref, obj})
	}
	var issue error
	if len(matches) > 1 {
		issue = fmt.Errorf("%w for %s", errAmbiguous, host)
	} else {
		chosen := matches[0]
		idx.selected[host] = chosen.secretRef
		issue = p.loadTLS(s, chosen)
		if issue == nil || transientAPIError(issue) {
			return issue
		}
	}
	p.keepAutomatic(host)
	// Try the previous authorized key, then an existing automatic key.
	// A failed API read is not evidence that the fallback is unusable.
	var fallbacks []candidate
	for _, set := range [][]candidate{exact, wildcard} {
		for _, c := range set {
			if c.secretRef == idx.previous[host] && c.secretRef != idx.selected[host] {
				fallbacks = append(fallbacks, c)
			}
		}
	}
	if c, ok := idx.automatic[host]; ok {
		fallbacks = append(fallbacks, c)
	}
	for _, c := range fallbacks {
		if err := p.loadTLS(s, c); err != nil {
			if transientAPIError(err) {
				return err
			}
			continue
		}
		idx.selected[host] = c.secretRef
		break
	}
	return issue
}

func (p *pass) loadTLS(s *site, c candidate) error {
	if !current(c.request, "Ready") {
		return fmt.Errorf("waiting for Certificate %s/%s", c.namespace, c.request.GetName())
	}
	m, ok := p.tlsIndex.loaded[c.secretRef]
	if !ok {
		secret, err := p.client.Resource(secrets).Namespace(c.namespace).Get(p, c.name, meta.GetOptions{})
		if err != nil {
			return err
		}
		data, _, _ := u.NestedStringMap(secret.Object, "data")
		m.cert, _ = base64.StdEncoding.DecodeString(data["tls.crt"])
		m.key, _ = base64.StdEncoding.DecodeString(data["tls.key"])
		m.pair, err = tls.X509KeyPair(m.cert, m.key)
		if secret.GetDeletionTimestamp() != nil || err != nil || m.pair.Leaf == nil {
			return fmt.Errorf("invalid TLS Secret %s/%s", c.namespace, c.name)
		}
		p.tlsIndex.loaded[c.secretRef] = m
	}
	leaf := m.pair.Leaf
	if time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) || leaf.VerifyHostname(s.host) != nil {
		return fmt.Errorf("invalid TLS Secret %s/%s for %s", c.namespace, c.name, s.host)
	}
	s.cert, s.key, s.secret = m.cert, m.key, c.namespace+"/"+c.name
	return nil
}
