package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
)

// Outgoing covers the history a push will transfer. A net diff would hide
// edits reverted by later commits. For merges, review each new commit and
// the merge result relative to its first parent.
func (r Checkout) Outgoing(ctx context.Context, remote string) ([]byte, error) {
	ahead, err := r.Ahead(ctx, remote)
	if !ahead || err != nil {
		return nil, err
	}
	log, err := r.text(ctx, "rev-list", "--reverse", "--topo-order", "--parents", remote+".."+r.commit, "--")
	if err != nil {
		return nil, err
	}
	var diff bytes.Buffer
	for line := range strings.SplitSeq(log, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !gitOID.MatchString(fields[0]) {
			return nil, errors.New("invalid outgoing Git history")
		}
		if _, err := r.tree(ctx, fields[0]); err != nil {
			return nil, err
		}
		base := ""
		if len(fields) > 1 {
			base = fields[1]
		}
		patch, err := Diff(ctx, r.dir, base, fields[0])
		if err != nil {
			return nil, err
		}
		if len(patch) == 0 {
			continue
		}
		if diff.Len()+len(patch) > 64<<20 {
			return nil, errors.New("outgoing changes exceed the interactive review limit")
		}
		fmt.Fprintf(&diff, "Local commit %.12s\n", fields[0])
		diff.Write(patch)
	}
	if diff.Len() == 0 {
		return nil, errors.New("local main contains only empty commits, synchronize its history before applying")
	}
	return diff.Bytes(), nil
}
