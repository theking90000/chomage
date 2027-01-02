package main

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestGitEditorIntegration(t *testing.T) {
	repo(t)
	const pass = "test-password"
	invoke(t, "init", "2", "", "", pass, pass, "", "n", "n", "y")
	s := invoke(t, "add operator", "3", pass, "", testRegistry(t), "main", "n", "y")
	w := wizard{Session: s}
	if err := addGitEditor(&w); err == nil || !strings.Contains(err.Error(), "chomage git sync") {
		t.Fatal(err)
	}
	invoke(t, "git sync", "4", pass, "ssh://git@example.org/team/repo.git", "", "y", "y", hostFile(t, "example.org"), "y")
	invoke(t, "add git-editor", "4", pass, "", "main", "y", "y", "n")
	s = invoke(t, "add git-editor", "5", pass, "", "main", "y", "y", "y")
	pkg, err := s.Get(id("packages", "Package", "git-editor"))
	check(t, err)
	values := pkg.Spec()["values"].(spec)
	if values["gitSync"] != "prod-sync" || values["credential"] != "prod-write" || pkg.Spec()["digest"] != testDigest {
		t.Fatal(pkg.Spec())
	}
	invoke(t, "add git-editor", "5", pass)
	// A second credential name must not hide reuse of the reader key.
	w = wizard{Session: s, in: bufio.NewReader(strings.NewReader(pass + "\n")), out: io.Discard}
	check(t, w.unlock())
	check(t, w.loadOperatorKey("prod"))
	data, err := w.decrypt("prod-deploy", w.op)
	check(t, err)
	defer clear(data)
	check(t, w.credential("copy", data, w.op.Recipient()))
	op, err := s.Get(id("packages", "Package", "chomage-operator"))
	check(t, err)
	check(t, w.loadSync("prod", op.Spec()))
	if err := w.editorWriter("prod", "copy", false); err == nil || !strings.Contains(err.Error(), "cannot reuse") {
		t.Fatal(err)
	}
	var report bytes.Buffer
	check(t, run("doctor", strings.NewReader(""), &report))
	if !strings.Contains(report.String(), "Credential/prod-write") {
		t.Fatal(report.String())
	}
}

func TestUnknownIntegration(t *testing.T) {
	err := run("add missing", strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "git-editor, git-watch, grafana, ingress, kube-state-metrics, metrics, metrics-server, node-exporter, operator") {
		t.Fatal(err)
	}
}
