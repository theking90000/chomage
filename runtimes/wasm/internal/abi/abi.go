// Package abi defines the record shared by a Go reactor and its host.
package abi

import (
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/theking90000/chomage/base"
)

const MaxSize = 64 << 10

// Wire tags are stable even if Base renumbers its states.
var states = [...]base.State{
	0: base.Unknown,
	1: base.Pending,
	2: base.Blocked,
	3: base.Converged,
}

const executionError byte = 4

// Encode writes one tag and a UTF-8 message. Execution errors supersede
// the result, even if the reconciler also returned a valid state.
func Encode(dst *[MaxSize]byte, result base.Result, err error) uint32 {
	tag, message := executionError, "invalid reconciler state"
	if err != nil {
		message = err.Error()
	} else if i := slices.Index(states[:], result.State); i >= 0 {
		tag, message = byte(i), result.Message
	}
	if len(message) >= MaxSize || !utf8.ValidString(message) {
		tag, message = executionError, "invalid or oversized reconciler message"
	}
	dst[0] = tag
	return uint32(1 + copy(dst[1:], message))
}

// Decode copies the message before the guest can reuse its memory.
func Decode(data []byte) (base.Result, error) {
	if len(data) == 0 || len(data) > MaxSize || !utf8.Valid(data[1:]) {
		return base.Result{}, errors.New("invalid WASM result")
	}
	tag, message := data[0], string(data[1:])
	if tag == executionError {
		return base.Result{}, errors.New(message)
	}
	if int(tag) >= len(states) {
		return base.Result{}, errors.New("invalid WASM result tag")
	}
	return base.Result{State: states[tag], Message: message}, nil
}
