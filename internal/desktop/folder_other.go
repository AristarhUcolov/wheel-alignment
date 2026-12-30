//go:build !windows

package desktop

func openFolder(dir string) error { return Open(dir) }
