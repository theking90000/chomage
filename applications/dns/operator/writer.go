package operator

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/applications/dns/api"
	"github.com/theking90000/chomage/applications/dns/evidence"
	"github.com/theking90000/chomage/applications/dns/plan"
)

var writerGVR = schema.GroupVersionResource{Group: "workloads.chomage.dev", Version: "v1", Resource: "restrictedworkloads"}
var errWriter = errors.New("cannot verify restricted writer or its credential binding")

const writerImage = "registry.k8s.io/external-dns/external-dns@sha256:1854499e2b08cee47c40a08e356bff20dcb192dbcfde8378fc3f900f12cad5a3"

func writerName(z api.DNSZone) string { return "dns-" + string(z.UID) }

func writerOwner(z api.DNSZone) map[string]any {
	return map[string]any{"apiVersion": api.Group + "/" + api.Version, "kind": "DNSZone", "name": z.Name, "uid": string(z.UID)}
}

// The workload authority resolves the opaque Key and provides a complete
// observation even before a writer can start. Only that authority can expose
// the provider's native credential environment to the restricted process.
func writerSpec(id string, z api.DNSZone) map[string]any {
	return map[string]any{
		"owner": writerOwner(z), "installationID": id, "provider": z.Spec.Provider, "domain": z.Spec.Domain, "zoneID": z.Spec.ZoneID,
		"key": z.Spec.Key, "zoneGeneration": z.Generation, "image": writerImage,
		"permitAnnotation": "dns.chomage.dev/permit",
		"guards":           []any{"exclusive-writer", "current-permit-each-attempt", "complete-source-each-pass", "explicit-withdrawal-only", "conditional-ownership-each-attempt", "stop-on-expiry"},
		"observation":      map[string]any{"complete": true, "includeOwnership": true, "includeSourceRevisions": true, "independentOfExecution": true},
	}
}

func readWriter(ctx context.Context, c dynamic.Interface, id string, z api.DNSZone) (*unstructured.Unstructured, error) {
	obj, err := c.Resource(writerGVR).Namespace(api.Namespace).Get(ctx, writerName(z), metav1.GetOptions{})
	var status *apierrors.StatusError
	if apierrors.IsNotFound(err) && errors.As(err, &status) && status.ErrStatus.Details != nil && status.ErrStatus.Details.Name == writerName(z) {
		return nil, nil
	}
	if err != nil {
		return nil, errWriter
	}
	spec, _ := obj.Object["spec"].(map[string]any)
	if obj.GetUID() == "" || obj.GetResourceVersion() == "" || obj.GetGeneration() < 1 || obj.GetNamespace() != api.Namespace || obj.GetName() != writerName(z) ||
		obj.GetAPIVersion() != writerGVR.GroupVersion().String() || obj.GetKind() != "RestrictedWorkload" ||
		len(obj.GetOwnerReferences()) != 0 || !reflect.DeepEqual(spec["owner"], writerOwner(z)) ||
		spec["installationID"] != id || spec["domain"] != z.Spec.Domain || spec["provider"] != z.Spec.Provider || spec["zoneID"] != z.Spec.ZoneID {
		return nil, errWriter
	}
	return obj, nil
}

// Preserve the canonical destination across credential changes. A different
// account or hosted zone requires a separate declaration and verified move.
func resolveWriter(obj *unstructured.Unstructured, id string, z api.DNSZone, now time.Time) (map[string]any, plan.Binding, error) {
	if obj == nil || obj.GetDeletionTimestamp() != nil || obj.GetGeneration() < 1 {
		return nil, plan.Binding{}, errWriter
	}
	spec, _ := obj.Object["spec"].(map[string]any)
	status, _ := obj.Object["status"].(map[string]any)
	b, _ := status["binding"].(map[string]any)
	account, _ := b["accountID"].(string)
	zoneID, _ := b["zoneID"].(string)
	keyUID, _ := b["keyUID"].(string)
	revision, _ := b["keyRevision"].(string)
	expiry, _ := b["validUntil"].(string)
	until, err := time.Parse(time.RFC3339Nano, expiry)
	zone := evidence.Zone{Provider: z.Spec.Provider, InstallationID: id, AccountID: account, ZoneID: zoneID, Domain: z.Spec.Domain}
	destination := map[string]any{"accountID": account, "zoneID": zoneID}
	if err != nil || !now.Before(until) || zone.Validate() != nil || z.Status.ZoneID != "" && z.Status.ZoneID != zoneID || z.Spec.ZoneID != "" && z.Spec.ZoneID != zoneID ||
		status["observedGeneration"] != obj.GetGeneration() || b["approved"] != true || keyUID == "" || revision == "" ||
		b["key"] != z.Spec.Key || b["installationID"] != id || b["provider"] != z.Spec.Provider || b["domain"] != z.Spec.Domain ||
		spec["key"] != z.Spec.Key || spec["zoneGeneration"] != z.Generation ||
		spec["destination"] != nil && !reflect.DeepEqual(spec["destination"], destination) {
		return nil, plan.Binding{}, errWriter
	}
	want := writerSpec(id, z)
	want["destination"] = destination
	want["workload"] = map[string]any{
		"credential":      map[string]any{"keyUID": keyUID, "keyRevision": revision, "profile": "external-dns"},
		"sourceNamespace": zone.Namespace(),
		"rules": []any{
			map[string]any{"apiGroups": []any{"externaldns.k8s.io"}, "resources": []any{"dnsendpoints"}, "verbs": []any{"get", "list", "watch"}},
			map[string]any{"apiGroups": []any{"externaldns.k8s.io"}, "resources": []any{"dnsendpoints/status"}, "verbs": []any{"update"}},
		},
		"args": []any{"--once", "--source=crd", "--provider=" + zone.Provider, "--registry=txt", "--policy=sync",
			"--namespace=" + zone.Namespace(), "--domain-filter=" + zone.Domain, "--zone-id-filter=" + zone.ZoneID,
			"--txt-owner-id=" + zone.OwnerID(), "--txt-prefix=" + evidence.TXTPrefix,
			"--managed-record-types=A", "--managed-record-types=AAAA", "--managed-record-types=CNAME", "--managed-record-types=TXT", "--managed-record-types=SRV",
			"--txt-cache-interval=0s", "--provider-cache-time=0s"},
	}
	return want, plan.Binding{Generation: z.Generation, Zone: zone, ValidUntil: until}, nil
}

func writerBinding(obj *unstructured.Unstructured, id string, z api.DNSZone, now time.Time) (plan.Binding, error) {
	want, b, err := resolveWriter(obj, id, z, now)
	if err != nil {
		return plan.Binding{}, err
	}
	ready, _, _ := unstructured.NestedBool(obj.Object, "status", "sourceReady")
	if !ready || !reflect.DeepEqual(obj.Object["spec"], want) {
		return plan.Binding{}, errWriter
	}
	return b, nil
}

// A successful write is never evidence of readiness or removal. Re-read the
// workload on the next pass, including after a conflict or a lost response.
func writer(ctx context.Context, c dynamic.Interface, id string, z api.DNSZone, retire bool, observed ...*unstructured.Unstructured) (*unstructured.Unstructured, error) {
	if os.Getenv("EXTERNAL_DNS_IMAGE") != writerImage || !evidence.ValidInstallationID(id) || z.UID == "" || z.Generation < 1 {
		return nil, errWriter
	}
	obj, err := readWriter(ctx, c, id, z)
	if err != nil {
		return nil, err
	}
	client := c.Resource(writerGVR).Namespace(api.Namespace)
	if retire {
		if obj == nil || obj.GetDeletionTimestamp() != nil {
			return obj, nil
		}
		uid, rv := obj.GetUID(), obj.GetResourceVersion()
		if len(observed) != 1 || observed[0] == nil || observed[0].GetUID() != uid || observed[0].GetResourceVersion() != rv {
			return obj, errWriter
		}
		if err := client.Delete(ctx, obj.GetName(), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}); err != nil {
			return obj, errWriter
		}
		return obj, nil
	}
	want := writerSpec(id, z)
	if obj == nil {
		if z.DeletionTimestamp != nil {
			return nil, errWriter
		}
		obj = &unstructured.Unstructured{Object: map[string]any{"apiVersion": writerGVR.GroupVersion().String(), "kind": "RestrictedWorkload", "spec": want}}
		obj.SetName(writerName(z))
		obj.SetNamespace(api.Namespace)
		if _, err := client.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
			return nil, errWriter
		}
		return nil, nil
	}
	if obj.GetDeletionTimestamp() != nil {
		return nil, errWriter
	}
	spec := obj.Object["spec"].(map[string]any)
	if spec["key"] == z.Spec.Key && spec["zoneGeneration"] == z.Generation {
		want, _, err = resolveWriter(obj, id, z, time.Now())
		if err != nil {
			return obj, nil
		}
		if reflect.DeepEqual(spec, want) {
			return obj, nil
		}
	} else if spec["destination"] != nil {
		want["destination"] = spec["destination"]
	}
	obj.Object["spec"] = want
	if _, err := client.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		return nil, errWriter
	}
	return nil, nil
}
