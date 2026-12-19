package pathcheck

import (
	"fmt"
	"strings"
)

// posixReserved are the characters no name holds: NUL and the separator.
const posixReserved = "\x00/"

func validatePosix(component string) error {
	if strings.ContainsAny(component, posixReserved) {
		return fmt.Errorf("%w: %q (NUL or /)", errForbiddenChars, component)
	}

	if component == "." || component == ".." {
		return fmt.Errorf("%w: %q", errForbiddenKeywords, component)
	}

	return nil
}

// socketPathMaxLinux is the maximum length of a Unix socket path on Linux.
// There, and on illumos and Solaris, sun_path is 108 bytes (including null terminator).
// See: unix(7) man page, /usr/include/sys/un.h.
const socketPathMaxLinux = 108

// socketPathMaxDarwin is the maximum length of a Unix socket path on macOS,
// where sun_path is 104 bytes (including null terminator).
// See: /usr/include/sys/un.h.
const socketPathMaxDarwin = 104
