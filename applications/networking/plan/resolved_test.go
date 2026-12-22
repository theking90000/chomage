package networkplan

import "testing"

func TestOperatorAddress(t *testing.T) {
	for subnet, want := range map[string]string{
		"192.168.10.8/30":  "192.168.10.10",
		"192.168.7.248/29": "192.168.7.254",
		"10.68.0.0/23":     "10.68.1.254",
		"10.0.0.0/10":      "10.63.255.254",
		"172.16.0.0/12":    "172.31.255.254",
	} {
		got, err := (ResolvedNetwork{Subnet: subnet}).OperatorAddress()
		if err != nil || got != want {
			t.Fatal("wrong last host", subnet, got, err)
		}
	}
	for _, invalid := range []string{"", "10.68.0.1/24", "10.68.0.0/31", "10.0.0.0/8", "192.0.2.0/24", "fd00::/64"} {
		if got, err := (ResolvedNetwork{Subnet: invalid}).OperatorAddress(); err == nil || got != "" {
			t.Fatal("operator allocated from invalid subnet", invalid)
		}
	}
}

func TestInvalidSubnet(t *testing.T) {
	for _, s := range []string{"10.68.0.1/24", "172.16.0.0/11", "172.16.0.0/31", "10.68.0.0/32", "0.0.0.0/0", "10.0.0.0/8", "10.244.0.0/16", "10.96.0.0/24", "192.0.2.0/24", "fd12::/64"} {
		t.Run(s, func(t *testing.T) {
			if _, err := parseSubnet(s); err == nil {
				t.Fatal("accepted invalid range")
			}
		})
	}
}
