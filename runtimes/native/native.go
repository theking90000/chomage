// Package native runs trusted Base reconcilers as ordinary executables.
package native

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/theking90000/chomage/base"
)

const maxMessage = 1 << 20 // 1 MiB per JSON line, including the newline.

type reply struct {
	Result *base.Result `json:",omitempty"`
	Error  *string      `json:",omitempty"`
}

type requestKey struct{}

// WithRequest selects the JSON sent to a native child. A nil request sends null.
func WithRequest(ctx context.Context, data json.RawMessage) context.Context {
	return context.WithValue(ctx, requestKey{}, json.RawMessage(bytes.Clone(data)))
}

// Serve forwards the incoming JSON to native children without interpreting it.
func Serve(r base.Reconciler) {
	ServeFunc(func(ctx context.Context, data json.RawMessage) (base.Result, error) {
		return r.Reconcile(WithRequest(ctx, data))
	})
}

// ServeFunc passes each valid JSON request, including null, to reconcile.
// Reserve stdin and stdout for requests and replies of at most 1 MiB each.
func ServeFunc(reconcile func(context.Context, json.RawMessage) (base.Result, error)) {
	in, out := bufio.NewScanner(os.Stdin), json.NewEncoder(os.Stdout)
	in.Buffer(nil, maxMessage)
	for in.Scan() {
		if !json.Valid(in.Bytes()) {
			message := "invalid reconciliation request"
			out.Encode(reply{Error: &message})
			return
		}
		data := bytes.Clone(bytes.TrimSpace(in.Bytes()))
		result, err := reconcile(context.Background(), data)
		response := reply{Result: &result}
		if err != nil {
			message := err.Error()
			response = reply{Error: &message}
		}
		if out.Encode(response) != nil {
			return
		}
	}
}

// Reconciler reuses one child process. Only the trusted command is
// serialized. Keep it fixed while running and call methods serially.
type Reconciler struct {
	Path string   `json:"path"`
	Args []string `json:"args,omitempty"`

	cmd     *exec.Cmd
	in      io.Writer
	out     io.ReadCloser
	replies *bufio.Scanner
}

// New selects a trusted executable running as the current user. The host
// supplies an empty OS environment. Call Destroy when finished.
func New(path string, args ...string) *Reconciler {
	return &Reconciler{Path: path, Args: args}
}

func (r *Reconciler) start() error {
	cmd := exec.Command(r.Path, r.Args...)
	cmd.Env = []string{}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r.cmd, r.in, r.out = cmd, in, out
	r.replies = bufio.NewScanner(out)
	r.replies.Buffer(nil, maxMessage)
	return nil
}

// Destroy stops the child. The next pass starts a fresh process.
func (r *Reconciler) Destroy() {
	if r.cmd != nil {
		r.cmd.Process.Kill()
		r.cmd.Wait()
		r.cmd, r.in, r.out, r.replies = nil, nil, nil, nil
	}
}

// Reconcile sends only the explicit native request as JSON over stdin.
// Cancellation stops the process. A failed pass is never replayed
// automatically because a write may have succeeded.
func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if r.cmd == nil {
		if err := r.start(); err != nil {
			return base.Result{}, err
		}
	}
	process, out := r.cmd.Process, r.out
	stop := context.AfterFunc(ctx, func() {
		process.Kill()
		out.Close()
	})
	result, err := r.call(ctx)
	stop()
	err = cmp.Or(ctx.Err(), err)
	if err != nil {
		r.Destroy()
		return base.Result{}, err
	}
	return result, nil
}

func (r *Reconciler) call(ctx context.Context) (base.Result, error) {
	request, _ := ctx.Value(requestKey{}).(json.RawMessage)
	data, err := json.Marshal(request)
	if err != nil {
		return base.Result{}, errors.New("cannot encode reconciliation request")
	}
	if len(data) >= maxMessage {
		return base.Result{}, errors.New("reconciliation request exceeds 1 MiB")
	}
	if _, err := r.in.Write(append(data, '\n')); err != nil {
		return base.Result{}, err
	}
	if !r.replies.Scan() {
		return base.Result{}, cmp.Or(r.replies.Err(), io.ErrUnexpectedEOF)
	}
	var response reply
	if err := json.Unmarshal(r.replies.Bytes(), &response); err != nil {
		return base.Result{}, err
	}
	if response.Error != nil {
		return base.Result{}, errors.New(*response.Error)
	}
	if response.Result == nil || response.Result.State > base.Converged {
		return base.Result{}, errors.New("invalid reconciliation result")
	}
	return *response.Result, nil
}
