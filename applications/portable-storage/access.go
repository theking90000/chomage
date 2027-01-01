package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"reflect"
	"slices"
	"strings"
)

// The chart creates a distinct account and initially empty grants per
// receiver. Only the controller can change their resourceNames.
func receiverName(node string) string {
	sum := sha256.Sum256([]byte(node))
	return fmt.Sprintf("node-%x", sum[:10])
}

type grants struct {
	volumes, secrets []string
}

func (g *grants) add(v *volume, node string, repo *object) {
	if v.State.Placement.Node != node && !slices.ContainsFunc(v.State.Cache, func(c copyInfo) bool { return c.Node == node }) {
		return
	}
	if v.State.Placement.Node == node {
		g.volumes = append(g.volumes, v.Name)
	}
	if repo != nil && repo.GetUID() != "" && str(repo, "status", "repositoryID") == v.Spec.RepositoryID {
		g.secrets = append(g.secrets, "repository-"+string(repo.GetUID()))
	}
}
func rules(group, resource, verb string, names []string) []any {
	if len(names) == 0 {
		return []any{}
	}
	slices.Sort(names)
	var ids []any
	for _, name := range slices.Compact(names) {
		ids = append(ids, name)
	}
	return []any{fields{"apiGroups": []any{group}, "resources": []any{resource}, "verbs": []any{verb}, "resourceNames": ids}}
}
func grant(ctx context.Context, api dynamic.ResourceInterface, name string, want []any) error {
	role, err := api.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	current, _ := role.Object["rules"].([]any)
	if len(current) == 0 && len(want) == 0 || reflect.DeepEqual(current, want) {
		return nil
	}
	role.Object["rules"] = want
	_, err = api.Update(ctx, role, meta.UpdateOptions{})
	return err
}
func (s store) syncGrants(ctx context.Context, receivers string, objects []object) error {
	if receivers == "" {
		return nil
	}
	repos, err := s.client.Resource(repositories).List(ctx, meta.ListOptions{})
	if err != nil {
		return err
	}
	index := map[string]*object{}
	for i := range repos.Items {
		o := &repos.Items[i]
		index[o.GetName()] = o
	}
	const rbac = "rbac.authorization.k8s.io"
	var failures []error
	for _, node := range strings.Split(receivers, ",") {
		name := receiverName(node)
		var g grants
		for i := range objects {
			v, err := decode(&objects[i])
			if err != nil {
				continue
			}
			g.add(v, node, index[v.Spec.Policy.Backup.Repository])
		}
		if err = grant(ctx, s.client.Resource(res(rbac, "roles")).Namespace(namespace), name, rules("", "secrets", "get", g.secrets)); err != nil {
			failures = append(failures, err)
		}
		if err = grant(ctx, s.client.Resource(res(rbac, "clusterroles")), name, rules(group, "portablevolumes", "update", g.volumes)); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
