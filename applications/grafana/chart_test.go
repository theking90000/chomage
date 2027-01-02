package grafana

import (
	"os/exec"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func renderChart(t *testing.T, values, failure string, extra ...string) string {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}

	args := []string{"template", "grafana", "chart", "--set", values}
	out, err := exec.Command(helm, append(args, extra...)...).CombinedOutput()
	if (err != nil) != (failure != "") || !strings.Contains(string(out), failure) {
		t.Fatalf("unexpected result for %q: %v\n%s", values, err, out)
	}
	return string(out)
}

func TestGrafana(t *testing.T) {
	render := func(values, failure string) string {
		t.Helper()
		return renderChart(t, values, failure)
	}
	const refs = "credentialsRef.name=key,adminPasswordRef.name=initial"
	const values = "storageClassName=local," + refs
	render(refs, "set storageClassName")
	render("storageClassName=local", "set credentialsRef.name")
	const requiredSSO = "storageClassName=local,credentialsRef.name=key"
	render(requiredSSO, "set ingress.domain")
	render(requiredSSO+",ingress.domain=g.example.org,adminPasswordRef.name=", "adminPasswordRef")
	render(values+",adminPasswordRef.name=key", "different Credentials")
	render(values+",ingress.enabled=false", "enabled")
	for _, domain := range []string{"*.example.org", "https://g.example.org", "invalid..com", "g.example.org/path", strings.Repeat("a", 64) + ".org"} {
		render(values+",ingress.domain="+domain, "domain")
	}
	local := render(values, "")
	if strings.Contains(local, "HTTPRoute") || strings.Contains(local, "grafana-oidc") || strings.Contains(local, "sso.chomage.dev/client") {
		t.Fatal("local install depends on ingress or SSO")
	}
	public := render(values+",ingress.domain=g.example.org,ingress.edge=home", "")
	for _, want := range []string{
		`storageClassName: "local"`, "claimName: grafana-data", "mountPath: /var/lib/grafana",
		`credentials.chomage.dev/secret-key: "key"`, `credentials.chomage.dev/admin-password: "initial"`,
		"type: Recreate", "GF_SECURITY_ADMIN_PASSWORD", "GF_SECURITY_SECRET_KEY", "automountServiceAccountToken: false",
	} {
		if !strings.Contains(local, want) || !strings.Contains(public, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, want := range []string{
		"kind: HTTPRoute", `name: "home"`, `hostnames: ["g.example.org"]`, `sso.chomage.dev/client: "true"`, "identifier: grafana",
		"https://g.example.org/login/generic_oauth", "secretName: grafana-oidc", "name: grafana-oidc, optional: true",
		`GF_AUTH_GENERIC_OAUTH_ROLE_ATTRIBUTE_STRICT, value: "true"`, `GF_AUTH_GENERIC_OAUTH_VALIDATE_ID_TOKEN, value: "true"`,
	} {
		if !strings.Contains(public, want) {
			t.Errorf("missing %s", want)
		}
	}

	sso := render(requiredSSO+",ingress.domain=g.example.org", "")
	for _, want := range []string{
		"name: grafana-oidc, optional: false", `GF_SECURITY_DISABLE_INITIAL_ADMIN_CREATION, value: "true"`,
		`GF_AUTH_DISABLE_LOGIN_FORM, value: "true"`, `GF_AUTH_BASIC_ENABLED, value: "false"`,
	} {
		if !strings.Contains(sso, want) || strings.Contains(public, want) {
			t.Errorf("SSO only: %s", want)
		}
	}
	if strings.Contains(sso, "admin-password") || strings.Contains(sso, "GF_SECURITY_ADMIN_PASSWORD") {
		t.Fatal("SSO only requested a local password")
	}
	for _, want := range []string{"{name: server_admin}", `GF_AUTH_GENERIC_OAUTH_ALLOW_ASSIGN_GRAFANA_ADMIN, value: "true"`, "contains(permissions, 'server_admin') && 'GrafanaAdmin'", "contains(permissions, 'admin') && 'Admin'"} {
		if !strings.Contains(sso, want) || !strings.Contains(public, want) {
			t.Errorf("missing grant mapping: %s", want)
		}
	}
	testStartup(t, public, false)
	testStartup(t, sso, true)
}

func testStartup(t *testing.T, manifest string, required bool) {
	t.Helper()
	var deployment string
	for _, doc := range strings.Split(manifest, "\n---\n") {
		if strings.Contains(doc, "kind: Secret") && (strings.Contains(doc, "\ndata:") || strings.Contains(doc, "\nstringData:")) {
			t.Fatal("chart rendered Secret data")
		}
		if strings.Contains(doc, "kind: Deployment") {
			deployment = doc
		}
	}
	var d appsv1.Deployment
	if err := yaml.Unmarshal([]byte(deployment), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Spec.Template.Spec.Containers) != 1 || len(d.Spec.Template.Spec.Containers[0].Args) != 1 {
		t.Fatal("expected a single Grafana container and startup script")
	}
	script := strings.Replace(d.Spec.Template.Spec.Containers[0].Args[0], "exec /run.sh", `echo "SSO=$GF_AUTH_GENERIC_OAUTH_ENABLED"`, 1)
	full := []string{"OIDC_client_id=id", "OIDC_client_secret=private", "OIDC_authorization_url=auth", "OIDC_token_url=token", "OIDC_userinfo_url=api", "OIDC_jwks_url=keys"}
	for _, tc := range []struct {
		env  []string
		want string
	}{
		{[]string{}, "SSO="}, {full[:2], "SSO="}, {full, "SSO=true"},
	} {
		cmd := exec.Command("sh", "-ec", script)
		cmd.Env = tc.env
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "private") {
			t.Fatal("logged an OIDC credential")
		}
		if required && tc.want == "SSO=" {
			if err == nil || strings.Contains(string(out), "SSO=") {
				t.Fatal("started without required SSO credentials")
			}
			continue
		}
		if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), tc.want) {
			t.Fatalf("unexpected startup: %v %s", err, out)
		}
	}
}
