package talosenrollment

import "testing"

func TestKubeletGrant(t *testing.T) {
	const managed = "chomage-firewall-12345678-1234-4234-8234-123456789abc"
	host := []any{object{"subnet": "10.0.0.1/32"}, object{"subnet": "fd00::1/128"}}
	if overlapsClusterPorts(rule(managed, "tcp", host, 10250), true) {
		t.Fatal("managed host grant blocked")
	}
	for _, d := range []object{
		rule(managed, "tcp", host, 10250, 6443),
		rule(managed, "tcp", []any{object{"subnet": "0.0.0.0/0"}}, 10250),
		rule("external", "tcp", host, 10250),
		rule(managed, "udp", host, 4789),
	} {
		if !overlapsClusterPorts(d, true) {
			t.Fatalf("allowed overlapping rule %v", d)
		}
	}
}
