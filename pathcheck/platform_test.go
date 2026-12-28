package pathcheck_test

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"go.farcloser.world/filesystem/pathcheck"
)

func TestNative(t *testing.T) {
	t.Parallel()

	want, ok := map[string]pathcheck.Platform{
		"linux":   pathcheck.Linux(),
		"android": pathcheck.Linux(),
		"illumos": pathcheck.Linux(),
		"solaris": pathcheck.Linux(),
		"windows": pathcheck.Windows(),
	}[runtime.GOOS]
	if !ok {
		want = pathcheck.Darwin()
	}

	if got := pathcheck.Native(); got != want {
		t.Errorf("Native() = %v on %s, want %v", got, runtime.GOOS, want)
	}
}

// accepted and refused hold Windows to a list of paths it takes and a list it
// refuses as ErrInvalidPath.
func accepted(t *testing.T, paths ...string) {
	t.Helper()

	for _, path := range paths {
		if err := pathcheck.Windows().Validate(path); err != nil {
			t.Errorf("Validate(%q) = %v, want it accepted", path, err)
		}
	}
}

func refused(t *testing.T, paths ...string) {
	t.Helper()

	for _, path := range paths {
		if err := pathcheck.Windows().Validate(path); !errors.Is(err, pathcheck.ErrInvalidPath) {
			t.Errorf("Validate(%q) = %v, want ErrInvalidPath", path, err)
		}
	}
}

// TestWindowsLongPathNeedsDriveRoot: a long path to a drive starts at its root
// (`\\?\C:\`). Without it, `\\?\C:` is the volume device, and `\\?\C:name` is
// relative to the drive's current directory, which Windows rules out after
// `\\?\`.
func TestWindowsLongPathNeedsDriveRoot(t *testing.T) {
	t.Parallel()

	accepted(t, `\\?\C:\`, `\\?\c:\dir\name`)
	refused(t, `\\?\C:`, `\\?\C:name`, `\\?\a:b`, `\\?\c:dir\name`)
}

// TestWindowsUNCNamesAShare: a UNC path names a server and a share, which
// together form its volume; a server alone is no filesystem entry.
func TestWindowsUNCNamesAShare(t *testing.T) {
	t.Parallel()

	accepted(t,
		`\\server\share`, `\\server\share\dir`, `//server/share`, `\/server\\share`,
		`\\?\UNC\server\share`, `\\?\unc\server\share\dir`, `\server`, `C:\server`)
	refused(t,
		`\\`, `\\server`, `\\server\`, `\\server\\`, `//server`, `\\?\UNC\`, `\\?\UNC\server`, `\\?\UNC\server\`)
}

// TestWindowsLongPathHasNoEmptyName: Win32 does not normalize a long path, so
// "\\" in it is an empty name; elsewhere it is one separator.
func TestWindowsLongPathHasNoEmptyName(t *testing.T) {
	t.Parallel()

	accepted(t, `\\?\C:\`, `\\?\C:\a\b`, `\\?\C:\a\`, `\\?\UNC\server\share\`, `C:\a\\b`, `\\server\\share`)
	refused(t,
		`\\?\C:\\a`, `\\?\C:\a\\b`, `\\?\UNC\\server\share`, `\\?\UNC\server\\share`, `\\?\UNC\server\share\\x`)
}

// TestWindowsDeviceBeforeSpaces: Windows drops the spaces that end a device's
// name before its extension, so "NUL .txt" is NUL as "NUL.txt" is. A space
// anywhere else, or another blank there, makes another name.
func TestWindowsDeviceBeforeSpaces(t *testing.T) {
	t.Parallel()

	accepted(t, "NUL x.txt", " NUL.txt", "NUL\u00a0.txt", "NULL .txt", "COM0 .txt", "COM10 .txt")
	refused(t, "NUL .txt", "con .txt", "COM1 .txt", "aux  .tar.gz", "LPT¹ .x", `C:\dir\NUL .txt`)
}

// TestWindowsConsoleNames: CONIN$ and CONOUT$ open the console as CON does, in
// any case, alone or before an extension.
func TestWindowsConsoleNames(t *testing.T) {
	t.Parallel()

	accepted(t, "CONIN", "CONOUT", "CON$", "CONIN$$", "$CONIN$", `C:\dir\CONOUT$x`)
	refused(t, "CONIN$", "CONOUT$", "conin$", "ConOut$", "CONIN$.txt", "conout$ .log", `C:\dir\CONOUT$`)
}

// TestDarwinCountsUTF16Units: Darwin takes 255 UTF-16 code units of a name,
// whatever bytes they make, and not one more; Linux takes 255 bytes.
func TestDarwinCountsUTF16Units(t *testing.T) {
	t.Parallel()

	for char, units := range map[string]int{"a": 1, "ø": 1, "あ": 1, "😀": 2} {
		longest := strings.Repeat(char, 255/units) + strings.Repeat("a", 255%units)

		if err := pathcheck.Darwin().ValidateComponent(longest); err != nil {
			t.Errorf("Darwin: 255 UTF-16 code units of %q, %d bytes: %v", char, len(longest), err)
		}

		if err := pathcheck.Darwin().ValidateComponent(longest + "a"); !errors.Is(err, pathcheck.ErrInvalidPath) {
			t.Errorf("Darwin: 256 UTF-16 code units of %q = %v, want ErrInvalidPath", char, err)
		}

		if err := pathcheck.Linux().ValidateComponent(longest); (err == nil) != (len(longest) <= 255) {
			t.Errorf("Linux: %d bytes of %q = %v", len(longest), char, err)
		}
	}
}
