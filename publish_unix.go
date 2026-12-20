//go:build !windows

package filesystem

import (
	"os"

	"go.farcloser.world/xos"
)

// openToFlush opens a file whose content is to be flushed: for reading,
// which is all a flush asks for here.
func openToFlush(name string) (*os.File, error) {
	return xos.Open(name) //nolint:wrapcheck // Publish, its only caller, returns it as os gave it
}
