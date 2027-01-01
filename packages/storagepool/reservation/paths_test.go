package reservation

import "testing"

func TestOwnershipAndConflicts(t *testing.T) {
	a := Prefix("storage.chomage.dev") + "one"
	b := Prefix("second.storage.chomage.dev") + "one"
	c := Prefix("third.storage.chomage.dev") + "two"
	for _, key := range []string{a, b, c} {
		annotations := map[string]string{key: "data/user", "other.test/path-one": "data", "storage.chomage.dev/bytes-one": "data"}
		if got := Conflict(annotations, key, "data/user"); got != "" {
			t.Fatal(got)
		}
		for _, other := range []string{a, b, c} {
			if key == other {
				continue
			}
			for _, path := range []string{"data", "data/user", "data/user/photos"} {
				if got := Conflict(annotations, other, path); got != key {
					t.Fatalf("%s missed %s on %s", other, key, path)
				}
			}
			if got := Conflict(annotations, other, "data/users"); got != "" {
				t.Fatal(got)
			}
		}
	}
}
