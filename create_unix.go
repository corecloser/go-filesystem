//go:build !windows

package filesystem

import (
	"os"

	"go.farcloser.world/xos"
)

// createNew creates the file at a path that names none, with perm before
// umask, open to be read and written.
func createNew(path string, perm os.FileMode) (*os.File, error) {
	return xos.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm) //nolint:wrapcheck // as os gives it
}
