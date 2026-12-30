// Backup runs one Restic Job per namespaced Backup or Restore request.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"syscall"
	"time"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

type object = u.Unstructured
type fields = map[string]any
type resource = schema.GroupVersionResource

var (
	repos    = resource{Group: "backup.chomage.dev", Version: "v1", Resource: "backuprepositories"}
	backups  = resource{Group: repos.Group, Version: "v1", Resource: "backups"}
	restores = resource{Group: repos.Group, Version: "v1", Resource: "restores"}
	secrets  = resource{Version: "v1", Resource: "secrets"}
	volumes  = resource{Version: "v1", Resource: "persistentvolumeclaims"}
	pods     = resource{Version: "v1", Resource: "pods"}
	jobs     = resource{Group: "batch", Version: "v1", Resource: "jobs"}
)

type reconciler struct {
	client           dynamic.Interface
	namespace, image string
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "worker" {
		os.Exit(worker())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(30 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	c := reconciler{client, os.Getenv("POD_NAMESPACE"), os.Getenv("IMAGE")}
	if c.namespace == "" || c.image == "" {
		log.Fatal("POD_NAMESPACE and IMAGE required")
	}
	cfg := controller.Config{Interval: 30 * time.Second, Timeout: 5 * time.Minute}
	for _, r := range []resource{repos, backups, restores, jobs} {
		cfg.Watches = append(cfg.Watches, controller.Watch{Resource: r, Namespace: c.namespace})
	}
	if err := cfg.Run(ctx, c, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func (c reconciler) api(r resource) dynamic.ResourceInterface {
	return c.client.Resource(r).Namespace(c.namespace)
}

func field(o *object, path ...string) string {
	v, _, _ := u.NestedString(o.Object, path...)
	return v
}

func (c reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	var results []base.Result
	var failures []error
	for _, r := range []resource{repos, backups, restores} {
		list, err := c.api(r).List(ctx, meta.ListOptions{})
		if err != nil {
			return base.Result{}, err
		}
		for i := range list.Items {
			o := &list.Items[i]
			if o.GetDeletionTimestamp() != nil {
				continue
			}
			result, err := c.sync(ctx, r, o)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s/%s: %w", r.Resource, o.GetName(), err))
			}
			results = append(results, result)
		}
	}
	return compose.Merge(results...), errors.Join(failures...)
}

func (c reconciler) sync(ctx context.Context, r resource, o *object) (base.Result, error) {
	old, _, _ := u.NestedMap(o.Object, "status")
	next, err := c.observe(ctx, r, o, old)
	if err != nil {
		return base.Result{}, err
	}
	if !reflect.DeepEqual(old, next) {
		o.Object["status"] = next
		_, err = c.api(r).UpdateStatus(ctx, o, meta.UpdateOptions{})
		return base.Result{State: base.Pending}, err
	}
	switch next["phase"] {
	case "Succeeded", "Ready":
		return base.Result{State: base.Converged}, nil
	case "Failed", "Pending":
		return base.Result{State: base.Blocked, Message: fmt.Sprintf("%s/%s: %v", r.Resource, o.GetName(), next["reason"])}, nil
	default:
		return base.Result{State: base.Unknown}, nil
	}
}

func status(phase, reason string) fields { return fields{"phase": phase, "reason": reason} }

func (c reconciler) observe(ctx context.Context, r resource, o *object, old fields) (fields, error) {
	name := "backup-" + string(o.GetUID())
	repo := o
	if r != repos {
		if old["phase"] == "Succeeded" || old["phase"] == "Failed" {
			return old, nil
		}
		job, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
		if err == nil {
			return c.jobStatus(ctx, o, job, old)
		}
		if !apierrors.IsNotFound(err) {
			return nil, err
		}
		if old["jobUID"] != nil {
			return status("Failed", "JobLost"), nil
		}
		repo, err = c.api(repos).Get(ctx, field(o, "spec", "repository"), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return status("Pending", "RepositoryMissing"), nil
		}
		if err != nil {
			return nil, err
		}
		if repo.GetDeletionTimestamp() != nil || field(repo, "status", "phase") != "Ready" {
			return status("Pending", "RepositoryUnavailable"), nil
		}
	}
	if !validEndpoint(field(repo, "spec", "url")) {
		return status("Failed", "InvalidRepository"), nil
	}
	secret, reason, err := c.credential(ctx, repo, r == repos)
	if err != nil || reason != "" {
		return status("Pending", reason), err
	}
	version := fmt.Sprintf("%x", sha256.Sum256([]byte(secret.GetResourceVersion())))[:12]
	if r == repos {
		name = "check-" + string(o.GetUID()) + "-" + version
		if old["jobName"] == name && (old["phase"] == "Ready" || old["phase"] == "Failed") {
			return old, nil
		}
		job, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
		if err == nil {
			s, err := c.jobStatus(ctx, o, job, nil)
			if s["phase"] == "Succeeded" {
				s["phase"] = "Ready"
			}
			return s, err
		}
		if !apierrors.IsNotFound(err) {
			return nil, err
		}
	} else {
		if field(repo, "status", "jobName") != "check-"+string(repo.GetUID())+"-"+version {
			return status("Pending", "CredentialChanged"), nil
		}
		reason, err := c.checkVolume(ctx, o)
		if err != nil || reason != "" {
			return status("Pending", reason), err
		}
	}
	job, err := c.newJob(name, o, repo, secret.GetName())
	if err != nil {
		return nil, err
	}
	live, err := c.api(jobs).Create(ctx, job, meta.CreateOptions{})
	if err != nil {
		return status("Pending", "JobCreationFailed"+string(apierrors.ReasonForError(err))), nil
	}
	return c.jobStatus(ctx, o, live, nil)
}

func owner(o *object) meta.OwnerReference {
	return meta.OwnerReference{APIVersion: o.GetAPIVersion(), Kind: o.GetKind(), Name: o.GetName(), UID: o.GetUID(), Controller: new(true)}
}

const annotation = "credentials.chomage.dev/repository"

// Repository specs are immutable. Never adopt another request or write Secret data.
func (c reconciler) credential(ctx context.Context, repo *object, create bool) (*object, string, error) {
	name := "repository-" + string(repo.GetUID())
	ref := field(repo, "spec", "credentialRef", "name")
	s, err := c.api(secrets).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) && create {
		s = &object{}
		s.SetAPIVersion("v1")
		s.SetKind("Secret")
		s.SetName(name)
		s.SetNamespace(c.namespace)
		s.SetOwnerReferences([]meta.OwnerReference{owner(repo)})
		s.SetAnnotations(map[string]string{annotation: ref})
		_, err = c.api(secrets).Create(ctx, s, meta.CreateOptions{})
		if err == nil {
			return nil, "WaitingForCredential", nil
		}
	}
	if apierrors.IsNotFound(err) {
		return nil, "WaitingForCredential", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("credential request: %s", apierrors.ReasonForError(err))
	}
	if !meta.IsControlledBy(s, repo) || s.GetAnnotations()[annotation] != ref || s.GetDeletionTimestamp() != nil {
		return nil, "CredentialConflict", nil
	}
	if field(s, "data", "repository") == "" {
		return nil, "WaitingForCredential", nil
	}
	return s, "", nil
}
