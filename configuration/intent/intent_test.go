package intent

import (
	"strings"
	"testing"
)

// Synthetic inline input exercises Decode independently of repository discovery.
const inlineFixture = `schema: chomage/v1
cluster:
  name: workshop
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
  trust:
    talosCA: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
    kubernetesCA: sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
    systemUID: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f
machines:
  beacon:
    role: controlplane
    address: 192.0.2.10
    arch: amd64
    firmware: bios
    identity:
      uuid: 59e927e5-2450-46c9-8682-07af5d6e0fd8
      mac: "02:00:00:00:00:10"
      disk: /dev/vda
      bytes: 42949672960
`

func TestStrictConfig(t *testing.T) {
	good := inlineFixture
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
		"boolean-name":  strings.Replace(good, "name: workshop", "name: true", 1),
		"legacy-key":    strings.Replace(good, "beacon:", "on:", 1),
		"boolean-host":  strings.Replace(good, "role:", "hostname: false\n    role:", 1),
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
	f.Add(inlineFixture)
	f.Add("---\n")
	f.Fuzz(func(t *testing.T, s string) {
		c, err := Decode(strings.NewReader(s))
		if err == nil && c.Validate() != nil {
			t.Fatal("broken validation contract")
		}
	})
}

func TestRepositoryAndNamespaces(t *testing.T) {
	for _, source := range []string{"git@git.example.org:group/instance.git", "https://git.example.org/group/instance.git", repository} {
		normalized, err := SSHRepository(source)
		if err != nil || normalized != repository {
			t.Fatal("wrong canonical SSH URL", err)
		}
	}
	for _, source := range []string{"git@host", "ssh://root@git.example.org/repo", "https://git.example.org:443/repo",
		"https://UNPRINTABLE@git.example.org/repo", "ssh://git@git.example.org:99999/repo",
		repository + "?token=UNPRINTABLE", repository + "/../repo"} {
		if got, err := SSHRepository(source); err == nil || got != "" || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("accepted or exposed invalid repository URL")
		}
	}
	c, _ := splitFixture(t)
	if c.GitOps.Host() != "git.example.org" {
		t.Fatal("wrong host")
	}
	c.GitOps.Repository = "ssh://git@git.example.org:2222/group/instance.git"
	c.GitOps.SyncNamespace, c.GitOps.WorkloadNamespace = "git-reader", "apps"
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Compile()
	if err != nil || got.GitOps == nil || *got.GitOps != *c.GitOps || got.GitOps.Host() != "[git.example.org]:2222" {
		t.Fatal("custom namespace or SSH port changed", err)
	}
	for _, ns := range []string{"default", "flux-system", "kube-system", "git-reader", "INVALID"} {
		c.GitOps.WorkloadNamespace = ns
		if c.Validate() == nil {
			t.Fatal("accepted unsafe namespace")
		}
	}
	c.GitOps = nil
	if c.Validate() == nil {
		t.Fatal("accepted applications without a source repository")
	}
}
