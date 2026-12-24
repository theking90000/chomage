// Package wasm runs Base reconcilers as WASI preview 1 reactors.
package wasm

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runtimes/wasm/internal/abi"
)

// Reconciler owns one compiled guest. Call its methods serially.
type Reconciler struct {
	runtime wazero.Runtime
	code    wazero.CompiledModule
	guest   api.Module
}

var _ base.Reconciler = (*Reconciler)(nil)

// New compiles a reactor with up to 64 MiB of linear memory. It inherits
// no host arguments, environment, filesystem or standard streams.
//
// Each instance exports memory, _initialize() and reconcile() -> i64.
// After initialization, each reconcile call returns the byte offset in
// the high 32 bits and the byte length in the low 32 bits. The record
// begins with one byte (0 Unknown, 1 Pending, 2 Blocked, 3 Converged,
// 4 execution error), followed by a UTF-8 message, at most 64 KiB in
// total. Keep it valid until the next call. Go reactors can delegate
// this protocol to the guest package.
func New(ctx context.Context, wasm []byte) (*Reconciler, error) {
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, err
	}
	code, err := rt.CompileModule(ctx, wasm)
	if err != nil {
		rt.Close(ctx)
		return nil, err
	}
	exports := code.ExportedFunctions()
	init, pass := exports["_initialize"], exports["reconcile"]
	if code.ExportedMemories()["memory"] == nil ||
		init == nil || len(init.ParamTypes()) != 0 || len(init.ResultTypes()) != 0 ||
		pass == nil || len(pass.ParamTypes()) != 0 || !slices.Equal(pass.ResultTypes(), []api.ValueType{api.ValueTypeI64}) {
		rt.Close(ctx)
		return nil, errors.New("expected WASM exports memory, _initialize() and reconcile() -> i64")
	}
	return &Reconciler{runtime: rt, code: code}, nil
}

// Destroy discards the current instance, if any. The next pass starts
// with fresh memory and globals using the same compiled module.
func (r *Reconciler) Destroy() error {
	guest := r.guest
	r.guest = nil
	if guest == nil {
		return nil
	}
	return guest.Close(context.Background())
}

// Close releases both the instance and its compiled code.
func (r *Reconciler) Close(ctx context.Context) error {
	r.guest = nil
	return r.runtime.Close(ctx)
}

// Reconcile reuses the guest until Destroy or a failed execution.
// Supply a context deadline to bound execution.
func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if r.guest == nil {
		config := wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize")
		guest, err := r.runtime.InstantiateModule(ctx, r.code, config)
		if err != nil {
			if ctx.Err() != nil {
				return base.Result{}, ctx.Err()
			}
			return base.Result{}, fmt.Errorf("initialize reactor: %w", err)
		}
		if guest.IsClosed() {
			return base.Result{}, errors.New("reactor exited during initialization")
		}
		r.guest = guest
	}
	result, err := run(ctx, r.guest)
	if err != nil {
		r.Destroy()
	}
	return result, err
}

func run(ctx context.Context, guest api.Module) (base.Result, error) {
	values, err := guest.ExportedFunction("reconcile").Call(ctx)
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("call reconcile: %w", err)
	}
	offset, length := uint32(values[0]>>32), uint32(values[0])
	if length == 0 || length > abi.MaxSize {
		return base.Result{}, fmt.Errorf("invalid WASM result length %d", length)
	}
	data, ok := guest.ExportedMemory("memory").Read(offset, length)
	if !ok {
		return base.Result{}, errors.New("invalid WASM result")
	}
	return abi.Decode(data)
}
