package kubernetes

import (
	"context"
	"errors"
	"net/netip"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var nodes = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}

// InternalIP returns the first valid internal address advertised by the named Node.
func InternalIP(ctx context.Context, k dynamic.Interface, machine string) (string, error) {
	node, err := k.Resource(nodes).Get(ctx, machine, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	addresses, _, err := unstructured.NestedSlice(node.Object, "status", "addresses")
	if err != nil {
		return "", err
	}
	for _, address := range addresses {
		entry, _ := address.(map[string]any)
		raw, _ := entry["address"].(string)
		if ip, err := netip.ParseAddr(raw); entry["type"] == "InternalIP" && err == nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("node has no internal IP")
}
