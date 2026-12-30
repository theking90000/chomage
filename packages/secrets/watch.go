package secrets

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/packages/controller"
)

// Watches observes credential requests, target key drift and the start of deletion.
// A repair can prompt a fresh observation, which writes nothing at convergence.
func Watches() []controller.Watch {
	// Keep only a keyed digest in the controller. An unkeyed digest would
	// allow guessing low-entropy values from the revision alone.
	var digestKey [32]byte
	rand.Read(digestKey[:])
	revision := func(obj *unstructured.Unstructured) string {
		annotations := obj.GetAnnotations()
		var keys []string
		for annotation := range annotations {
			if _, ok := requestedKey(obj, annotation); ok {
				keys = append(keys, annotation)
			}
		}
		if len(keys) == 0 {
			return ""
		}
		slices.Sort(keys)
		mac := hmac.New(sha256.New, digestKey[:])
		fmt.Fprintf(mac, "%t", obj.GetDeletionTimestamp() != nil)
		for _, annotation := range keys {
			key, _ := requestedKey(obj, annotation)
			value, found, _ := unstructured.NestedString(obj.Object, "data", key)
			fmt.Fprintf(mac, "%t", found)
			for _, field := range []string{key, annotations[annotation], value} {
				fmt.Fprintf(mac, "%d:", len(field))
				mac.Write([]byte(field))
			}
		}
		return string(mac.Sum(nil))
	}
	return []controller.Watch{{Resource: secrets, Revision: revision, IgnoreEmptyRevision: true}}
}
