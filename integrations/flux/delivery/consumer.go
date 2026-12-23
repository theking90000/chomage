package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/release"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	credentialImage   = "chomage.dev/credential-image"
	credentialBinding = "chomage.dev/credential-binding"
)

var errConsumer = errors.New("unverified credential consumer or Secret, check namespace ownership and access")
var errProjection = errors.New("could not verify the selected opaque Key projection, recheck the checkout and rerun bootstrap")
var errConsumerPending = errors.New("waiting for the selected Application, HelmRelease, runtime account and requested APIs")

// This is also the nonsecret identity stored on the Pod and immutable Secret.
// A reused Application name or changed values cannot select the old projection.
type consumer struct {
	Key         string `json:"key"`
	Revision    string `json:"revision"`
	Application string `json:"application"`
	UID         string `json:"applicationUID"`
	Chart       string `json:"chart"`
	Digest      string `json:"digest"`
	Spec        string `json:"releaseSpec"`
	Image       string `json:"image"`
}

type CredentialStatus struct {
	consumer
	Namespace string `json:"namespace"`
	Ready     bool   `json:"ready"`
}

func repository(s string) bool {
	return strings.Contains(s, "/") && (coreapi.Registry{Repository: s}).Valid()
}

func (b consumer) valid() bool {
	image, digest, _ := strings.Cut(b.Image, "@")
	return coreapi.OpaqueKeyName(b.Key) && coreapi.Digest(b.Revision) && coreapi.ApplicationName(b.Application) && b.Application != coreapi.PlatformName &&
		coreapi.UUID(b.UID) && repository(b.Chart) && coreapi.Digest(b.Digest) && coreapi.Digest(b.Spec) && repository(image) && coreapi.Digest(digest)
}

func (b consumer) describe() string {
	return fmt.Sprintf("Key/%s revision %s to Application/%s UID %s, oci://%s@%s, release spec %s, image %s, Pod %s/consumer, default account without API token, read-only /var/run/chomage/credential", b.Key, b.Revision, b.Application, b.UID, b.Chart, b.Digest, b.Spec, b.Image, b.namespace())
}

func (b consumer) annotation() string {
	data, _ := json.Marshal(b)
	return string(data)
}

func (b consumer) secretName() string {
	sum := sha256.Sum256([]byte(b.annotation()))
	return fmt.Sprintf("payload-%x", sum[:16])
}

func (b consumer) namespace() string { return flux.CredentialNamespace(b.Key).Metadata.Name }

func (k client) boundObject(b consumer, kind, name string, fields kubernetes.Fields) kubernetes.Object {
	o := kubernetes.Resource("v1", kind, b.namespace(), name, fields)
	o.Metadata.Labels = map[string]string{flux.CredentialLabel: b.Key}
	o.Metadata.Annotations = map[string]string{credentialBinding: b.annotation()}
	return flux.Owned(k.config, []kubernetes.Object{o})[0]
}

func (k client) payload(b consumer, data any) kubernetes.Object {
	return k.boundObject(b, "Secret", b.secretName(), kubernetes.Fields{"type": "Opaque", "immutable": true, "data": kubernetes.Fields{"credential": data}})
}

// A scheduling gate lets bootstrap inspect the actual admitted Pod before
// it can mount a Secret. No chart values, workload installer or runtime
// account can change this specification.
func (k client) consumerPod(b consumer, gated bool) kubernetes.Object {
	type fields = kubernetes.Fields
	spec := fields{
		"serviceAccountName": "default", "automountServiceAccountToken": false, "enableServiceLinks": false,
		"restartPolicy": "Always", "terminationGracePeriodSeconds": 30, "schedulerName": "default-scheduler", "dnsPolicy": "ClusterFirst",
		"securityContext": fields{"runAsNonRoot": true, "runAsUser": 65532, "runAsGroup": 65532, "fsGroup": 65532, "seccompProfile": fields{"type": "RuntimeDefault"}},
		"volumes":         []fields{{"name": "credential", "secret": fields{"secretName": b.secretName(), "defaultMode": 0440}}},
		"containers": []fields{{"name": flux.CredentialConsumer, "image": b.Image, "imagePullPolicy": "IfNotPresent",
			"terminationMessagePath": "/dev/termination-log", "terminationMessagePolicy": "File", "resources": fields{},
			"securityContext": fields{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": fields{"drop": []string{"ALL"}}},
			"volumeMounts":    []fields{{"name": "credential", "mountPath": "/var/run/chomage", "readOnly": true}},
			"readinessProbe":  fields{"exec": fields{"command": []string{"/chomage-ready", b.Revision}}, "timeoutSeconds": 1, "periodSeconds": 10, "successThreshold": 1, "failureThreshold": 3},
		}},
	}
	if gated {
		spec["schedulingGates"] = []fields{{"name": flux.CredentialGate}}
	}
	return k.boundObject(b, "Pod", flux.CredentialConsumer, fields{"spec": spec})
}

func (k client) selectedConsumer(ctx context.Context, name string) (consumer, error) {
	request, ok := k.config.KeyDeliveries[name]
	if !ok {
		return consumer{}, nil
	}
	g, err := k.releaseIdentity(ctx, request.Application)
	if err != nil {
		return consumer{}, err
	}
	if g.uid == "" {
		return consumer{}, errConsumerPending
	}
	annotations, err := k.chartAnnotations(ctx, g.name)
	if err != nil {
		return consumer{}, err
	}
	pin := k.config.Applications[g.name]
	path, _ := k.config.PackagePath(pin.Package)
	b := consumer{Key: name, Revision: request.Revision, Application: g.name, UID: g.uid, Chart: path, Digest: g.digest, Spec: g.spec, Image: annotations[credentialImage]}
	if !b.valid() {
		return consumer{}, errors.New("expected a digest-pinned chomage.dev/credential-image in the verified chart")
	}
	ready, err := k.runtimeReady(ctx, g)
	if err != nil {
		return b, err
	}
	if !ready {
		return b, errConsumerPending
	}
	// A HelmRelease can already be ready while the chart's private API is
	// still awaiting approval. Recheck its identity after terminal review.
	if _, requested := annotations[release.UpstreamCRDs]; requested {
		if len(k.upstream[g.name]) == 0 {
			return b, errUpstream
		}
		for _, file := range k.upstream[g.name] {
			o, err := upstreamObject(k.config, g.name, g.uid, file)
			if err != nil {
				return b, err
			}
			live, err := k.stable(ctx, o)
			if err != nil {
				return b, err
			}
			if change, err := inspect(o, live); err != nil || change != nil {
				return b, errConsumerPending
			}
			ready, err := k.upstreamReady(ctx, o, live)
			if err != nil {
				return b, err
			}
			if !ready {
				return b, errConsumerPending
			}
		}
	}
	return b, nil
}

func consumed(pod kubernetes.Fields) bool {
	status := child(pod, "status")
	containers, _ := status["containerStatuses"].([]any)
	if status["phase"] != "Running" || len(containers) != 1 {
		return false
	}
	c, _ := containers[0].(kubernetes.Fields)
	if c["name"] != flux.CredentialConsumer || c["ready"] != true || child(child(c, "state"), "running") == nil {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	ready := false
	for _, item := range conditions {
		condition, _ := item.(kubernetes.Fields)
		if condition["type"] == "Ready" {
			if ready || condition["status"] != "True" {
				return false
			}
			ready = true
		}
	}
	return ready
}
