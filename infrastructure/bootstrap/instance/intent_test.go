package instance

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
)

func TestCollisions(t *testing.T) {
	c, err := Load(example)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Machines["beacon"]
	m.Role = "worker"
	c.Machines["second"] = m
	if c.Validate() == nil {
		t.Fatal("accepted duplicate identity")
	}
	m.Provisioning = nil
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

func TestRepository(t *testing.T) {
	for _, source := range []string{"git@git.example.org:group/instance.git", "https://git.example.org/group/instance.git", repository} {
		normalized, err := coreapi.SSHRepository(source)
		if err != nil || normalized != repository {
			t.Fatal("wrong canonical SSH URL", err)
		}
	}
	for _, source := range []string{"git@host", "ssh://root@git.example.org/repo", "https://git.example.org:443/repo",
		"https://UNPRINTABLE@git.example.org/repo", "ssh://git@git.example.org:99999/repo",
		repository + "?token=UNPRINTABLE", repository + "/../repo"} {
		if got, err := coreapi.SSHRepository(source); err == nil || got != "" || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("accepted or exposed invalid repository URL")
		}
	}
	c, _ := splitFixture(t)
	if c.GitOps.Host() != "git.example.org" {
		t.Fatal("wrong host")
	}
	c.GitOps.Repository = "ssh://git@git.example.org:2222/group/instance.git"
	f, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Compile(f)
	if err != nil || got.GitOps == nil || *got.GitOps != *c.GitOps || got.GitOps.Host() != "[git.example.org]:2222" {
		t.Fatal("SSH port changed", err)
	}
	c.GitOps = nil
	if c.Validate() == nil {
		t.Fatal("accepted applications without a source repository")
	}
}
