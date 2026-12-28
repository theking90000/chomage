package server

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"

	"github.com/sirupsen/logrus"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apiextensions-apiserver/pkg/apiserver"
	crdoptions "k8s.io/apiextensions-apiserver/pkg/cmd/server/options"
	"k8s.io/apiextensions-apiserver/pkg/generated/openapi"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/authenticatorfactory"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizerfactory"
	namer "k8s.io/apiserver/pkg/endpoints/openapi"
	"k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/options"
	"k8s.io/apiserver/pkg/storage/storagebackend"
	"k8s.io/apiserver/pkg/util/compatibility"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/klog/v2"
)

func init() {
	// The embedded API server and Kine use process-wide loggers.
	klog.SetSlogLogger(slog.New(slog.DiscardHandler))
	logrus.SetOutput(io.Discard)
}

// Keep conversion local, including when a client submits a multi-version CRD.
type localOnly struct{}

func (localOnly) Handles(op admission.Operation) bool {
	return op == admission.Create || op == admission.Update
}

func (localOnly) Validate(_ context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	crd, ok := a.GetObject().(*apiextensions.CustomResourceDefinition)
	if ok && crd.Spec.Conversion != nil && crd.Spec.Conversion.Strategy == apiextensions.WebhookConverter {
		return admission.NewForbidden(a, errors.New("local Resources does not support conversion webhooks"))
	}
	return nil
}

func start(ctx context.Context) ([]byte, error) {
	c := server.NewRecommendedConfig(apiserver.Codecs)
	c.EffectiveVersion = compatibility.DefaultBuildEffectiveVersion()
	c.MergedResourceConfig = apiserver.DefaultAPIResourceConfigSource()
	c.OpenAPIV3Config = server.DefaultOpenAPIV3Config(openapi.GetOpenAPIDefinitions, namer.NewDefinitionNamer(apiserver.Scheme, scheme.Scheme))
	c.AdmissionControl = localOnly{}
	c.EnableProfiling = false

	storage := options.NewEtcdOptions(storagebackend.NewDefaultConfig("/registry", apiserver.Codecs.LegacyCodec(v1.SchemeGroupVersion)))
	// Read directly from in-memory Kine. A cold watch cache can reject the
	// first list of a newly established resource with a one-second retry.
	storage.EnableWatchCache = false
	if err := startStorage(ctx, &storage.StorageConfig.Transport); err != nil {
		return nil, err
	}
	if err := storage.ApplyTo(&c.Config); err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c.ExternalAddress = listener.Addr().String()
	serving := &options.SecureServingOptions{Listener: listener}
	if err := serving.WithLoopback().ApplyToConfig(&c.Config); err != nil {
		return nil, err
	}
	const sessionGroup = "resources:local"
	token := rand.Text()
	c.Authentication.Authenticator = authenticatorfactory.NewFromTokens(map[string]*user.DefaultInfo{
		token: {Name: "resources", Groups: []string{sessionGroup}},
	}, nil)
	c.Authorization.Authorizer = authorizerfactory.NewPrivilegedGroups(user.SystemPrivilegedGroup, sessionGroup)

	config := apiserver.Config{GenericConfig: c, ExtraConfig: apiserver.ExtraConfig{
		CRDRESTOptionsGetter: crdoptions.NewCRDRESTOptionsGetter(*storage, c.ResourceTransformers, c.StorageObjectCountTracker),
	}}
	completed := config.Complete()
	// In standalone mode there is no parent API server to serve /apis.
	completed.GenericConfig.EnableDiscovery = true
	s, err := completed.New(server.NewEmptyDelegate())
	if err != nil {
		return nil, err
	}
	prepared := s.GenericAPIServer.PrepareRun()
	go prepared.RunWithContext(ctx)

	loopback := c.LoopbackClientConfig
	k := api.NewConfig()
	k.Clusters["local"] = &api.Cluster{Server: loopback.Host, TLSServerName: loopback.ServerName, CertificateAuthorityData: loopback.CAData}
	k.AuthInfos["local"] = &api.AuthInfo{Token: token}
	k.Contexts["local"] = &api.Context{Cluster: "local", AuthInfo: "local"}
	k.CurrentContext = "local"
	return clientcmd.Write(*k)
}
