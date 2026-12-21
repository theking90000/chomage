package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/theking90000/chomage/configuration/intent"
)

const maxPublicBytes = 4 << 20
const maxBundleBytes = 12 << 20

var (
	errDocument = errors.New("Invalid or non-public dashboard document.")
	errLocked   = errors.New("This change affects protected identity, access or repository settings. Review it directly in Git.")
	errNoChange = errors.New("No changes to commit.")
	sensitive   = regexp.MustCompile("(?i)-----BEGIN |age-secret-key-|age-encryption[.]org|ENC\\[AES|github_pat_|gh[pousr]_[a-z0-9]{10,}|glpat-|://[^/\\s]+:[^/\\s]*@|\\bbearer\\s+|\\b([a-z0-9]+[_-])*((api|private|secret[_-]?access)[_-]?key|pass(word|phrase)|token|secret|credentials|authorization|encrypted|client[_-]?secret)\\s*[:=]")
)

func publicText(data []byte) bool {
	return len(data) > 0 && len(data) <= intent.MaxDocument && utf8.Valid(data) && !bytes.ContainsRune(data, '\x00') && !sensitive.Match(data)
}

type editRequest struct{ Revision, Path, Content, Message string }

func (edit editRequest) valid(commit bool) bool {
	return oidPattern.MatchString(edit.Revision) && intent.ResourcePath(edit.Path) &&
		publicText([]byte(edit.Content)) && (!commit || strings.TrimSpace(edit.Message) != "") &&
		utf8.RuneCountInString(edit.Message) <= 120 && strings.IndexFunc(edit.Message, unicode.IsControl) < 0 && !sensitive.MatchString(edit.Message)
}

type blob struct {
	name, id string
	size     int
}

func treeEntries(data []byte) ([]blob, error) {
	var entries []blob
	var size, total int64
	var count int
	for len(data) > 0 {
		raw, rest, ok := bytes.Cut(data, []byte{0})
		data = rest
		head, filename, split := bytes.Cut(raw, []byte{'\t'})
		fields := strings.Fields(string(head))
		count++
		if !ok || !split || len(fields) != 4 || fields[1] != "blob" || !oidPattern.MatchString(fields[2]) {
			return nil, errDocument
		}
		n, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil || n < 0 || n > maxRepoBytes || count > maxEntries {
			return nil, errSize
		}
		size += n
		if size > maxRepoBytes {
			return nil, errSize
		}
		name := string(filename)
		if !intent.ResourcePath(name) {
			continue
		}
		if fields[0] != "100644" {
			return nil, errDocument
		}
		total += n
		if len(entries) >= 512 || n > intent.MaxResourceFile || total > maxBundleBytes {
			return nil, errSize
		}
		entries = append(entries, blob{name, fields[2], int(n)})
	}
	return entries, nil
}

func (s *gitSession) entries(ctx context.Context, id string) ([]blob, error) {
	tree, err := s.command(ctx, 1<<20, nil, "ls-tree", "-r", "-l", "-z", "--full-tree", id)
	if err != nil {
		return nil, errGit
	}
	return treeEntries(tree)
}

// Fetch selected object IDs in one bounded batch. Do not populate a working
// tree, interpret attributes, or send unrelated paths to the browser.
func (s *gitSession) documents(ctx context.Context) (intent.Files, error) {
	entries, err := s.entries(ctx, s.head)
	if err != nil {
		return nil, err
	}
	var input bytes.Buffer
	for _, entry := range entries {
		fmt.Fprintln(&input, entry.id)
	}
	data, err := s.command(ctx, maxBundleBytes+(64<<10), input.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, errGit
	}
	files := intent.Files{}
	for _, entry := range entries {
		header, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok || string(header) != fmt.Sprintf("%s blob %d", entry.id, entry.size) || len(rest) <= entry.size || rest[entry.size] != '\n' {
			return nil, errGit
		}
		files[entry.name] = rest[:entry.size:entry.size]
		data = rest[entry.size+1:]
	}
	if len(data) > 0 || len(files) == 0 {
		return nil, errDocument
	}
	return files, nil
}

type identity struct{ kind, name string }
type snapshot struct {
	config intent.Config
	// The full bundle is for shared validation only. It can contain an encrypted
	// Key. Only the files and documents below can pass the HTTP boundary.
	all       intent.Files
	files     intent.Files
	docs      map[string][]document
	sources   map[identity]string
	templates map[string]document
}

func readSnapshot(data intent.Files) (snapshot, error) {
	config, err := data.Draft()
	if err != nil {
		return snapshot{}, errDocument
	}
	s := snapshot{config: config, all: data, files: intent.Files{}, docs: map[string][]document{}, sources: map[identity]string{}, templates: map[string]document{}}
	// Withhold the whole stream when a declared grant could give code
	// installed by the dashboard access to the editor.
	granted := map[string]bool{}
	for _, permission := range config.Permissions {
		granted[permission.Application] = true
	}
	var publicBytes int
files:
	for path, content := range data {
		docs, ok := publicDocuments(content)
		if !ok {
			continue
		}
		for _, doc := range docs {
			if doc.Kind == "Application" && granted[doc.Name] {
				continue files
			}
		}
		publicBytes += len(content)
		if publicBytes > maxPublicBytes {
			return snapshot{}, errSize
		}
		s.files[path] = content
		s.docs[path] = docs
		for _, doc := range docs {
			s.sources[identity{doc.Kind, doc.Name}] = path
			if doc.Kind == "Application" && doc.copyable {
				s.templates[doc.Name] = doc
			}
		}
	}
	return s, nil
}

func (s snapshot) allowed(path string, docs []document) bool {
	before := s.docs[path]
	if len(before) == 0 {
		// New files may contain one application using an existing approved
		// package, version and protected value set. Never replace a hidden file.
		if _, exists := s.all[path]; exists || len(docs) != 1 || docs[0].Kind != "Application" || !docs[0].copyable {
			return false
		}
		for _, template := range s.templates {
			if maps.Equal(template.fixed, docs[0].fixed) {
				return true
			}
		}
		return false
	}
	if len(before) != len(docs) {
		return false
	}
	for i, doc := range docs {
		old := before[i]
		if old.Kind != doc.Kind || old.Name != doc.Name || !maps.Equal(old.fixed, doc.fixed) {
			return false
		}
	}
	return true
}

func protected(before, after intent.Config) bool {
	if !reflect.DeepEqual(before.Applications[intent.PlatformName], after.Applications[intent.PlatformName]) || !maps.Equal(before.Registries, after.Registries) || !reflect.DeepEqual(before.Tunnel, after.Tunnel) || before.Cluster.Name != after.Cluster.Name || before.ClusterResource() != after.ClusterResource() || !maps.Equal(before.Retired, after.Retired) {
		return true
	}
	// Runtime credentials must never authorize changing the code or
	// permissions of the process that holds them.
	for name, app := range before.Applications {
		if app.Values["git"] == nil && app.Values["binding"] == nil {
			continue
		}
		next := after.Applications[name]
		for _, key := range []string{"image", "git", "binding"} {
			if !reflect.DeepEqual(app.Values[key], next.Values[key]) {
				return true
			}
		}
	}
	for name, m := range before.Machines {
		current, ok := after.Machines[name]
		if !ok || m.Identity != current.Identity || !reflect.DeepEqual(m.Provisioning, current.Provisioning) {
			return true
		}
	}
	return false
}

func (s snapshot) validate(edit editRequest, commit bool) error {
	old := s.files[edit.Path]
	if commit && string(old) == edit.Content {
		return errNoChange
	}
	total := len(edit.Content) - len(old)
	for _, content := range s.all {
		total += len(content)
	}
	if total > maxBundleBytes || old == nil && len(s.all) >= 512 {
		return errSize
	}
	total = len(edit.Content) - len(old)
	for _, content := range s.files {
		total += len(content)
	}
	if total > maxPublicBytes {
		return errSize
	}
	docs, ok := publicDocuments([]byte(edit.Content))
	if !ok {
		return errDocument
	}
	if !s.allowed(edit.Path, docs) {
		return errLocked
	}
	candidate := maps.Clone(s.all)
	candidate[edit.Path] = []byte(edit.Content)
	next, err := candidate.Draft()
	if err != nil {
		return errDocument
	}
	if protected(s.config, next) {
		return errLocked
	}
	return nil
}
