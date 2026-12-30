package secrets

import (
	"strings"
	"testing"
	"testing/synctest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/packages/controller"
)

func TestSecretWakeups(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := fake.NewSimpleDynamicClient(runtime.NewScheme())
		stream := watch.NewRaceFreeFake()
		client.PrependWatchReactor("secrets", func(ktesting.Action) (bool, watch.Interface, error) {
			return true, stream, nil
		})
		changes := make(chan struct{}, 1)
		stop := (controller.Config{Watches: Watches()}).Listen(t.Context(), client, changes)
		defer stop()
		synctest.Wait()

		data := map[string]any{}
		obj := &unstructured.Unstructured{Object: map[string]any{"data": data}}
		obj.SetUID("consumer")
		check := func(event watch.EventType, want bool) {
			t.Helper()
			stream.Action(event, obj.DeepCopy())
			synctest.Wait()
			select {
			case <-changes:
				if !want {
					t.Error("unexpected wakeup")
				}
			default:
				if want {
					t.Error("missing wakeup")
				}
			}
		}

		check(watch.Added, false)
		obj.SetAnnotations(map[string]string{"other.example/token": "ignored"})
		check(watch.Modified, false)
		check(watch.Deleted, false)

		obj.SetUID("annotated")
		obj.SetAnnotations(map[string]string{prefix + "token": "first"})
		check(watch.Added, true)
		data["token"] = "YQ=="
		check(watch.Modified, true)
		data["other"] = "Yg=="
		obj.SetResourceVersion("3")
		obj.SetAnnotations(map[string]string{prefix + "token": "first", "other.example/token": "changed"})
		check(watch.Modified, false)
		data["token"] = "Yw=="
		check(watch.Modified, true)
		data["token"] = ""
		check(watch.Modified, true)
		delete(data, "token")
		check(watch.Modified, true)
		obj.SetAnnotations(map[string]string{prefix + "token": "second"})
		check(watch.Modified, true)
		obj.SetAnnotations(nil)
		check(watch.Modified, true)
		check(watch.Modified, false)

		obj.Object["type"] = "kubernetes.io/dockerconfigjson"
		obj.SetAnnotations(map[string]string{prefix + "dockerconfigjson": "pull", prefix + "token": "first"})
		check(watch.Modified, true)
		data["dockerconfigjson"] = "e30="
		check(watch.Modified, false)
		data[".dockerconfigjson"] = "e30="
		check(watch.Modified, true)
		check(watch.Modified, false)
		// A finalizer can delay Deleted after reconciliation stops managing the Secret.
		obj.SetFinalizers([]string{"example.org/hold"})
		check(watch.Modified, false)
		now := metav1.Now()
		obj.SetDeletionTimestamp(&now)
		check(watch.Modified, true)
		check(watch.Modified, false)
		check(watch.Deleted, true)
	})
}

func TestSecretRevisionIsPrivateToWatch(t *testing.T) {
	const value = "c3ludGhldGlj"
	obj := &unstructured.Unstructured{Object: map[string]any{"data": map[string]any{"token": value}}}
	obj.SetAnnotations(map[string]string{prefix + "token": "example"})
	revision := Watches()[0].Revision(obj)
	if strings.Contains(revision, value) || revision == Watches()[0].Revision(obj) {
		t.Fatal("Secret revision exposes data or is reusable across watches")
	}
}
