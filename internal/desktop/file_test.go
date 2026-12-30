package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWriteFile: a file is written whole, over an old one and into a folder that
// is not there yet; when it cannot be, the old one stays as it was.
func TestWriteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "kept.json")
	has := func(what, want string) {
		t.Helper()
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s: %q, %v, want %q", what, b, err, want)
		}
	}
	for _, s := range []string{"the first and rather long version", "the second"} {
		if err := WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		has("written", s)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if WriteFile(path, []byte("the third"), 0o644) == nil {
		t.Error("written although there was no room for it")
	}
	has("after a failure", "the second")
}
