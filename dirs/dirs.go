package dirs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"go.farcloser.world/filesystem/pathcheck"
)

const (
	osDarwin  = "darwin"
	osIOS     = "ios"
	osWindows = "windows"
)

// ErrNoHome is the error of a process without a home directory, as a service
// account's or a bare container's: the machine's doing, not the program's.
// It comes with os.UserHomeDir's own error, or with the relative path the
// environment gives for one, from HomeDir and from every directory that is
// under the home directory.
var ErrNoHome = errors.New("dirs: no home directory")

var (
	// errNoName is the error of an App that For did not make.
	errNoName = errors.New("dirs: an App without a name; For makes one")
	// errRelative is the error of a place the environment gives as a relative
	// path, where that is refused and not ignored.
	errRelative = errors.New("not an absolute path")
)

// App is an application's name, and through it the directories that are the
// application's own. For makes one; the zero App names no application, and
// each of its directories is an error.
type App struct {
	name string
}

// For returns the App of the application called name, which names each of
// its directories: it is their last component, but for Cache on Windows,
// <name>\cache, for Logs off macOS, <name>/log, and for Runtime where the
// environment names no directory of the user's own, <name>-<uid>: Runtime is
// then an error for a name too long to carry the uid. A name that is not a
// path component the platform takes, as pathcheck.ValidateComponent holds it,
// is that function's error.
func For(name string) (App, error) {
	if err := pathcheck.ValidateComponent(name); err != nil {
		return App{}, fmt.Errorf("dirs: application name %q: %w", name, err)
	}

	return App{name: name}, nil
}

// HomeDir returns the user's home directory, as os.UserHomeDir has it: $HOME
// on Unix, %USERPROFILE% on Windows. Without one the error is ErrNoHome, and
// a relative path is not one: it names another directory wherever the
// process stands.
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoHome, err)
	}

	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("%w: %q: %w", ErrNoHome, home, errRelative)
	}

	return home, nil
}

// Data returns the directory for the application's own data, which is not
// the user's documents and cannot be made again.
//
// On Linux: $XDG_DATA_HOME/<name> (defaults to ~/.local/share/<name>)
// On macOS: ~/Library/Application Support/<name>
// On Windows: %LOCALAPPDATA%\<name> (defaults to %USERPROFILE%\AppData\Local\<name>).
func (a App) Data() (string, error) {
	return a.within(dataBase())
}

// State returns the directory for state: what persists between runs and is
// not worth carrying to another machine, as a history, a log or what was
// open.
//
// macOS and Windows have no place of their own for state, so there it is
// Data's directory: a file name used in both lands in one directory.
//
// On Linux: $XDG_STATE_HOME/<name> (defaults to ~/.local/state/<name>)
// On macOS: ~/Library/Application Support/<name> (the same as Data)
// On Windows: %LOCALAPPDATA%\<name> (the same as Data).
func (a App) State() (string, error) {
	switch runtime.GOOS {
	case osDarwin, osIOS, osWindows:
		return a.within(dataBase())
	default:
		return a.within(xdg("XDG_STATE_HOME", ".local", "state"))
	}
}

// Config returns the directory for the user's configuration of the
// application.
//
// On Linux: $XDG_CONFIG_HOME/<name> (defaults to ~/.config/<name>)
// On macOS: ~/Library/Application Support/<name> (the same as Data)
// On Windows: %APPDATA%\<name>, the roaming profile; without %APPDATA%, or
// with a relative path there, it is an error.
func (a App) Config() (string, error) {
	switch runtime.GOOS {
	case osDarwin, osIOS:
		return a.within(dataBase())
	case osWindows:
		base, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("dirs: %w", err)
		}

		if !filepath.IsAbs(base) {
			return "", fmt.Errorf("dirs: %%APPDATA%% %q: %w", base, errRelative)
		}

		return a.within(base, nil)
	default:
		return a.within(xdg("XDG_CONFIG_HOME", ".config"))
	}
}

// Cache returns the directory for what the application can make or fetch
// again, and may lose at any time.
//
// On Linux: $XDG_CACHE_HOME/<name> (defaults to ~/.cache/<name>)
// On macOS: ~/Library/Caches/<name>
// On Windows: %LOCALAPPDATA%\<name>\cache, inside Data's directory.
func (a App) Cache() (string, error) {
	switch runtime.GOOS {
	case osDarwin, osIOS:
		return a.within(underHome("Library", "Caches"))
	case osWindows:
		data, err := a.within(dataBase())
		if err != nil {
			return "", err
		}

		return filepath.Join(data, "cache"), nil
	default:
		return a.within(xdg("XDG_CACHE_HOME", ".cache"))
	}
}

// Logs returns the directory for the application's log files.
//
// macOS has a place for them, which its Console shows. Elsewhere they are
// state, in a directory of their own inside State's: what a program keeps of
// what it did is the first thing the XDG specification calls state.
//
// On Linux: $XDG_STATE_HOME/<name>/log (defaults to ~/.local/state/<name>/log)
// On macOS: ~/Library/Logs/<name>
// On Windows: %LOCALAPPDATA%\<name>\log, inside Data's directory.
func (a App) Logs() (string, error) {
	switch runtime.GOOS {
	case osDarwin, osIOS:
		return a.within(underHome("Library", "Logs"))
	default:
		state, err := a.State()
		if err != nil {
			return "", err
		}

		return filepath.Join(state, "log"), nil
	}
}

// Runtime returns the directory for what lives as long as the session does:
// a socket, a lock, a process's identifier.
//
// On Linux: $XDG_RUNTIME_DIR/<name>, a directory of the user's alone; without
// that variable, <name>-<uid> in the temporary directory, <uid> being
// os.Geteuid's.
// On macOS: <name> in $TMPDIR, which the system sets to a directory of the
// user's own; without that variable, <name>-<uid> in /tmp.
// On Windows: <name> in the user's temporary directory.
//
// A temporary directory the environment gives as a relative path is an error,
// and so is a <name>-<uid> that is not a path component the platform takes,
// as pathcheck.ValidateComponent holds it: a name too long to carry the uid.
//
// <name>-<uid> is a name of the user's own in a directory every user shares,
// where another user can still make it first. Every process that uses it
// checks first, with os.Lstat, that it is a directory of the user's own that
// nobody else may write: the one that creates it, and as much the one that
// only opens what is in it, which would otherwise dial another user's socket.
func (a App) Runtime() (string, error) {
	switch runtime.GOOS {
	case osWindows:
		return a.within(temporary())
	case osDarwin, osIOS:
		if os.Getenv("TMPDIR") != "" {
			return a.within(temporary())
		}

		return a.shared()
	default:
		if dir, ok := absolute("XDG_RUNTIME_DIR"); ok {
			return a.within(dir, nil)
		}

		return a.shared()
	}
}

// shared is the application's directory in a temporary directory every user
// shares: one component, so that the path returned is the entry to check
// there, and the user's by its name, or the second user of an application
// finds the first one's directory at their own path. The name For took is a
// component alone, and with the uid after it may be too long for one.
func (a App) shared() (string, error) {
	dir, err := a.within(temporary())
	if err != nil {
		return "", err
	}

	uid := "-" + strconv.Itoa(os.Geteuid())
	if err = pathcheck.ValidateComponent(a.name + uid); err != nil {
		return "", fmt.Errorf("dirs: runtime directory name %q: %w", a.name+uid, err)
	}

	return dir + uid, nil
}

// temporary is os.TempDir, refused when the environment makes it a relative
// path: refused, not replaced, since the default is the directory every user
// shares, a weaker place than the user's own to be given unasked.
func temporary() (string, error) {
	dir := os.TempDir()
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("dirs: the temporary directory %q: %w", dir, errRelative)
	}

	return dir, nil
}

// within is the application's directory in base, or the error base came with.
func (a App) within(base string, err error) (string, error) {
	if err != nil {
		return "", err
	}

	if a.name == "" {
		return "", errNoName
	}

	return filepath.Join(base, a.name), nil
}

// dataBase is where applications keep their data.
func dataBase() (string, error) {
	switch runtime.GOOS {
	case osDarwin, osIOS:
		return underHome("Library", "Application Support")
	case osWindows:
		if local, ok := absolute("LOCALAPPDATA"); ok {
			return local, nil
		}

		return underHome("AppData", "Local")
	default:
		return xdg("XDG_DATA_HOME", ".local", "share")
	}
}

// xdg is an XDG base directory: the variable's when it counts, the default
// under the home directory otherwise.
func xdg(variable string, fallback ...string) (string, error) {
	if dir, ok := absolute(variable); ok {
		return dir, nil
	}

	return underHome(fallback...)
}

// absolute returns a variable's value when it is an absolute path, as the XDG
// specification lets its own count: "All paths set in these environment
// variables must be absolute. If an implementation encounters a relative path
// in any of these variables it should consider the path invalid and ignore
// it" (XDG Base Directory 0.8). %LOCALAPPDATA% is held to the same.
func absolute(variable string) (string, bool) {
	dir := os.Getenv(variable)

	return dir, filepath.IsAbs(dir)
}

// underHome is the path under the user's home directory, or HomeDir's error.
func underHome(elem ...string) (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(append([]string{home}, elem...)...), nil
}
