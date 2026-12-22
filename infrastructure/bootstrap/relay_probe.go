package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/infrastructure/networking/management"
	"github.com/theking90000/chomage/integrations/host"
)

const probeName = "chomage-relay-probe"
const probeImage = "docker.io/library/busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"

var errProbe = errors.New("cannot verify forwarding, check the relay probe DaemonSet and kubectl-1.37 access")

// Probe Pods are installed separately by the administrator. The watcher
// cannot create a Pod or grant ingress. Select one controller-owned Pod on
// each source machine, using the same authenticated API as membership.
func probePods(ctx context.Context, a observe.Access, ns string) (map[string]string, error) {
	var ds appsv1.DaemonSet
	raw, err := a.Kubernetes(ctx, "GET", "/apis/apps/v1/namespaces/"+ns+"/daemonsets/"+probeName, nil, 1<<20)
	if err != nil || !clients.UniqueStream(raw) || json.Unmarshal(raw, &ds) != nil ||
		ds.APIVersion != "apps/v1" || ds.Kind != "DaemonSet" || ds.Name != probeName || ds.Namespace != ns ||
		!coreapi.UUID(string(ds.UID)) || ds.DeletionTimestamp != nil {
		return nil, errProbe
	}
	var list corev1.PodList
	raw, err = a.Kubernetes(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods?labelSelector=app%3D"+probeName, nil, 8<<20)
	if err != nil || !clients.UniqueStream(raw) || json.Unmarshal(raw, &list) != nil || list.APIVersion != "v1" ||
		list.Kind != "PodList" || list.Continue != "" || list.RemainingItemCount != nil && *list.RemainingItemCount != 0 {
		return nil, errProbe
	}
	pods := map[string]string{}
	for _, p := range list.Items {
		if p.DeletionTimestamp != nil || p.Status.Phase != corev1.PodRunning {
			continue
		}
		owner := metav1.GetControllerOf(&p)
		s := p.Spec
		if owner == nil || owner.UID != ds.UID || owner.Name != ds.Name || owner.Kind != ds.Kind || owner.APIVersion != ds.APIVersion ||
			p.Namespace != ns || !coreapi.Name(p.Name) || p.Labels["app"] != probeName || !s.HostNetwork ||
			s.NodeName == "" || pods[s.NodeName] != "" || len(s.Containers) != 1 || s.Containers[0].Name != "probe" ||
			s.Containers[0].Image != probeImage || s.AutomountServiceAccountToken == nil || *s.AutomountServiceAccountToken {
			return nil, errProbe
		}
		pods[s.NodeName] = p.Name
	}
	return pods, nil
}

// An API/exec error, missing permission or missing ping output is unknown.
// Only a completed ping with explicit packet loss can trigger a trial.
func probeForwarding(ctx context.Context, a observe.Access, ns, pod, link, dst string) (bool, error) {
	rawConfig, err := a.KubernetesConfig()
	defer clear(rawConfig)
	if err != nil || pod == "" {
		return false, errProbe
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "kubectl-1.37", "-n", ns, "exec", pod, "-c", "probe", "--",
		"/bin/busybox", "ping", "-c", "2", "-W", "2", "-I", link, dst)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return false, errProbe
	}
	f, err := host.CredentialPipe(rawConfig)
	if err != nil {
		return false, errProbe
	}
	defer f.Close()
	cmd.ExtraFiles = []*os.File{f}
	home, err := os.MkdirTemp("", "chomage-probe-")
	if err != nil {
		return false, errProbe
	}
	defer os.RemoveAll(home)
	cmd.Env = management.Environment(ctx, []string{"KUBECONFIG=" + host.ChildFile, "HOME=" + home, "PATH=/usr/bin:/bin", "LC_ALL=C"})
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false, errProbe
	}
	raw, readErr := io.ReadAll(io.LimitReader(out, 4096))
	err = cmd.Wait()
	if readErr != nil || len(raw) == 4096 || ctx.Err() != nil {
		return false, errProbe
	}
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return false, errProbe
		}
		code = exit.ExitCode()
	}
	return pingResult(string(raw), code)
}

func pingResult(report string, code int) (bool, error) {
	for line := range strings.SplitSeq(report, "\n") {
		switch strings.Replace(line, " packets received,", " received,", 1) {
		case "2 packets transmitted, 2 received, 0% packet loss", "2 packets transmitted, 1 received, 50% packet loss":
			if code == 0 {
				return true, nil
			}
		case "2 packets transmitted, 0 received, 100% packet loss":
			if code == 1 {
				return false, nil
			}
		}
	}
	return false, errProbe
}
