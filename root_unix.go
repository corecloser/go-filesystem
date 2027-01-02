//go:build !windows

package filesystem

import (
	"os"

	"go.farcloser.world/xos"
)

// openRoot opens a directory a file of a mode is to be written in, dir as
// filepath.Split gives it, or returns nil where the file is to go by its
// path: a directory the process may write and search but not read does not
// open, and a file opened in an open directory takes permission bits and no
// other.
func openRoot(dir string, perm os.FileMode) *os.Root {
	if perm != perm.Perm() {
		return nil
	}

	// As "dir/.", which the system refuses for what is no directory before
	// it opens it: the open of a FIFO waits for whoever writes to it.
	root, err := xos.OpenRoot(dir + ".")
	if err != nil {
		return nil
	}

	return root
}
