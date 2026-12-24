package abi

import (
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/base"
)

func TestEncode(t *testing.T) {
	var record [MaxSize]byte
	for tag, state := range []base.State{base.Unknown, base.Pending, base.Blocked, base.Converged} {
		if n := Encode(&record, base.Result{State: state}, nil); n != 1 || record[0] != byte(tag) {
			t.Fatalf("state %d encoded as %v", state, record[:n])
		}
	}
	for _, message := range []string{"", strings.Repeat("x", MaxSize-1)} {
		n := Encode(&record, base.Result{}, errors.New(message))
		if record[0] != 4 || string(record[1:n]) != message {
			t.Fatalf("failed to encode error of length %d", len(message))
		}
	}
	for _, result := range []base.Result{{State: 255}, {Message: "\xff"}, {Message: strings.Repeat("x", MaxSize)}} {
		n := Encode(&record, result, nil)
		if record[0] != 4 || n <= 1 || n > MaxSize {
			t.Fatalf("invalid result encoded as tag %d with length %d", record[0], n)
		}
	}
}
