package grafana

import (
	"os/exec"
	"strings"
	"testing"
)

func TestGrafana(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}
	render := func(values string, failure string) string {
		t.Helper()
		out, err := exec.Command(helm, "template", "grafana", "chart", "--set", values).CombinedOutput()
		if (err != nil) != (failure != "") || !strings.Contains(string(out), failure) {
			t.Fatalf("unexpected result for %q: %v\n%s", values, err, out)
		}
		return string(out)
	}
	render("storageClassName=", "set storageClassName")
	render("storageClassName=local,ingress.enabled=true", "set ingress.domain")
	local := render("storageClassName=local", "")
	if strings.Contains(local, "HTTPRoute") || strings.Contains(local, "grafana-oidc") || strings.Contains(local, "ConfigMap") {
		t.Fatal("local install depends on ingress or SSO")
	}
	public := render("storageClassName=local,ingress.enabled=true,ingress.domain=g.example.org,ingress.edge=home", "")
	for _, want := range []string{
		`storageClassName: "local"`, "claimName: grafana-data", "mountPath: /var/lib/grafana",
		"type: Recreate", "GF_SECURITY_ADMIN_PASSWORD", "GF_SECURITY_SECRET_KEY", "automountServiceAccountToken: false",
	} {
		if !strings.Contains(local, want) || !strings.Contains(public, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, want := range []string{
		"kind: HTTPRoute", `name: "home"`, `hostnames: ["g.example.org"]`, `sso.chomage.dev/client: "true"`,
		"https://g.example.org/login/generic_oauth", "secretName: grafana-oidc", "name: grafana-oidc, optional: true",
		`GF_AUTH_GENERIC_OAUTH_ROLE_ATTRIBUTE_STRICT, value: "true"`, `GF_AUTH_GENERIC_OAUTH_VALIDATE_ID_TOKEN, value: "true"`,
	} {
		if !strings.Contains(public, want) {
			t.Errorf("missing %s", want)
		}
	}
}
