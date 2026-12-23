package catalog

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	internal "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/kube-openapi/pkg/validation/spec"
	strict "sigs.k8s.io/json"
)

// NamespacedDefinition checks a single structural namespaced API without
// registering it for instance declarations or granting any access.
func NamespacedDefinition(obj map[string]any) (*v1.CustomResourceDefinition, error) {
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, errors.New("invalid CRD")
	}
	var crd v1.CustomResourceDefinition
	problems, err := strict.UnmarshalStrict(b, &crd)
	s := &crd.Spec
	if err != nil || len(problems) != 0 || crd.APIVersion != "apiextensions.k8s.io/v1" || crd.Kind != "CustomResourceDefinition" ||
		s.Scope != v1.NamespaceScoped || len(s.Versions) != 1 || s.PreserveUnknownFields ||
		s.Conversion != nil && (s.Conversion.Strategy != v1.NoneConverter || s.Conversion.Webhook != nil) {
		return nil, errors.New("expected a namespaced CRD with one version and no conversion webhook")
	}
	v := s.Versions[0]
	if len(validation.IsDNS1123Subdomain(s.Group)) != 0 || len(validation.IsDNS1035Label(s.Names.Plural)) != 0 ||
		len(validation.IsDNS1035Label(strings.ToLower(s.Names.Kind))) != 0 || len(validation.IsDNS1035Label(v.Name)) != 0 ||
		crd.Name != s.Names.Plural+"."+s.Group || !v.Served || !v.Storage || v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
		return nil, errors.New("invalid CRD identity, version or schema")
	}
	root := v.Schema.OpenAPIV3Schema
	body := root.Properties["spec"]
	var converted internal.JSONSchemaProps
	if root.Type != "object" || body.Type != "object" ||
		v1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(root, &converted, nil) != nil {
		return nil, errors.New("expected an object schema with a spec")
	}
	structural, err := schema.NewStructural(&converted)
	if err != nil || len(schema.ValidateStructural(field.NewPath("schema"), structural)) != 0 {
		return nil, errors.New("invalid structural OpenAPI schema")
	}
	return &crd, nil
}

func parse(obj map[string]any) (definition, error) {
	crd, err := NamespacedDefinition(obj)
	if err != nil {
		return definition{}, err
	}
	s := &crd.Spec
	v := s.Versions[0]
	k := ResourceKind{Group: s.Group, Kind: s.Names.Kind, Resource: s.Names.Plural, Version: v.Name}
	root := v.Schema.OpenAPIV3Schema
	if !slices.Contains(root.Required, "spec") {
		return definition{}, errors.New("expected an object schema with a required spec")
	}
	body := root.Properties["spec"]
	raw, err := json.Marshal(body)
	var contract spec.Schema
	if err != nil || json.Unmarshal(raw, &contract) != nil {
		return definition{}, errors.New("invalid spec schema")
	}
	closeObjects(&contract)
	return definition{k, &contract, s}, nil
}

// Kubernetes prunes undeclared fields. Reject them before publishing YAML
// unless the CRD explicitly allows a map or preserves arbitrary values.
func closeObjects(s *spec.Schema) {
	if s.Type.Contains("object") && s.AdditionalProperties == nil && s.Extensions["x-kubernetes-preserve-unknown-fields"] != true {
		s.AdditionalProperties = &spec.SchemaOrBool{Allows: false}
	}
	for name, child := range s.Properties {
		closeObjects(&child)
		s.Properties[name] = child
	}
	if s.Items != nil && s.Items.Schema != nil {
		closeObjects(s.Items.Schema)
	}
	if s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil {
		closeObjects(s.AdditionalProperties.Schema)
	}
}

// DelegatableGroup only identifies possible extension names. The platform
// groups remain reserved even in distributions that omit their providers.
func DelegatableGroup(group string) bool {
	label, ok := strings.CutSuffix(group, ".chomage.dev")
	if !ok || len(validation.IsDNS1123Label(label)) != 0 {
		return false
	}
	switch label {
	case "networking", "editor", "updater", "git":
		return false
	}
	return true
}

// ExternalGroup is a structural check for declarations and local schemas.
// Installation and access require verified publisher authority separately.
func ExternalGroup(group string) bool {
	if DelegatableGroup(group) {
		return true
	}
	if !strings.Contains(group, ".") || len(validation.IsDNS1123Subdomain(group)) != 0 {
		return false
	}
	for _, reserved := range []string{"chomage.dev", "k8s.io", "kubernetes.io", "fluxcd.io", "x-k8s.io"} {
		if group == reserved || strings.HasSuffix(group, "."+reserved) {
			return false
		}
	}
	return true
}
