package talosconfig

import "go.yaml.in/yaml/v3"

// Keep each signing pair together. The two encryption providers are
// alternatives in a native Talos export. Only one can be present.
func (s *secrets) parts(aes bool) map[string]any {
	parts := map[string]any{
		"cluster-id":                 &s.Cluster.ID,
		"cluster-secret":             &s.Cluster.Secret,
		"bootstrap-token":            &s.Secrets.BootstrapToken,
		"trustd-token":               &s.TrustdInfo.Token,
		"etcd-ca":                    &s.Certs.Etcd,
		"kubernetes-ca":              &s.Certs.K8s,
		"kubernetes-aggregator-ca":   &s.Certs.K8sAggregator,
		"kubernetes-service-account": &s.Certs.K8sServiceAccount.Key,
		"talos-ca":                   &s.Certs.OS,
	}
	if aes {
		parts["aescbc-encryption-secret"] = &s.Secrets.AESCBCEncryptionSecret
	} else {
		parts["secretbox-encryption-secret"] = &s.Secrets.SecretboxEncryptionSecret
	}
	return parts
}

// SplitSecrets uses the same native schema as client and machine generation.
func SplitSecrets(raw []byte) (map[string][]byte, error) {
	s, err := parseSecrets(raw)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for name, value := range s.parts(s.Secrets.AESCBCEncryptionSecret != "") {
		// Keep the native field identity inside the authenticated payload. Several
		// Talos secrets otherwise have the same shape and could be interchanged.
		b, err := yaml.Marshal(map[string]any{name: value})
		if err != nil {
			return nil, errInput
		}
		out[name] = b
	}
	return out, nil
}

// JoinSecrets reconstructs a validated native export only in memory.
func JoinSecrets(parts map[string][]byte, operational map[string]bool) ([]byte, error) {
	var s secrets
	fields := s.parts(parts["aescbc-encryption-secret"] != nil)
	if len(fields) != len(parts) {
		return nil, errInput
	}
	for name, ptr := range fields {
		var entry map[string]yaml.Node
		if !decodeOne(parts[name], &entry) || len(entry) != 1 {
			return nil, errInput
		}
		node, ok := entry[name]
		if !ok || node.Decode(ptr) != nil {
			return nil, errInput
		}
	}
	raw, err := yaml.Marshal(s)
	if err != nil {
		return nil, errInput
	}
	if _, err = checkedSecrets(raw, operational); err != nil {
		clear(raw)
		return nil, err
	}
	return raw, nil
}
