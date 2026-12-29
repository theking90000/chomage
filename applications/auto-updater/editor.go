package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"time"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/base"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

var httpClient = &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a updater) request(ctx context.Context, path string, body, result any) error {
	method := http.MethodGet
	var buf bytes.Buffer
	if body != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.editor+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Git Editor %s: %s", path, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(result)
}

type declaration struct {
	Base     string
	Resource u.Unstructured
}

func (a updater) read(ctx context.Context, kind, name string) (declaration, error) {
	var d declaration
	err := a.request(ctx, "/resources/"+url.PathEscape(version)+"/"+kind+"/"+url.PathEscape(name), nil, &d)
	if err == nil && (d.Base == "" || d.Resource.GetName() != name || d.Resource.GetKind() != kind || d.Resource.GetAPIVersion() != version) {
		err = errors.New("unexpected Git Editor declaration")
	}
	return d, err
}

func (a updater) publish(ctx context.Context, pkg, repo *u.Unstructured, p policy.Policy, digest string) (base.Result, error) {
	git, err := a.read(ctx, "Package", pkg.GetName())
	if err != nil {
		return base.Result{}, err
	}
	wait := base.Result{State: base.Unknown, Message: "waiting for GitSync"}
	current := field(&git.Resource, "spec", "digest")
	if current == digest {
		return wait, nil
	}
	key := pkg.GetAnnotations()[policy.Annotation]
	if current != field(pkg, "spec", "digest") || git.Resource.GetAnnotations()[policy.Annotation] != key ||
		field(&git.Resource, "spec", "chart") != field(pkg, "spec", "chart") ||
		field(&git.Resource, "spec", "repositoryRef", "name") != repo.GetName() {
		return wait, nil
	}

	// Bind the registry and policy to the same Git revision as the target.
	registry, err := a.read(ctx, "Repository", repo.GetName())
	if err != nil {
		return base.Result{}, err
	}
	if registry.Base != git.Base || !reflect.DeepEqual(registry.Resource.Object["spec"], repo.Object["spec"]) {
		return wait, nil
	}
	config, err := a.read(ctx, "Package", a.name)
	if err != nil {
		return base.Result{}, err
	}
	if config.Base != git.Base || field(&config.Resource, "spec", "chart") != "auto-updater" {
		return wait, nil
	}
	// Compare the selected policy using the same defaults and validation as startup.
	rule, _, _ := u.NestedMap(config.Resource.Object, "spec", "values", "policies", key)
	raw, err := json.Marshal(map[string]any{key: rule})
	if err != nil {
		return base.Result{}, err
	}
	rules, err := policy.Decode(raw)
	if err != nil || rules[key] != p {
		return wait, nil
	}

	changes := []map[string]any{{"operation": "patch", "apiVersion": version, "kind": "Package", "name": pkg.GetName(), "spec": map[string]string{"digest": digest}}}
	payload := map[string]any{"base": git.Base, "changes": changes}
	var review struct{ URL, Branch, Base, Diff string }
	if err := a.request(ctx, "/preview", payload, &review); err != nil {
		return base.Result{}, err
	}
	if review.Base != git.Base || review.URL == "" || review.Branch == "" {
		return base.Result{}, errors.New("invalid Git Editor preview")
	}
	if review.Diff == "" {
		return wait, nil
	}
	payload["url"], payload["branch"], payload["diff"] = review.URL, review.Branch, review.Diff
	payload["message"] = "Update Package/" + pkg.GetName() + " to " + digest
	var result struct{ Commit string }
	if err := a.request(ctx, "/publish", payload, &result); err != nil {
		return base.Result{}, err
	}
	if result.Commit == "" {
		return base.Result{}, errors.New("Git Editor did not confirm publication")
	}
	return base.Result{State: base.Pending, Message: "published " + result.Commit}, nil
}
