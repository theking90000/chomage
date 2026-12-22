package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	strict "sigs.k8s.io/json"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
)

var errBinding = errors.New("Cannot verify the editor or Flux connection.")

type grant struct {
	Reference, Target string
}

func splitRef(ref string) (namespace, name string, ok bool) {
	namespace, name, ok = strings.Cut(ref, "/")
	return namespace, name, ok && coreapi.Name(namespace) && coreapi.Name(name)
}

type connection struct {
	kube   kubeReader
	client *http.Client
	token  string
}

// Read both short-lived projections and the editor CA at request time.
func connect(ctx context.Context) (connection, error) {
	k, err := inCluster()
	if err != nil {
		return connection{}, err
	}
	var cm struct {
		Data     map[string]string
		Metadata objectMeta
	}
	ca := x509.NewCertPool()
	if !k.get(ctx, "/api/v1/namespaces/"+coreapi.EditorNamespace+"/configmaps/chomage-editor-tls", &cm) || cm.Metadata.DeletionTimestamp != "" || !ca.AppendCertsFromPEM([]byte(cm.Data["ca.crt"])) {
		return connection{}, errBinding
	}
	token, err := os.ReadFile(accountDir + "/editor")
	if err != nil || len(token) == 0 {
		return connection{}, errBinding
	}
	defer clear(token)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS13}}
	return connection{k, &http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: noRedirect}, string(token)}, nil
}

// Neither the projected tokens, the editor's approval nor raw errors leave
// the backend. The browser only sees normalized public declarations.
func (c connection) call(ctx context.Context, path string, tx *transaction, result any) int {
	method := http.MethodGet
	var body io.Reader
	if tx != nil {
		data, err := json.Marshal(tx)
		if err != nil {
			return 422
		}
		body = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://chomage-editor.chomage-editor.svc/v1/"+path, body)
	if err != nil {
		return 502
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	r, err := c.client.Do(req)
	if err != nil {
		return 502
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return r.StatusCode
	}
	const limit = 4 * resources.MaxBundle
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(b) > limit || strict.UnmarshalCaseSensitivePreserveInts(b, result) != nil {
		return 502
	}
	return 200
}
