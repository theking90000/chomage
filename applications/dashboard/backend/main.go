// Command dashboard serves the private, port-forward-only Chomage console.
package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

const address = "127.0.0.1:8080"

type options struct {
	web      string
	platform platform
	// Only for the local browser fixture. Neither can grant production access.
	git  repository
	edit bool
}

var errSetup = errors.New("invalid dashboard configuration")

func configure() (options, error) {
	opt := options{web: "/opt/chomage/web", platform: platform{"/var/run/chomage", inCluster}}
	for _, name := range []string{"CHOMAGE_REPOSITORY", "CHOMAGE_GIT_DIR", "CHOMAGE_OBSERVE", "CHOMAGE_SYNC_NAMESPACE", "CHOMAGE_WORKLOAD_NAMESPACE", "CHOMAGE_FLUX_NAME"} {
		if os.Getenv(name) != "" {
			return opt, errSetup
		}
	}
	opt.git.local = os.Getenv("CHOMAGE_LOCAL_REPOSITORY")
	if opt.git.local == "" {
		if os.Getenv("CHOMAGE_WEB_DIR") != "" || os.Getenv("CHOMAGE_ALLOW_EDITS") != "" {
			return opt, errSetup
		}
		return opt, nil
	}
	// Local acceptance tests must never run with a projected service account.
	if _, err := os.Stat(accountDir); !errors.Is(err, os.ErrNotExist) || !fixture(opt.git.local) {
		return opt, errSetup
	}
	if web := os.Getenv("CHOMAGE_WEB_DIR"); web != "" {
		if !filepath.IsAbs(web) {
			return opt, errSetup
		}
		opt.web = web
	}
	switch os.Getenv("CHOMAGE_ALLOW_EDITS") {
	case "", "false":
	case "true":
		opt.edit = true
	default:
		return opt, errSetup
	}
	return opt, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func healthy() bool {
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}, CheckRedirect: noRedirect}
	response, err := client.Get("http://" + address + "/healthz")
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusNoContent
}

func run() error {
	opt, err := configure()
	if err != nil {
		return err
	}
	// The kernel enforces this per-file ceiling in child processes, including
	// Git's incoming pack, before any untrusted tree entries can be inspected.
	var limit syscall.Rlimit
	if err = syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		return errSetup
	}
	limit.Cur = min(limit.Cur, maxRepoBytes)
	if syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit) != nil {
		return errSetup
	}
	web, err := os.OpenRoot(opt.web)
	if err != nil {
		return errSetup
	}
	defer web.Close()
	handler := newDashboard(opt, web)
	if _, err = handler.asset("index.html"); err != nil {
		return errSetup
	}
	signals, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	server := http.Server{
		Addr: address, Handler: handler,
		BaseContext:       func(net.Listener) context.Context { return signals },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 75 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0),
	}
	done := make(chan struct{})
	go func() {
		<-signals.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
		close(done)
	}()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return errors.New("dashboard could not listen on loopback")
	}
	<-done
	return nil
}

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "health" && healthy() {
			return
		}
		os.Exit(1)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
