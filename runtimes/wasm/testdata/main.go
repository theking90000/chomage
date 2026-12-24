package main

import (
	"os"
	"unsafe"
)

var (
	passes byte
	mode   uint32
	result [2]byte
)

//go:wasmexport set_mode
func setMode(value uint32) { mode = value }

//go:wasmexport reconcile
func reconcile() uint64 {
	passes++
	// Check isolation afresh. Only the diagnostic depends on retained state.
	tag := byte(3) // Converged
	if _, present := os.LookupEnv("CHOMAGE_TEST_HOST"); present || len(os.Args) > 1 {
		tag = 2 // Blocked
	}
	result = [2]byte{tag, '0' + passes}
	switch mode {
	case 1:
		panic("trap")
	case 2:
		return 0
	case 3:
		return 0xffffffff00000002
	case 4:
		result[0] = 255
	case 5:
		result[1] = 255
	case 6:
		for {
		}
	case 7:
		return 65537
	case 8:
		result[0] = 4 // Execution error without a message.
		return uint64(uintptr(unsafe.Pointer(&result[0])))<<32 | 1
	}
	return uint64(uintptr(unsafe.Pointer(&result[0])))<<32 | uint64(len(result))
}

func main() {}
