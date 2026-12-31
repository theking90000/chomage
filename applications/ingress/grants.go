package main

import (
	"fmt"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

type grantIndex struct {
	services map[serviceRef]bool
	secrets  map[secretRef]bool
	err      error
}

// Read on first use, including before Edge discovery when rechecking
// published backends. A failed read is retried only in the next pass.
func (p *pass) referenceGrants() *grantIndex {
	if p.permissions != nil {
		return p.permissions
	}
	idx := &grantIndex{services: map[serviceRef]bool{}, secrets: map[secretRef]bool{}}
	p.permissions = idx
	list, err := p.api(grants).List(p, meta.ListOptions{})
	if err != nil {
		idx.err = fmt.Errorf("list ReferenceGrants: %w", err)
		return idx
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		var grant gw.ReferenceGrant
		if err := convert.FromUnstructured(obj.Object, &grant); err != nil {
			idx.err = fmt.Errorf("decode ReferenceGrant %s/%s: %w", obj.GetNamespace(), obj.GetName(), err)
			return idx
		}
		idx.add(&grant)
	}
	return idx
}

func (idx *grantIndex) add(grant *gw.ReferenceGrant) {
	for _, from := range grant.Spec.From {
		for _, to := range grant.Spec.To {
			if to.Group != "" {
				continue
			}
			// Only an omitted name grants every target of the specified kind.
			var name gw.ObjectName
			if to.Name != nil {
				name = *to.Name
				if name == "" {
					continue
				}
			}
			switch {
			case from.Group == group && (from.Kind == "HTTPRoute" || from.Kind == "TCPRoute" || from.Kind == "UDPRoute" || from.Kind == "TLSRoute") && to.Kind == "Service":
				idx.services[serviceRef{from.Kind, string(from.Namespace), grant.Namespace, name}] = true
			case from.Group == "" && from.Kind == "ServiceAccount" && from.Namespace == ns && to.Kind == "Secret":
				idx.secrets[secretRef{grant.Namespace, string(name)}] = true
			}
		}
	}
}
