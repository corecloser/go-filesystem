package dirs_test

// The contract, from dirs' docs and the platforms' own:
//   - Linux and the other Unix systems, the XDG Base Directory spec (0.8):
//     data in $XDG_DATA_HOME, else $HOME/.local/share; configuration in
//     $XDG_CONFIG_HOME, else $HOME/.config; state in $XDG_STATE_HOME, else
//     $HOME/.local/state; cache in $XDG_CACHE_HOME, else $HOME/.cache;
//     runtime files in $XDG_RUNTIME_DIR, else (dirs' choice, the spec
//     naming none and asking for a directory "owned by the user") in the
//     temporary directory, under the name and the effective user's id.
//     A variable unset, empty or relative counts as absent: "All
//     paths set in these environment variables must be absolute. If an
//     implementation encounters a relative path in any of these variables it
//     should consider the path invalid and ignore it."
//   - macOS, Apple's File System Programming Guide: data and configuration
//     in ~/Library/Application Support, cache in ~/Library/Caches; runtime
//     files in $TMPDIR, the user's own, else in /tmp under the name and the
//     user's id, as on Linux. The XDG variables play no part.
//   - Windows, the Known Folders reference: data and cache under
//     %LOCALAPPDATA% (default %USERPROFILE%\AppData\Local), the cache in a
//     "cache" directory inside the application's data; configuration under
//     %APPDATA%; runtime files in the temporary directory.
//   - State, where the platform names no place for it, macOS and Windows, is
//     the data directory.
//   - Logs are in ~/Library/Logs on macOS ("log files for the console",
//     which "users can also view ... using the Console app", the same
//     guide). Elsewhere they are state, the spec's first example of it
//     ("actions history (logs, history, recently used files, ...)"), in a
//     "log" directory inside the application's state.
//   - Every directory is the application's own: its last component is the
//     application's name, but for the cache on Windows, for the logs off
//     macOS, and for runtime files where the environment names no directory
//     of the user's own: there the user's id follows the name, in a
//     temporary directory every user shares: one component, the entry its
//     creator checks. A name too long to carry the id has no runtime
//     directory there: the two make no component, as pathcheck holds one.
//   - A directory that needs the home directory, which is os.UserHomeDir's,
//     or on Windows %APPDATA%, is an error without it; one that does not is
//     not.
//   - No directory is a relative path, which names another directory
//     wherever the process stands. %LOCALAPPDATA% holding one counts as
//     absent, as an XDG variable does; a home directory, %APPDATA% or a
//     temporary directory that is one is an error, the home directory's being
//     that there is none.
//   - dirs names directories and creates none.
//   - For takes a name the platform takes as a path component, and refuses
//     any other as pathcheck does; the zero App has no directory.

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"go.farcloser.world/filesystem/pathcheck"
)

// homeVariable is the variable the platform reads the home directory from.
func homeVariable() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}

	return "HOME"
}

// place is where a directory belongs, or that it has no place: what it needs
// is missing from the environment.
type place struct {
	path    string
	missing bool
	// homeless says that what is missing is the home directory.
	homeless bool
}

// under is name in base, when there is a base.
func under(base place, elem ...string) place {
	if base.missing {
		return base
	}

	return place{path: filepath.Join(append([]string{base.path}, elem...)...)}
}

// variable is the variable's value as a place, missing when it is empty or a
// relative path.
func variable(name string) place {
	value := os.Getenv(name)

	return place{path: value, missing: !filepath.IsAbs(value)}
}

// home is the home directory as os.UserHomeDir has it, which is the
// variable's on most systems and a fixed place on a few. A relative path is
// no home directory.
func home() place {
	dir, err := os.UserHomeDir()
	none := err != nil || !filepath.IsAbs(dir)

	return place{path: dir, missing: none, homeless: none}
}

// temporary is the temporary directory as os.TempDir has it, missing when
// that is a relative path.
func temporary() place {
	dir := os.TempDir()

	return place{path: dir, missing: !filepath.IsAbs(dir)}
}

// shared is the application's place in a temporary directory every user
// shares: its name and the user's id, one component, and no place when the
// two make none.
func shared(app string) place {
	name := app + "-" + strconv.Itoa(os.Geteuid())
	if pathcheck.ValidateComponent(name) != nil {
		return place{missing: true}
	}

	return under(temporary(), name)
}

// xdgOr is the XDG variable's value when it is an absolute path, otherwise
// the default under the home directory.
func xdgOr(name string, fallback ...string) place {
	if dir := os.Getenv(name); dir != "" && filepath.IsAbs(dir) {
		return place{path: dir}
	}

	return under(home(), fallback...)
}

// expected is where each of the application's directories belongs, per the
// contract, given the environment.
func expected(app string) map[string]place {
	home := home()
	temporary := temporary()

	switch runtime.GOOS {
	case "darwin", "ios":
		support := under(home, "Library", "Application Support", app)

		runtimeDir := shared(app)
		if os.Getenv("TMPDIR") != "" {
			runtimeDir = under(temporary, app)
		}

		return map[string]place{
			"Data": support, "State": support, "Config": support,
			"Cache":   under(home, "Library", "Caches", app),
			"Logs":    under(home, "Library", "Logs", app),
			"Runtime": runtimeDir,
		}
	case "windows":
		local := variable("LOCALAPPDATA")
		if local.missing {
			local = under(home, "AppData", "Local")
		}

		return map[string]place{
			"Data": under(local, app), "State": under(local, app),
			"Config":  under(variable("APPDATA"), app),
			"Cache":   under(local, app, "cache"),
			"Logs":    under(local, app, "log"),
			"Runtime": under(temporary, app),
		}
	default:
		runtimeDir := shared(app)
		if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" && filepath.IsAbs(dir) {
			runtimeDir = place{path: filepath.Join(dir, app)}
		}

		return map[string]place{
			"Data":    under(xdgOr("XDG_DATA_HOME", ".local", "share"), app),
			"State":   under(xdgOr("XDG_STATE_HOME", ".local", "state"), app),
			"Config":  under(xdgOr("XDG_CONFIG_HOME", ".config"), app),
			"Cache":   under(xdgOr("XDG_CACHE_HOME", ".cache"), app),
			"Logs":    under(xdgOr("XDG_STATE_HOME", ".local", "state"), app, "log"),
			"Runtime": runtimeDir,
		}
	}
}
