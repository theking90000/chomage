package observe

import (
	"errors"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

type resources struct{ Requests map[string]string }
type container struct {
	Name          string
	Resources     resources
	RestartPolicy string
}
type pod struct {
	Metadata struct{ Name, Namespace string }
	Spec     struct {
		NodeName                   string
		Containers, InitContainers []container
		Resources                  resources
		Overhead                   map[string]string
	}
	Status struct {
		Phase      string
		Conditions []struct{ Type, Status string }
	}
}

var errMemory = errors.New("missing, invalid or excessive memory request")
var quantity = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([kMGTPE]i?|Ki|[mun]|[eE][+-]?[0-9]{1,2})?$`)

// Kubernetes quantities are exact decimal numbers. Round positive fractions
// upwards to bytes. Reject unsupported encodings instead of treating as zero.
func memory(s string) (int64, error) {
	if len(s) > 64 {
		return 0, errMemory
	}
	m := quantity.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0, errMemory
	}
	q, ok := new(big.Rat).SetString(m[1])
	if !ok {
		return 0, errMemory
	}
	suffix := m[2]
	base := int64(10)
	power := 0
	switch suffix {
	case "":
	case "m":
		power = -3
	case "u":
		power = -6
	case "n":
		power = -9
	case "Ki", "Mi", "Gi", "Ti", "Pi", "Ei":
		base = 1024
		power = strings.Index("KMGTPE", suffix[:1]) + 1
	case "k", "M", "G", "T", "P", "E":
		power = 3 * (strings.Index("kMGTPE", suffix) + 1)
	default:
		if len(suffix) < 2 || !strings.ContainsAny(suffix[:1], "eE") {
			return 0, errMemory
		}
		p, err := strconv.Atoi(suffix[1:])
		if err != nil {
			return 0, errMemory
		}
		power = p
	}
	exponent := int64(power)
	if exponent < 0 {
		exponent = -exponent
	}
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(base), big.NewInt(exponent), nil))
	if power < 0 {
		q.Quo(q, scale)
	} else {
		q.Mul(q, scale)
	}
	val, rem := new(big.Int).QuoRem(q.Num(), q.Denom(), new(big.Int))
	if rem.Sign() != 0 {
		val.Add(val, big.NewInt(1))
	}
	if !val.IsInt64() {
		return 0, errMemory
	}
	return val.Int64(), nil
}
func requested(m map[string]string) (int64, error) {
	v, ok := m["memory"]
	if !ok {
		return 0, nil
	}
	return memory(v)
}
func sum(a, b int64) (int64, error) {
	if b < 0 || a < 0 || a > math.MaxInt64-b {
		return 0, errMemory
	}
	return a + b, nil
}

// Init containers run sequentially except for restartable sidecars which
// overlap with later init containers and with all application containers.
func effective(p pod) (int64, error) {
	for _, c := range p.Status.Conditions {
		if (c.Type == "PodResizeInProgress" || c.Type == "PodResizePending") && c.Status == "True" {
			return 0, errors.New("resize in progress")
		}
	}
	steady, peak := int64(0), int64(0)
	for _, c := range p.Spec.InitContainers {
		v, err := requested(c.Resources.Requests)
		if err != nil {
			return 0, err
		}
		total, err := sum(steady, v)
		if err != nil {
			return 0, err
		}
		peak = max(peak, total)
		if c.RestartPolicy == "Always" {
			steady = total
		}
	}
	for _, c := range p.Spec.Containers {
		v, err := requested(c.Resources.Requests)
		if err != nil {
			return 0, err
		}
		steady, err = sum(steady, v)
		if err != nil {
			return 0, err
		}
	}
	total := max(peak, steady)
	if v, ok := p.Spec.Resources.Requests["memory"]; ok {
		var err error
		total, err = memory(v)
		if err != nil {
			return 0, err
		}
	}
	overhead, err := requested(p.Spec.Overhead)
	if err != nil {
		return 0, err
	}
	return sum(total, overhead)
}

func capacity(n node, pods []pod) (*reconcile.Capacity, error) {
	alloc, err := memory(n.Status.Allocatable["memory"])
	if err != nil || alloc == 0 {
		return nil, errMemory
	}
	var total int64
	for _, p := range pods {
		if p.Spec.NodeName != n.Metadata.Name || p.Status.Phase == "Failed" || p.Status.Phase == "Succeeded" {
			continue
		}
		v, err := effective(p)
		if err != nil {
			return nil, err
		}
		total, err = sum(total, v)
		if err != nil {
			return nil, err
		}
	}
	const mib = 1 << 20
	req := total / mib
	if total%mib != 0 {
		req++
	}
	return &reconcile.Capacity{AllocatableMiB: alloc / mib, RequestedMiB: req}, nil
}

// Use the corroborated Kubernetes hostname to find the static Pods, then
// keep each observation under the corresponding Machine for Talos writes.
func (d *Discovery) controlPlaneRequests(name, host string, pods []pod) {
	requests := map[string]string{}
	for _, p := range pods {
		if p.Spec.NodeName != host || p.Metadata.Namespace != "kube-system" || len(p.Spec.Containers) != 1 {
			continue
		}
		container := p.Spec.Containers[0]
		if p.Metadata.Name != container.Name+"-"+host {
			continue
		}
		if _, exists := requests[container.Name]; exists {
			d.warn(name, "ambiguous control plane memory requests")
			return
		}
		requests[container.Name] = container.Resources.Requests["memory"]
	}
	d.ControlPlaneMemory[name] = requests
}
