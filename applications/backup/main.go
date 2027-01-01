// Backup runs one Restic Job per namespaced Backup or Restore request.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"syscall"
	"time"

	"github.com/theking90000/chomage/applications/backup/config"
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
	for _, r := range []resource{repos, backups, restores} {
		cfg.Watches = append(cfg.Watches, controller.Watch{Resource: r})
	}
	cfg.Watches = append(cfg.Watches, controller.Watch{Resource: jobs, LabelSelector: jobLabel + "=true"})
	if err := cfg.Run(ctx, c, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

func (c reconciler) api(r resource) dynamic.ResourceInterface {
	if r == repos {
		return c.client.Resource(r)
	}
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
		list, err := c.client.Resource(r).List(ctx, meta.ListOptions{})
		if err != nil {
			return base.Result{}, err
		}
		for i := range list.Items {
			o := &list.Items[i]
			if o.GetDeletionTimestamp() != nil && (r != backups || !slices.Contains(o.GetFinalizers(), workerFinalizer)) {
				continue
			}
			// Repository probes run beside the controller. PVC Jobs must run
			// in the namespace of the claim.
			scoped := c
			if r != repos {
				scoped.namespace = o.GetNamespace()
			}
			result, err := scoped.sync(ctx, r, o)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s %s/%s: %w", r.Resource, scoped.namespace, o.GetName(), err))
			}
			results = append(results, result)
		}
	}
	return compose.Merge(results...), errors.Join(failures...)
}

const workerFinalizer = "backup.chomage.dev/worker-cleanup"

func (c reconciler) sync(ctx context.Context, r resource, o *object) (base.Result, error) {
	// External executors own their transfers and status. Only a PVC
	// request authorizes this controller to create a worker Job.
	if r != repos && field(o, "spec", "externalVolume", "driver") != "" {
		return base.Result{State: base.Converged}, nil
	}
	old, _, _ := u.NestedMap(o.Object, "status")
	terminal := old["phase"] == "Succeeded" || old["phase"] == "Failed"
	request := c.api(r)
	cleanup := terminal && old["jobName"] != nil && old["cleanup"] != "Complete"
	if ns := field(o, "spec", "sourceNamespace"); r == backups && ns != "" && ns != o.GetNamespace() {
		c.namespace = ns
		// Kubernetes cannot garbage-collect a Job across namespaces. Register
		// cleanup before creation, even if the first status write never succeeds.
		finalizers := o.GetFinalizers()
		deleting := o.GetDeletionTimestamp() != nil
		if deleting {
			done, err := c.removeWorker(ctx, o, backupJobName(o))
			if err != nil || !done {
				return base.Result{State: base.Pending}, err
			}
		}
		need := !deleting && (!terminal || cleanup)
		if need != slices.Contains(finalizers, workerFinalizer) {
			if need {
				o.SetFinalizers(append(finalizers, workerFinalizer))
			} else {
				o.SetFinalizers(slices.DeleteFunc(finalizers, func(f string) bool { return f == workerFinalizer }))
			}
			_, err := request.Update(ctx, o, meta.UpdateOptions{})
			return base.Result{State: base.Pending}, err
		}
	}
	if r != repos && cleanup {
		done, err := c.removeWorker(ctx, o, field(o, "status", "jobName"))
		if err != nil || !done {
			return base.Result{State: base.Pending}, err
		}
		old["cleanup"] = "Complete"
		o.Object["status"] = old
		_, err = request.UpdateStatus(ctx, o, meta.UpdateOptions{})
		return base.Result{State: base.Pending}, err
	}
	next, err := c.observe(ctx, r, o, old)
	if err != nil {
		return base.Result{}, err
	}
	if next == nil {
		return base.Result{State: base.Pending}, nil
	}
	phase, reason := next["phase"], next["reason"]
	if r == repos {
		next = repositoryStatus(o, next)
	}
	if !reflect.DeepEqual(old, next) {
		o.Object["status"] = next
		_, err = request.UpdateStatus(ctx, o, meta.UpdateOptions{})
		// Persist failure before stopping the worker so a restart cannot
		// recreate the Job against a different claim.
		if err == nil && r == backups && (reason == "SourceChanged" || reason == "SourceApprovalConflict") {
			_, err = c.removeWorker(ctx, o, field(o, "status", "jobName"))
		}
		return base.Result{State: base.Pending}, err
	}
	switch phase {
	case "Succeeded":
		return base.Result{State: base.Converged}, nil
	case "Failed", "Pending":
		return base.Result{State: base.Blocked, Message: fmt.Sprintf("%s/%s: %v", r.Resource, o.GetName(), reason)}, nil
	default:
		return base.Result{State: base.Unknown}, nil
	}
}

func status(phase, reason string) fields { return fields{"phase": phase, "reason": reason} }

func (c reconciler) observe(ctx context.Context, r resource, o *object, old fields) (fields, error) {
	var inputs map[string]string
	repo := o
	claimName := field(o, "spec", "destination")
	if r != repos {
		if old["phase"] == "Succeeded" || old["phase"] == "Failed" {
			return old, nil
		}
		job, err := c.findWorker(ctx, o)
		if err != nil {
			return nil, err
		}
		if job != nil {
			return c.jobStatus(ctx, o, job, old)
		}
		if old["jobUID"] != nil {
			return status("Failed", "JobLost"), nil
		}
		if r == backups {
			claimName = field(o, "spec", "source")
			uid, state, err := c.checkSource(ctx, claimName)
			if state != nil || err != nil {
				return state, err
			}
			inputs = map[string]string{sourceUID: uid}
		}
		repo, err = c.api(repos).Get(ctx, field(o, "spec", "repository"), meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return status("Pending", "RepositoryMissing"), nil
		}
		if err != nil {
			return nil, err
		}
		if repo.GetDeletionTimestamp() != nil || !repositoryReady(repo) {
			return status("Pending", "RepositoryUnavailable"), nil
		}
	}
	if !config.ValidEndpoint(field(repo, "spec", "url")) {
		return status("Failed", "InvalidRepository"), nil
	}
	name := backupJobName(o)
	if r == restores {
		uid, reason, err := c.checkDestination(ctx, claimName)
		if err != nil || reason != "" {
			return status("Pending", reason), err
		}
		name = restoreJobName(claimName)
		inputs = map[string]string{destinationUID: uid}
	}
	secret, reason, err := c.credential(ctx, repo)
	if err != nil {
		return nil, err
	}
	if r == repos {
		name = "check-" + string(repo.GetUID())
		if secret != nil {
			inputs = map[string]string{credentialVersion: secret.GetResourceVersion(), requestedID: field(repo, "spec", "repositoryID")}
		}
		if state, err := c.observeProbe(ctx, repo, name, inputs); err != nil || state != nil {
			return state, err
		}
	}
	if reason != "" {
		return status("Pending", reason), nil
	}
	job, err := c.newJob(name, o, repo, secret.GetName(), claimName)
	if err != nil {
		return nil, err
	}
	if inputs != nil {
		job.SetAnnotations(inputs)
	}
	live, err := c.api(jobs).Create(ctx, job, meta.CreateOptions{})
	if err != nil {
		if r == restores && apierrors.IsAlreadyExists(err) {
			current, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
			if apierrors.IsNotFound(err) || (err == nil && !meta.IsControlledBy(current, o)) {
				return status("Pending", "DestinationInUse"), nil
			}
			if err != nil {
				return nil, err
			}
			return c.jobStatus(ctx, o, current, old)
		}
		phase := "Pending"
		if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
			phase = "Failed"
		}
		return status(phase, "JobCreationFailed"+string(apierrors.ReasonForError(err))), nil
	}
	return c.jobStatus(ctx, o, live, nil)
}

func owner(o *object) meta.OwnerReference {
	return meta.OwnerReference{APIVersion: o.GetAPIVersion(), Kind: o.GetKind(), Name: o.GetName(), UID: o.GetUID(), Controller: new(true)}
}

const annotation = "credentials.chomage.dev/repository"

// The credential reference is immutable. Never adopt another request or write Secret data.
func (c reconciler) credential(ctx context.Context, repo *object) (*object, string, error) {
	name := "repository-" + string(repo.GetUID())
	ref := field(repo, "spec", "credentialRef", "name")
	s, err := c.api(secrets).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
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
