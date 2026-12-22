package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/editor"
	"github.com/theking90000/chomage/configuration/intent"
)

func sameSpec(a, b fields) bool {
	x, e := json.Marshal(a)
	y, f := json.Marshal(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

var oidPattern = regexp.MustCompile("^[0-9a-f]{40}$")

var (
	errDocument = errors.New("Invalid or non-public dashboard document.")
	errLocked   = errors.New("This change affects protected identity, access or repository settings. Review it directly in Git.")
	errNoChange = errors.New("No changes to commit.")
	sensitive   = regexp.MustCompile("(?i)-----BEGIN |age-secret-key-|age-encryption[.]org|ENC\\[AES|github_pat_|gh[pousr]_[a-z0-9]{10,}|glpat-|://[^/\\s]+:[^/\\s]*@|\\bbearer\\s+|\\b([a-z0-9]+[_-])*((api|private|secret[_-]?access)[_-]?key|pass(word|phrase)|token|secret|credentials|authorization|encrypted|client[_-]?secret)\\s*[:=]")
)

func publicText(data []byte) bool {
	return len(data) > 0 && len(data) <= intent.MaxDocument && utf8.Valid(data) && !bytes.ContainsRune(data, '\x00') && !sensitive.Match(data)
}

type editRequest struct{ Revision, Path, Content string }
type fields = map[string]any
type resource = intent.Resource[fields]
type collection struct {
	Revision  string     `json:"revision"`
	Resources []resource `json:"resources"`
}

type transaction struct {
	Base       string             `json:"baseRevision"`
	Operations []editor.Operation `json:"operations"`
	Approval   string             `json:"approval,omitempty"`
}

type preview struct {
	Base     string `json:"baseRevision"`
	Approval string `json:"approval"`
	Changes  []struct {
		editor.Identity
		Before fields `json:"before"`
		After  fields `json:"after"`
	} `json:"changes"`
}

type snapshot struct {
	config    intent.Config
	files     intent.Files
	specs     map[string]fields
	docs      map[string][]document
	sources   map[editor.Identity]string
	templates map[string]document
}

// Paths are only display keys for the YAML editor. Git layout, comments and
// adjacent documents never travel over this API. A partial authorized view
// cannot validate the instance, so the editor checks the whole collection.
func readSnapshot(resources []resource) snapshot {
	s := snapshot{config: intent.Config{Applications: map[string]coreapi.Application{}, Machines: map[string]coreapi.Machine{}},
		files: intent.Files{}, specs: map[string]fields{}, docs: map[string][]document{}, sources: map[editor.Identity]string{}, templates: map[string]document{}}
	for _, r := range resources {
		name := r.Metadata.Name
		if !coreapi.Name(name) || r.APIVersion != (intent.GroupKind{Group: intent.CoreGroup, Kind: r.Kind}).APIVersion() {
			continue
		}
		var node yaml.Node
		if node.Encode(r.Spec) != nil {
			continue
		}
		switch r.Kind {
		case "Cluster":
			var cl coreapi.ClusterSpec
			if node.Decode(&cl) != nil {
				continue
			}
			s.config.Cluster = intent.Cluster{Name: name, Talos: cl.Talos, Kubernetes: cl.Kubernetes, Flux: cl.Flux}
			if repo, err := coreapi.SSHRepository(cl.Repository); err == nil {
				s.config.GitOps = &coreapi.GitOps{Repository: repo, Branch: "main"}
			}
		case "Machine":
			var m coreapi.Machine
			if node.Decode(&m) != nil {
				continue
			}
			if m.Provisioning != nil {
				m.Address = m.Provisioning.Address
			}
			s.config.Machines[name] = m
		case "Registry", "RetiredMachine":
		case "Application":
			var a coreapi.Application
			if node.Decode(&a) != nil {
				continue
			}
			s.config.Applications[name] = a
			if a.Namespace == coreapi.IsolatedNamespace || name == coreapi.PlatformName {
				continue
			}
		default:
			continue
		}
		data, err := intent.Encode(r)
		if err != nil {
			continue
		}
		docs, ok := publicDocuments(data)
		if !ok || len(docs) != 1 {
			continue
		}
		path := r.Kind + "/" + name + ".yaml"
		s.files[path], s.docs[path], s.specs[path] = data, docs, r.Spec
		s.sources[r.ID()] = path
		if docs[0].copyable {
			s.templates[name] = docs[0]
		}
	}
	return s
}

// Only approved Application values may change. The editor additionally
// enforces namespace access and validates all references against current Git.
func (s snapshot) prepare(edit editRequest) (editor.Operation, fields, error) {
	var op editor.Operation
	data := []byte(edit.Content)
	docs, ok := publicDocuments(data)
	var r resource
	if !ok || len(docs) != 1 || docs[0].Kind != "Application" || docs[0].Name == coreapi.PlatformName ||
		edit.Path != "Application/"+docs[0].Name+".yaml" || yaml.Unmarshal(data, &r) != nil {
		return op, nil, errDocument
	}
	doc := docs[0]
	op.Group, op.Kind, op.Name = intent.CoreGroup, doc.Kind, doc.Name
	before := s.specs[edit.Path]
	if before != nil {
		if !maps.Equal(doc.fixed, s.docs[edit.Path][0].fixed) {
			return op, nil, errLocked
		}
		if sameSpec(before, r.Spec) {
			return op, nil, errNoChange
		}
		op.Op = "patch"
		op.Patch = fields{"values": r.Spec["values"]}
		if op.Patch["values"] == nil {
			return op, nil, errLocked
		}
		return op, r.Spec, nil
	}
	if _, taken := s.config.Applications[op.Name]; taken || !doc.copyable {
		return op, nil, errLocked
	}
	// A named group requires the editor's additional namespace check.
	delete(doc.fixed, "spec.namespace")
	for _, t := range s.templates {
		fixed := maps.Clone(t.fixed)
		delete(fixed, "spec.namespace")
		if maps.Equal(fixed, doc.fixed) {
			op.Op, op.Spec = "create", r.Spec
			return op, r.Spec, nil
		}
	}
	return op, nil, errLocked
}
