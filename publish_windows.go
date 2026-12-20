//go:build windows

package filesystem

import (
	"os"

	"go.farcloser.world/xos"
)

// openToFlush opens a file whose content is to be flushed: for writing,
// which FlushFileBuffers asks for.
func openToFlush(name string) (*os.File, error) {
	return xos.OpenFile(name, os.O_WRONLY, 0) //nolint:wrapcheck // Publish, its only caller, returns it as os gave it
}
