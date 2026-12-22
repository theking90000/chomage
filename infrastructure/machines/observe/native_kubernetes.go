package observe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured/unstructuredscheme"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/flowcontrol"

	"github.com/theking90000/chomage/infrastructure/networking/management"
)

type Kubernetes struct {
	api   *rest.RESTClient
	reads flowcontrol.RateLimiter
}

// Only accept a single already verified, self-contained client profile.
func NewKubernetes(raw []byte) (*Kubernetes, error) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(raw)
	if err != nil || len(cfg.CAData) == 0 || len(cfg.CertData) == 0 || len(cfg.KeyData) == 0 || cfg.Insecure || cfg.ExecProvider != nil || cfg.AuthProvider != nil {
		return nil, errors.New("invalid Kubernetes client profile")
	}
	cfg.Dial = management.DialContext
	cfg.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	cfg.NegotiatedSerializer = unstructuredscheme.NewUnstructuredNegotiatedSerializer()
	cfg.ContentType = "application/json"
	cfg.WarningHandler = rest.NoWarnings{}
	cfg.Timeout = 15 * time.Second
	// Keep writes paced independently of the larger read-only inventory.
	cfg.QPS, cfg.Burst = 25, 12
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, errors.New("invalid Kubernetes TLS profile")
	}
	httpClient.Transport = countingTransport{httpClient.Transport}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	api, err := rest.UnversionedRESTClientForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, errors.New("cannot initialize Kubernetes client")
	}
	return &Kubernetes{api: api, reads: flowcontrol.NewTokenBucketRateLimiter(100, 24)}, nil
}

func (k *Kubernetes) Close() { k.api.Client.CloseIdleConnections() }

func (k *Kubernetes) Request(ctx context.Context, method, path string, body []byte, limit int64) ([]byte, error) {
	req := k.api.Verb(method).RequestURI(path).MaxRetries(0)
	if method == http.MethodGet {
		req.Throttle(k.reads)
	}
	if method == http.MethodPatch {
		req.SetHeader("Content-Type", string(types.JSONPatchType))
	}
	if body != nil {
		req.Body(body)
	}
	stream, err := req.Stream(ctx)
	// A newly established CRD can still throttle the first list. Only retry
	// rejected reads. A write must go through its original verification again.
	for retry := 0; method == http.MethodGet && retry < 3 && apierrors.IsTooManyRequests(err); retry++ {
		seconds, ok := apierrors.SuggestsClientDelay(err)
		if !ok {
			seconds = 1 << retry
		}
		if seconds > 30 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(seconds) * time.Second):
		}
		stream, err = req.Stream(ctx)
	}
	if err != nil {
		// Drop the server's message and details, which may contain the payload.
		var status apierrors.APIStatus
		if errors.As(err, &status) {
			st := status.Status()
			return nil, fmt.Errorf("Kubernetes HTTP %d, %w", st.Code, apierrors.NewGenericServerResponse(int(st.Code), method, schema.GroupResource{}, "", "", 0, false))
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Only a transport failure can lead to checking a fresh machine.
		// Authentication failures or unexpected API replies must stop discovery.
		var network net.Error
		switch {
		case errors.As(err, &network) && network.Timeout():
			return nil, fmt.Errorf("Kubernetes connection timed out, %w", ErrRead)
		case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
			return nil, fmt.Errorf("Kubernetes endpoint unavailable, %w", ErrRead)
		}
		return nil, errors.New("Kubernetes transport or TLS verification failed")
	}
	defer stream.Close()
	b, err := io.ReadAll(io.LimitReader(stream, limit+1))
	if err != nil || int64(len(b)) > limit {
		clear(b)
		return nil, errors.New("incomplete or excessive Kubernetes response")
	}
	return b, nil
}
