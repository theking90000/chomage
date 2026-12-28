package embedded

import (
	"encoding/binary"
	"testing"
)

func TestSquashFitsLoopDevice(t *testing.T) {
	for _, size := range []int{1, 1240, 4096, maxConfig} {
		image := squash(make([]byte, size))
		used := binary.LittleEndian.Uint64(image[40:48])
		// Linux exposes only complete 512-byte sectors to SquashFS.
		capacity := uint64(len(image) / 512 * 512)
		if used > capacity {
			t.Errorf("%d-byte config needs %d bytes, loop device exposes %d", size, used, capacity)
		}
	}
}
