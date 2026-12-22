package host

import (
	"bytes"
	"path/filepath"
	"sync"
)

// The directory identifies an invocation across the existing path-based
// client APIs. Private entries never have corresponding files on macOS.
// Session.Close deregisters them before wiping their backing slices.
var profiles = struct {
	sync.RWMutex
	dirs map[string]map[string][]byte
}{dirs: make(map[string]map[string][]byte)}

func Register(dir string, entries map[string][]byte) {
	profiles.Lock()
	defer profiles.Unlock()
	profiles.dirs[dir] = entries
}

func Forget(dir string) {
	profiles.Lock()
	defer profiles.Unlock()
	delete(profiles.dirs, dir)
}

func HasProfile(dir string) bool {
	profiles.RLock()
	defer profiles.RUnlock()
	_, ok := profiles.dirs[dir]
	return ok
}

// Memory returns a caller-owned copy. A registered directory with a missing
// entry returns nil, true so a local file cannot supply the missing identity.
func Memory(path string) ([]byte, bool) {
	profiles.RLock()
	defer profiles.RUnlock()
	files, ok := profiles.dirs[filepath.Dir(path)]
	return bytes.Clone(files[filepath.Base(path)]), ok
}
