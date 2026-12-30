package server

// SetOpenFolder replaces what shows a folder on the screen, for the tests.
func SetOpenFolder(f func(dir string) error) (restore func()) {
	old := openFolder
	openFolder = f
	return func() { openFolder = old }
}
