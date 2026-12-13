package pathcheck

import (
	"fmt"
	"regexp"
)

var (
	posixKeywords = regexp.MustCompile(`^\.{1,2}$`)
	posixReserved = regexp.MustCompile(`[\x{0}/]`)
)

func validatePosix(component string) error {
	if posixReserved.MatchString(component) {
		return fmt.Errorf("%w: %q (%q)", errForbiddenChars, component, posixReserved)
	}

	if posixKeywords.MatchString(component) {
		return fmt.Errorf("%w: %q (%q)", errForbiddenKeywords, component, posixKeywords)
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
