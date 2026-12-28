package pathcheck

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// See https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file
const (
	// windowsReserved are the characters no name holds, with the control
	// characters.
	windowsReserved = `<>:"/\|?*`
	// windowsPortNumbers are what follows COM or LPT in a device's name: the
	// superscript digits count as digits there.
	windowsPortNumbers = "123456789¹²³"
)

func validateWindows(component string) error {
	if strings.ContainsFunc(component, isWindowsReserved) {
		return fmt.Errorf("%w: %q (a control character, or one of %s)", errForbiddenChars, component, windowsReserved)
	}

	if isWindowsDevice(component) {
		return fmt.Errorf("%w: %q (a device's name)", errForbiddenKeywords, component)
	}

	if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
		return fmt.Errorf("%w: %q", errNoEndingSpaceDot, component)
	}

	return nil
}

func isWindowsReserved(r rune) bool {
	return r < ' ' || strings.ContainsRune(windowsReserved, r)
}

// isWindowsDevice reports a device's name, in any case, alone or before an
// extension, whatever spaces end it there: CON, PRN, NUL, AUX, CONIN$,
// CONOUT$, and COM or LPT with its number. Before Windows 11, Windows opens
// the device for "nul.txt" and for "nul .txt" as it does for "nul".
func isWindowsDevice(component string) bool {
	name, _, _ := strings.Cut(component, ".")
	name = strings.TrimRight(name, " ")

	for _, device := range []string{"con", "prn", "nul", "aux", "conin$", "conout$"} {
		if strings.EqualFold(name, device) {
			return true
		}
	}

	const port = len("com")
	if len(name) <= port || !strings.EqualFold(name[:port], "com") && !strings.EqualFold(name[:port], "lpt") {
		return false
	}

	number, size := utf8.DecodeRuneInString(name[port:])

	return port+size == len(name) && strings.ContainsRune(windowsPortNumbers, number)
}

// socketPathMaxWindows is the maximum length of a Unix socket path on Windows.
// On Windows (10+), sun_path is 108 bytes (including null terminator), same as Linux.
// AF_UNIX support was added in Windows 10 Build 17063.
//
// References:
//   - https://devblogs.microsoft.com/commandline/af_unix-comes-to-windows/
//   - Windows SDK: afunix.h defines UNIX_PATH_MAX = 108
const socketPathMaxWindows = 108

// longPathPrefix opens a long path; longUNCPrefix follows it for a share
// (`\\?\UNC\server\share`).
const (
	longPathPrefix = `\\?\`
	longUNCPrefix  = `UNC\`
)
