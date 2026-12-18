package intent

import (
	"os"
	"strings"
	"testing"
)

func TestStrictConfig(t *testing.T) {
	b, err := os.ReadFile("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	good := string(b)
	if _, err := Decode(strings.NewReader(good)); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{
		"empty":         "",
		"extra":         good + "unexpected: UNPRINTABLE\n",
		"multiple":      good + "---\n" + good,
		"bad-trailer":   good + "---\n{",
		"missing":       strings.Split(good, "machines:")[0],
		"typo":          strings.Replace(good, "address:", "adress:", 1),
		"duplicate":     strings.Replace(good, "arch:", "arch: arm64\n    arch:", 1),
		"duplicate-map": good + "machines: {}\n",
		"merge":         strings.Replace(good, "role:", "<<: {arch: amd64}\n    role:", 1),
		"alias":         strings.Replace(good, "cluster:", "cluster: &cluster", 1),
		"tag":           strings.Replace(good, "bios", "!!str bios", 1),
		"null":          strings.Replace(good, "bios", "null", 1),
		"not-address":   strings.Replace(good, "192.0.2.10", "target.example.org", 1),
		"mac":           strings.Replace(good, "02:00:", "ff:00:", 1),
		"arm-bios":      strings.Replace(good, "amd64", "arm64", 1),
		"no-cp":         strings.Replace(good, "controlplane", "worker", 1),
		"zero":          strings.Replace(good, "42949672960", "0", 1),
		"invalid-bytes": strings.Replace(good, "42949672960", "UNPRINTABLE", 1),
		"partition":     strings.Replace(good, "/dev/vda", "/dev/nvme0n1p2", 1),
		"large":         strings.Repeat("x", MaxDocument+1),
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Decode(strings.NewReader(s))
			if err == nil || len(c.Machines) != 0 {
				t.Fatal("accepted invalid configuration")
			}
			if strings.Contains(err.Error(), "UNPRINTABLE") {
				t.Fatal("leaked raw input")
			}
		})
	}
}

func TestCollisions(t *testing.T) {
	c, err := Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := c.Machines["beacon"]
	m.Role = "worker"
	c.Machines["second"] = m
	if c.Validate() == nil {
		t.Fatal("accepted duplicate identity")
	}
	m.Address = "2001:db8::11"
	m.Identity.UUID = "59e927e5-2450-46c9-8682-07af5d6e0fd9"
	m.Identity.MAC = "02:00:00:00:00:11"
	m.Arch = "arm64"
	m.Firmware = "uefi"
	m.Identity.Disk = "/dev/nvme0n1"
	c.Machines["second"] = m
	if err = c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.Retired = map[string]string{"former": m.Identity.UUID}
	if c.Validate() == nil {
		t.Fatal("accepted retirement of an active machine")
	}
}

func FuzzDecode(f *testing.F) {
	b, err := os.ReadFile("../../examples/chomage.yaml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(b))
	f.Add("---\n")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := Decode(strings.NewReader(s))
		if err == nil && c.Validate() != nil {
			t.Fatal("broken validation contract")
		}
	})
}
