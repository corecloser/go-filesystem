//go:build windows

package filesystem_test

import "os"

// expectedMode is the mode a written file has: Windows keeps only whether
// the owner may write.
func expectedMode(perm os.FileMode) os.FileMode {
	if perm&0o200 == 0 {
		return 0o444
	}

	return 0o666
}
