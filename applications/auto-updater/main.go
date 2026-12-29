// Auto Updater follows OCI chart policies through Flux and publishes digest changes through Git Editor.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const version = "packages.chomage.dev/v1"

var (
	packages     = schema.GroupVersionResource{Group: "packages.chomage.dev", Version: "v1", Resource: "packages"}
	repositories = schema.GroupVersionResource{Group: "packages.chomage.dev", Version: "v1", Resource: "repositories"}
	images       = schema.GroupVersionResource{Group: "image.toolkit.fluxcd.io", Version: "v1", Resource: "imagerepositories"}
	policies     = schema.GroupVersionResource{Group: "image.toolkit.fluxcd.io", Version: "v1", Resource: "imagepolicies"}
)

type updater struct {
	client                  dynamic.Interface
	namespace, name, editor string
	rules                   map[string]policy.Policy
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	a := updater{
		client:    client,
		namespace: os.Getenv("NAMESPACE"),
		name:      os.Getenv("PACKAGE_NAME"),
		editor:    strings.TrimRight(os.Getenv("EDITOR_URL"), "/"),
	}
	a.rules, err = policy.Decode([]byte(os.Getenv("POLICIES")))
	if err != nil {
		log.Fatal(err)
	}
	if err := a.controller().Run(ctx, a, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func (a updater) controller() controller.Config {
	selector := manager + "=" + a.name
	return controller.Config{
		Interval: time.Minute,
		Timeout:  10 * time.Minute,
		Watches: []controller.Watch{
			{Resource: packages},
			{Resource: repositories},
			{Resource: images, Namespace: a.namespace, LabelSelector: selector},
			{Resource: policies, Namespace: a.namespace, LabelSelector: selector},
		},
	}
}

func field(obj *u.Unstructured, path ...string) string {
	s, _, _ := u.NestedString(obj.Object, path...)
	return s
}

func (a updater) Reconcile(ctx context.Context) (base.Result, error) {
	list, err := a.client.Resource(packages).List(ctx, metav1.ListOptions{})
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	var problems []error
	for i := range list.Items {
		if err := ctx.Err(); err != nil {
			return base.Result{}, err
		}
		pkg := &list.Items[i]
		result, err := a.sync(ctx, pkg)
		if err != nil {
			problems = append(problems, fmt.Errorf("Package/%s: %w", pkg.GetName(), err))
			continue
		}
		if result.Message != "" {
			result.Message = "Package/" + pkg.GetName() + ": " + result.Message
		}
		results = append(results, result)
	}
	return compose.Merge(results...), errors.Join(problems...)
}

func (a updater) sync(ctx context.Context, pkg *u.Unstructured) (base.Result, error) {
	key := pkg.GetAnnotations()[policy.Annotation]
	if pkg.GetDeletionTimestamp() != nil {
		return base.Result{State: base.Converged}, nil
	}
	name := "update-" + string(pkg.GetUID())
	if key == "" {
		return a.withdraw(ctx, pkg, name)
	}
	rule, ok := a.rules[key]
	if !ok {
		if result, err := a.withdraw(ctx, pkg, name); err != nil || result.State != base.Converged {
			return result, err
		}
		return base.Result{State: base.Blocked, Message: "unknown policy " + key}, nil
	}
	repo, err := a.client.Resource(repositories).Get(ctx, field(pkg, "spec", "repositoryRef", "name"), metav1.GetOptions{})
	if err != nil {
		return base.Result{}, err
	}
	if repo.GetDeletionTimestamp() != nil {
		return base.Result{State: base.Blocked, Message: "repository terminating"}, nil
	}
	image := strings.TrimSuffix(strings.TrimPrefix(field(repo, "spec", "url"), "oci://"), "/") + "/" + field(pkg, "spec", "chart")
	source, selection := fluxSpecs(repo, name, image, rule)
	_, result, err := a.ensure(ctx, pkg, name, images, "ImageRepository", source)
	if err != nil || result.State != base.Converged {
		return result, err
	}
	obj, result, err := a.ensure(ctx, pkg, name, policies, "ImagePolicy", selection)
	if err != nil || result.State != base.Converged {
		return result, err
	}
	tag := field(obj, "status", "latestRef", "tag")
	digest := field(obj, "status", "latestRef", "digest")
	if !rule.Accepts(tag) || !digestPattern.MatchString(digest) || field(obj, "status", "latestRef", "name") != image {
		return base.Result{State: base.Unknown, Message: "waiting for a matching Flux tag and digest"}, nil
	}
	if digest == field(pkg, "spec", "digest") {
		return base.Result{State: base.Converged}, nil
	}
	return a.publish(ctx, pkg, repo, rule, digest)
}
