package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Refuse recognizable private credential material even in comments or a
// previously committed change. Encrypted age armor and public keys are safe.
func ContainsPrivateKey(b []byte) bool {
	return bytes.Contains(b, []byte("AGE-SECRET-KEY-")) || bytes.Contains(b, []byte("PRIVATE KEY-----")) ||
		bytes.Contains(b, []byte("client-key-data:"))
}

// Diff renders the complete patch between immutable Git trees or commits.
// An empty base means the initial tree. Never invoke a configured diff driver,
// text conversion or pager and never read patch contents from the worktree.
func Diff(ctx context.Context, dir, from, to string) ([]byte, error) {
	return (Checkout{dir: dir}).diff(ctx, from, to)
}

func (r Checkout) diff(ctx context.Context, from, to string) ([]byte, error) {
	if r.dir == "" || !gitOID.MatchString(to) || from != "" && (!gitOID.MatchString(from) || len(from) != len(to)) {
		return nil, errors.New("expected exact Git revisions for review")
	}
	if from == "" {
		var err error
		from, err = r.text(ctx, "hash-object", "-t", "tree", "--stdin")
		if err != nil || !gitOID.MatchString(from) {
			return nil, errors.New("cannot establish the empty Git tree")
		}
	}
	patch, err := r.git(ctx, nil, "diff", "--no-color", "--no-ext-diff", "--no-textconv",
		"--no-relative", "--src-prefix=a/", "--dst-prefix=b/", "--text", "--unified=3", from, to, "--")
	if err != nil {
		return nil, err
	}
	if ContainsPrivateKey(patch) {
		return nil, errors.New("private credential in Git changes, remove it before review")
	}
	// A patch is displayed verbatim. Reject control sequences, including
	// carriage returns outside CRLF, instead of hiding or rewriting bytes.
	if !utf8.Valid(patch) || len(patch) > 0 && patch[len(patch)-1] != '\n' {
		return nil, errors.New("cannot display the complete Git diff as text")
	}
	for i, b := range patch {
		if b == '\r' && (i+1 == len(patch) || patch[i+1] != '\n') {
			return nil, errors.New("unsafe carriage return in Git diff")
		}
	}
	if bytes.IndexFunc(patch, func(r rune) bool {
		return !strings.ContainsRune("\n\r\t", r) && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r))
	}) >= 0 {
		return nil, errors.New("unsafe control character in Git diff")
	}
	return patch, nil
}
