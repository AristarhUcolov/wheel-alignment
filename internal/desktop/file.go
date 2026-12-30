package desktop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// WriteFile puts data into a file, whole or not at all, and makes the folder for
// it if there is none. The data is on the disk before the old file is replaced:
// a laptop whose battery dies in between must find one of the two when it wakes
// up, and not a file of zeros.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return patiently(func() error { return os.Rename(tmp, path) })
}

// ReadFile reads a file WriteFile has written. One that could not be read would
// pass for missing, and the program would begin afresh and write over it.
func ReadFile(path string) (b []byte, err error) {
	err = patiently(func() error {
		b, err = os.ReadFile(path)
		return err
	})
	return b, err
}

// patiently does something with a file. On Windows an antivirus or an indexer
// may be looking into it at this very moment, and nobody else can touch it. It
// lets go soon.
func patiently(do func() error) error {
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		err := do()
		if err == nil || errors.Is(err, fs.ErrNotExist) || wait > 400*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}
