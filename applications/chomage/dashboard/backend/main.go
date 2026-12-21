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
	"syscall"
	"time"
)

const address = "127.0.0.1:8080"

var errSetup = errors.New("invalid dashboard configuration")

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
	web, err := os.OpenRoot("/opt/chomage/web")
	if err != nil {
		return errSetup
	}
	defer web.Close()
	handler := newDashboard(web, os.Getenv("CHOMAGE_ALLOW_EDITS") == "true")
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
