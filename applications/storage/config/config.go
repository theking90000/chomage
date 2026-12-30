// Package config shares LocalStorage defaults and validation with the CLI.
package config

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Allocation struct {
	Pool, Path, Volume, Capacity string
}

func ValidPath(s string) bool {
	if s == "" || len(s) > 1024 || path.IsAbs(s) || path.Clean(s) != s || s == "." || s == ".." || strings.HasPrefix(s, "../") || strings.ContainsRune(s, 0) {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if len(part) > 255 {
			return false
		}
	}
	return true
}

func Parse(name string, s map[string]any) (Allocation, error) {
	a := Allocation{Path: name, Volume: name}
	a.Pool, _ = s["pool"].(string)
	if len(validation.IsDNS1123Label(a.Pool)) != 0 {
		return a, errors.New("invalid pool name")
	}
	if v, ok := s["path"]; ok {
		a.Path, _ = v.(string)
	}
	if !ValidPath(a.Path) {
		return a, errors.New("use a relative directory without empty, dot or parent components")
	}
	if v, ok := s["target"]; ok {
		target, _ := v.(map[string]any)
		a.Volume, _ = target["name"].(string)
	}
	if len(validation.IsDNS1123Subdomain(a.Volume)) != 0 {
		return a, errors.New("invalid PV name")
	}
	if v, ok := s["capacity"]; ok {
		a.Capacity, _ = v.(string)
		q, err := resource.ParseQuantity(a.Capacity)
		if err != nil || q.Sign() <= 0 || len(a.Capacity) > 64 {
			return a, errors.New("capacity must be a positive Kubernetes quantity")
		}
	}
	return a, nil
}

func Overlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func (a Allocation) Conflict(b Allocation) error {
	if a.Volume == b.Volume {
		return fmt.Errorf("duplicate PV name %s", a.Volume)
	}
	if a.Pool == b.Pool && Overlap(a.Path, b.Path) {
		return fmt.Errorf("overlapping paths in pool %s", a.Pool)
	}
	return nil
}
