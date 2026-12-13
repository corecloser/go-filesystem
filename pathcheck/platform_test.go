package pathcheck_test

import (
	"errors"
	"runtime"
	"testing"

	"github.com/forkcloser/go-filesystem/pathcheck"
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
