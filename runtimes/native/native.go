// Package native runs trusted Base reconcilers as ordinary executables.
package native

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/theking90000/chomage/base"
)

type reply struct {
	Result *base.Result `json:",omitempty"`
	Error  *string      `json:",omitempty"`
}

// Serve runs r once per request until EOF. Call it from main. Reserve stdin
// and stdout for reconciliation and log to stderr. Replies must fit in 1 MiB.
func Serve(r base.Reconciler) {
	in, out := bufio.NewScanner(os.Stdin), json.NewEncoder(os.Stdout)
	for in.Scan() && in.Text() == "reconcile" {
		result, err := r.Reconcile(context.Background())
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

// Reconciler reuses one child process. Call its methods serially.
type Reconciler struct {
	path    string
	args    []string
	cmd     *exec.Cmd
	in      io.Writer
	out     io.ReadCloser
	replies *bufio.Scanner
}

// New selects a trusted executable running as the current user. The host
// supplies an empty environment. Call Destroy when finished.
func New(path string, args ...string) *Reconciler {
	return &Reconciler{path: path, args: args}
}

func (r *Reconciler) start() error {
	cmd := exec.Command(r.path, r.args...)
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
	r.replies.Buffer(nil, 1<<20) // Bound each JSON reply to 1 MiB.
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

// Reconcile requests one pass. Cancellation stops the process. A failed
// pass is never replayed automatically because a write may have succeeded.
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
	result, err := r.call()
	stop()
	err = cmp.Or(ctx.Err(), err)
	if err != nil {
		r.Destroy()
		return base.Result{}, err
	}
	return result, nil
}

func (r *Reconciler) call() (base.Result, error) {
	if _, err := io.WriteString(r.in, "reconcile\n"); err != nil {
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
