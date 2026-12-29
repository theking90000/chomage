package talosenrollment

import (
	"errors"
	"net"
	"syscall"
	"testing"
)

func TestUnreachable(t *testing.T) {
	if !unreachable(&net.OpError{Op: "connect", Net: "tcp", Err: errors.New("no route to host")}) || !unreachable(syscall.EHOSTUNREACH) {
		t.Fatal("missed unreachable host")
	}
	if unreachable(syscall.ECONNREFUSED) || unreachable(errors.New("no route to host")) {
		t.Fatal("unexpected SSH fallback")
	}
}
