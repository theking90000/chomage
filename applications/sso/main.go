// SSO projects Chomage requests onto the Pocket ID operator's Kubernetes API.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type resource = schema.GroupVersionResource

var (
	sso          = schema.GroupVersion{Group: "sso.chomage.dev", Version: "v1"}
	pocket       = schema.GroupVersion{Group: "pocketid.internal", Version: "v1alpha1"}
	configs      = resource{Version: "v1", Resource: "configmaps"}
	clients      = sso.WithResource("oidcclients")
	groups       = sso.WithResource("ssogroups")
	users        = sso.WithResource("ssousers")
	applications = pocket.WithResource("pocketidoidcclients")
	policies     = pocket.WithResource("pocketidclaimmappingpolicies")
	teams        = pocket.WithResource("pocketidusergroups")
	accounts     = pocket.WithResource("pocketidusers")
)

const selector = "sso.chomage.dev/client=true"

func main() {
	api, watches, err := controller.InCluster(15 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	ns := os.Getenv("POD_NAMESPACE")
	if ns == "" {
		log.Fatal("POD_NAMESPACE is required")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if len(os.Args) == 2 && os.Args[1] == "pre-delete" {
		if err := cleanup(ctx, api, ns, os.Getenv("RELEASE_NAME")); err != nil {
			log.Fatal(err)
		}
		return
	}
	r := reconciler{api: api, namespace: ns, issuer: os.Getenv("ISSUER"), username: os.Getenv("ADMIN_USERNAME"), email: os.Getenv("ADMIN_EMAIL")}
	if len(os.Args) != 1 || r.issuer == "" || r.username == "" || r.email == "" {
		log.Fatal("expected controller configuration or pre-delete")
	}
	cfg := controller.Config{Interval: time.Minute, Timeout: 5 * time.Minute, WakeOnReconnect: true, Watches: []controller.Watch{
		{Resource: configs, LabelSelector: selector}, {Resource: clients, GenerationOnly: true},
		{Resource: groups, Namespace: ns, GenerationOnly: true}, {Resource: users, Namespace: ns, GenerationOnly: true},
		{Resource: applications}, {Resource: policies}, {Resource: teams, Namespace: ns}, {Resource: accounts, Namespace: ns},
	}}
	edge := os.Getenv("SSO_EDGE")
	if edge != "" {
		cfg.Watches = append(cfg.Watches, controller.Watch{Resource: routes, Namespace: ns, FieldSelector: "metadata.name=" + routeName})
	}
	if err := cfg.Run(ctx, compose.Group{exposure{r, edge}, r}, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
