package editor

import (
	"context"
	"errors"

	"github.com/go-git/go-billy/v6/memfs"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/client"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/storage/memory"
)

// Review identifies the destination and exact patch shown to the caller.
// The diff may contain sensitive values.
type Review struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Diff   string `json:"diff"`
}

// Branch is a private in-memory checkout for one publication attempt.
type Branch struct {
	*Session
	url, name string
	options   []client.Option
	repo      *git.Repository
	store     *memory.Storage
}

// OpenBranch reads a single remote branch using the supplied transport options.
func OpenBranch(ctx context.Context, url, name string, options ...client.Option) (*Branch, error) {
	if err := plumbing.ValidateBranchName(name); err != nil {
		return nil, err
	}
	store := memory.NewStorage()
	repo, err := git.CloneContext(ctx, store, memfs.New(), &git.CloneOptions{
		URL: url, ReferenceName: plumbing.NewBranchReferenceName(name),
		ClientOptions: options, SingleBranch: true, Depth: 1, Tags: plumbing.NoTags,
	})
	if err != nil {
		return nil, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, err
	}
	s, err := openCommit(repo, head.Hash())
	if err != nil {
		return nil, err
	}
	return &Branch{Session: s, url: url, name: name, options: options, repo: repo, store: store}, nil
}

// Preview captures the current destination, base commit and pending changes.
func (b *Branch) Preview() (Review, error) {
	review, _, err := b.preview()
	return review, err
}

func (b *Branch) preview() (Review, object.Changes, error) {
	changes, err := b.changes(b.store)
	if err != nil {
		return Review{}, nil, err
	}
	diff, err := encodeDiff(changes)
	if err != nil {
		return Review{}, nil, err
	}
	return Review{b.url, b.name, b.commit.String(), string(diff)}, changes, nil
}

// ErrReview indicates that the caller must review the changes again.
var ErrReview = errors.New("expected a matching nonempty review")

// Publish commits only the reviewed blobs. A push error returns the candidate
// hash so the caller can check the remote before deciding what to do next.
func (b *Branch) Publish(ctx context.Context, reviewed Review, message string, author object.Signature) (string, error) {
	if b.repo == nil {
		return "", errors.New("publication already attempted")
	}
	current, changes, err := b.preview()
	if err != nil {
		return "", err
	}
	if current.Diff == "" || reviewed != current {
		return "", ErrReview
	}

	repo := b.repo
	b.repo = nil
	idx, err := b.store.Index()
	if err != nil {
		return "", err
	}
	for _, change := range changes {
		if change.From.Name != "" {
			if _, err := idx.Remove(change.From.Name); err != nil {
				return "", err
			}
		}
		if change.To.Name != "" {
			entry, err := idx.Add(change.To.Name)
			if err != nil {
				return "", err
			}
			entry.Mode, entry.Hash = change.To.TreeEntry.Mode, change.To.TreeEntry.Hash
		}
	}
	if err := b.store.SetIndex(idx); err != nil {
		return "", err
	}
	work, err := repo.Worktree()
	if err != nil {
		return "", err
	}
	hash, err := work.Commit(message, &git.CommitOptions{Author: &author})
	if err != nil {
		return "", err
	}

	ref := plumbing.NewBranchReferenceName(b.name).String()
	err = repo.PushContext(ctx, &git.PushOptions{
		ClientOptions:     b.options,
		RefSpecs:          []config.RefSpec{config.RefSpec(ref + ":" + ref)},
		RequireRemoteRefs: []config.RefSpec{config.RefSpec(reviewed.Base + ":" + ref)},
	})
	return hash.String(), err
}
