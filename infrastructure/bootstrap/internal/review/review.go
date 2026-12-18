// Package review renders interactive decisions for the bootstrap CLI.
package review

import (
	"context"
	"errors"
	"io"
	"strings"
)

var ErrDeclined = errors.New("cancelled")

// Git requires a complete, unmodified patch before accepting input. Empty
// reviews cannot authorize a commit or publication, including empty commits.
func Git(ctx context.Context, out io.Writer, read func(context.Context) (string, error), patch []byte, question string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(patch) == 0 {
		return errors.New("there is no Git diff to approve")
	}
	if err := write(out, patch); err != nil {
		return err
	}
	return Ask(ctx, out, read, question)
}

// Ask defaults to no. Callers must never treat EOF or a partial line as yes.
func Ask(ctx context.Context, out io.Writer, read func(context.Context) (string, error), question string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := write(out, []byte(question+" [y/N] ")); err != nil {
		return err
	}
	answer, err := read(ctx)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	default:
		return ErrDeclined
	}
}

func write(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
