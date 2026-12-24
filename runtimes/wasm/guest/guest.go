//go:build wasip1 && wasm

// Package guest exports a Go reconciler as a WASI preview 1 reactor.
// Put the entry point in main_wasip1.go to exclude it from native builds.
// Build the main package with
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o reactor.wasm .
package guest

import (
	"context"
	"unsafe"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runtimes/wasm/internal/abi"
)

var (
	reconciler base.Reconciler
	record     [abi.MaxSize]byte
)

// Register binds the reactor's single reconciler. Call it once from init
// and leave main empty. Reconcile receives a background context. The host
// enforces cancellation by stopping the instance.
func Register(r base.Reconciler) {
	if r == nil || reconciler != nil {
		panic("guest requires exactly one reconciler")
	}
	reconciler = r
}

//go:wasmexport reconcile
func reconcile() uint64 {
	result, err := reconciler.Reconcile(context.Background())
	length := abi.Encode(&record, result, err)
	// The global record remains live until the host copies it.
	return uint64(uintptr(unsafe.Pointer(&record[0])))<<32 | uint64(length)
}
