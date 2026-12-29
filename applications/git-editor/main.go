// Command git-editor edits the branch selected by a single GitSync.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/go-git/go-git/v6/plumbing/client"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/packages/git/editor"
)

type server struct {
	syncs dynamic.ResourceInterface
	name  string
}

func main() {
	name := os.Getenv("GIT_SYNC")
	if name == "" {
		log.Fatal("GIT_SYNC is required")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal("cannot load in-cluster access")
	}
	api, err := dynamic.NewForConfig(cfg)
	if err != nil {
		log.Fatal("cannot initialize Kubernetes client")
	}
	s := server{api.Resource(schema.GroupVersionResource{Group: "git.chomage.dev", Version: "v1", Resource: "gitsyncs"}), name}
	// Access is through an authorized Kubernetes port-forward only.
	srv := http.Server{Addr: "127.0.0.1:8080", Handler: s.routes(), ReadTimeout: 15 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 30 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

type target struct{ url, branch string }

func (s server) target(ctx context.Context) (target, error) {
	obj, err := s.syncs.Get(ctx, s.name, metav1.GetOptions{})
	if err != nil || obj.GetDeletionTimestamp() != nil {
		return target{}, errors.New("cannot read active GitSync/" + s.name)
	}
	spec, _, err := unstructured.NestedStringMap(obj.Object, "spec")
	if err != nil || spec["branch"] == "" {
		return target{}, errors.New("invalid GitSync/" + s.name)
	}
	u, err := url.Parse(spec["url"])
	if err != nil || u.Scheme != "ssh" || u.Hostname() == "" || len(u.Path) < 2 || u.RawQuery != "" || u.Fragment != "" {
		return target{}, errors.New("invalid SSH URL in GitSync/" + s.name)
	}
	if _, ok := u.User.Password(); ok {
		return target{}, errors.New("unexpected password in GitSync URL")
	}
	return target{spec["url"], spec["branch"]}, nil
}

func (t target) open(ctx context.Context) (*editor.Branch, error) {
	data, err := os.ReadFile("/var/run/chomage/ssh")
	if err != nil {
		return nil, errors.New("cannot read mounted writer Credential")
	}
	defer clear(data)
	auth, err := writerAuth(data)
	if err != nil {
		return nil, errors.New("invalid SSH writer Credential")
	}
	b, err := editor.OpenBranch(ctx, t.url, t.branch, client.WithSSHAuth(auth))
	if err != nil {
		return nil, errors.New("cannot open GitSync branch, check SSH access, host key and declarations")
	}
	return b, nil
}
