package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"google.golang.org/grpc"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/component-base/cli"
	"k8s.io/kubernetes/cmd/kube-scheduler/app"
)

const driver = "portable.storage.chomage.dev"

func main() {
	if len(os.Args) < 2 {
		log.Fatal("expected scheduler, node or controller")
	}
	mode := os.Args[1]
	if mode == "scheduler" {
		os.Args = append(os.Args[:1], os.Args[2:]...)
		os.Exit(cli.Run(app.NewSchedulerCommand(app.WithPlugin(pluginName, newPlugin))))
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg.QPS = 50
	cfg.Burst = 100
	s := &server{store: store{dynamic.NewForConfigOrDie(cfg)}, node: os.Getenv("NODE_NAME")}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	g := grpc.NewServer()
	csi.RegisterIdentityServer(g, s)
	switch mode {
	case "controller":
		csi.RegisterControllerServer(g, s)
		go s.serveMetrics(ctx)
		if os.Getenv("POD_ROUTING") == "true" {
			go s.serveRouting(ctx)
		}
		go s.retention(ctx)
	case "node":
		if s.node == "" {
			log.Fatal("missing NODE_NAME")
		}
		csi.RegisterNodeServer(g, s)
	default:
		log.Fatal("unknown mode")
	}
	const socket = "/csi/csi.sock"
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		log.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		log.Fatal(err)
	}
	go s.run(ctx)
	go func() { <-ctx.Done(); g.Stop() }()
	if err := g.Serve(l); err != nil {
		log.Fatal(err)
	}
}
