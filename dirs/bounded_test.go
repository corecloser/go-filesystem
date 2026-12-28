package dirs_test

// The bounded check: every directory, under every state of the variables the
// platforms read, each one absent, empty, relative or absolute, the home
// directory there, missing or relative, held to the contract.

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.farcloser.world/filesystem/dirs"
	"go.farcloser.world/filesystem/pathcheck"
)

const appName = "dirs-test"

// variables are the ones a platform's directories are read from, the home
// directory's aside.
func variables() []string {
	return []string{
		"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR",
		"LOCALAPPDATA", "APPDATA", "TMPDIR", "TMP", "TEMP",
	}
}

// states are what a variable can hold: nothing at all, the empty string, a
// relative path, an absolute one. The absolute one is in root, a directory of
// the test's.
func states(root, name string) map[string]*string {
	empty, relative, absolute := "", filepath.Join("relative", name), filepath.Join(root, name)

	return map[string]*string{"unset": nil, "empty": &empty, "relative": &relative, "absolute": &absolute}
}

// set gives the variable the value for the test's duration, or takes it out
// of the environment when there is none.
func set(t *testing.T, name string, value *string) {
	t.Helper()

	// Setenv registers the restoring of what the variable held.
	t.Setenv(name, "")

	if value == nil {
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}

		return
	}

	t.Setenv(name, *value)
}

// homes are what the home directory's variable can hold: a directory in
// root, nothing at all, a relative path.
func homes(root string) map[string]*string {
	there, relative := filepath.Join(root, "home"), filepath.Join("relative", "home")

	return map[string]*string{"a home": &there, "no home": nil, "a relative home": &relative}
}

// directories are an App's, by name.
func directories(app dirs.App) map[string]func() (string, error) {
	return map[string]func() (string, error){
		"Data": app.Data, "State": app.State, "Config": app.Config, "Cache": app.Cache, "Logs": app.Logs,
		"Runtime": app.Runtime,
	}
}

// check holds every directory of app to the contract, in the environment as
// it stands.
func check(t *testing.T, app dirs.App, what string) {
	t.Helper()

	want := expected(appName)

	for name, directory := range directories(app) {
		got, err := directory()

		switch {
		case err == nil && !filepath.IsAbs(got):
			t.Errorf("%s: %s = %q, a relative path", what, name, got)
		case want[name].missing && err == nil:
			t.Errorf("%s: %s = %q, want an error: what it needs is not in the environment", what, name, got)
		case want[name].missing && errors.Is(err, dirs.ErrNoHome) != want[name].homeless:
			t.Errorf("%s: %s: %v; is ErrNoHome: %t, and the home directory is what is missing: %t",
				what, name, err, !want[name].homeless, want[name].homeless)
		case !want[name].missing && (err != nil || got != want[name].path):
			t.Errorf("%s: %s = %q, %v; want %q", what, name, got, err, want[name].path)
		}
	}
}

// TestHomeDir: the home directory is the one os.UserHomeDir gives, and a
// process without one is told so by ErrNoHome, with what os said of it. A
// relative path is no home directory, and the error names it.
//
//nolint:paralleltest // sets the process's environment
func TestHomeDir(t *testing.T) {
	for state, value := range homes(t.TempDir()) {
		t.Run(state, func(t *testing.T) {
			set(t, homeVariable(), value)

			want, osErr := os.UserHomeDir()
			got, err := dirs.HomeDir()

			switch {
			case osErr != nil:
				if got != "" || !errors.Is(err, dirs.ErrNoHome) || !strings.Contains(err.Error(), osErr.Error()) {
					t.Errorf("HomeDir = %q, %v; want ErrNoHome saying %q", got, err, osErr)
				}
			case !filepath.IsAbs(want):
				if got != "" || !errors.Is(err, dirs.ErrNoHome) || !strings.Contains(err.Error(), strconv.Quote(want)) {
					t.Errorf("HomeDir = %q, %v; want ErrNoHome naming %q", got, err, want)
				}
			case err != nil || got != want:
				t.Errorf("HomeDir = %q, %v; want %q", got, err, want)
			}

			if value != nil && filepath.IsAbs(*value) && got != *value {
				t.Errorf("HomeDir = %q, want the variable's %q", got, *value)
			}
		})
	}
}

// TestBoundedDirectories: with a home directory and without one, all the
// variables in one state, then each variable in each state while the others
// are absent.
//
//nolint:paralleltest // sets the process's environment
func TestBoundedDirectories(t *testing.T) {
	app, err := dirs.For(appName)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()

	for homeState, homeValue := range homes(root) {
		for state := range states(root, "") {
			t.Run(homeState+", every variable "+state, func(t *testing.T) {
				set(t, homeVariable(), homeValue)

				for _, name := range variables() {
					set(t, name, states(root, name)[state])
				}

				check(t, app, t.Name())
			})
		}

		for _, name := range variables() {
			for state, value := range states(root, name) {
				t.Run(homeState+", "+name+" "+state, func(t *testing.T) {
					set(t, homeVariable(), homeValue)

					for _, other := range variables() {
						set(t, other, nil)
					}

					set(t, name, value)
					check(t, app, t.Name())
				})
			}
		}
	}
}

// TestCreatesNothing: asking for every directory leaves the home directory,
// and the directories the variables name, as empty as they were.
func TestCreatesNothing(t *testing.T) {
	app, err := dirs.For(appName)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()

	set(t, homeVariable(), &root)

	for _, name := range variables() {
		set(t, name, states(root, name)["absolute"])
	}

	t.Setenv("TMPDIR", root)
	t.Setenv("TMP", root)

	for name, directory := range directories(app) {
		if _, err = directory(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	left, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}

	if len(left) != 0 {
		t.Fatalf("asking for the directories left %v in the home directory", left)
	}
}

// TestFor: a name is taken when the platform takes it as a path component,
// and refused as pathcheck refuses it otherwise.
func TestFor(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"app", "an app", ".app", "app.d", "ünïcode", strings.Repeat("n", 255),
		"", " ", ".", "..", "a/b", "a\x00b", strings.Repeat("n", 256), "nul", "a:b", "a\\b", "app.",
	} {
		componentErr := pathcheck.ValidateComponent(name)
		app, err := dirs.For(name)

		switch {
		case (err == nil) != (componentErr == nil):
			t.Errorf("For(%q) = %v, where pathcheck.ValidateComponent = %v", name, err, componentErr)
		case err != nil && !errors.Is(err, pathcheck.ErrInvalidPath):
			t.Errorf("For(%q) = %v, want pathcheck.ErrInvalidPath", name, err)
		case err != nil:
			if dir, dirErr := app.Runtime(); dirErr == nil {
				t.Errorf("For(%q) failed, and its App still has a directory: %q", name, dir)
			}
		}
	}
}

// TestRuntimeOfALongName: the longest name For takes has no room for the
// user's id. Where Runtime is <name>-<uid>, it is pathcheck's error for that
// component, and no path; in a directory of the user's own, it is <name>.
//
//nolint:paralleltest // sets the process's environment
func TestRuntimeOfALongName(t *testing.T) {
	name := strings.Repeat("n", 255)

	app, err := dirs.For(name)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()

	for state, value := range map[string]*string{"a directory of the user's own": &root, "none": nil} {
		t.Run(state, func(t *testing.T) {
			for _, variable := range []string{"XDG_RUNTIME_DIR", "TMPDIR", "TMP", "TEMP"} {
				set(t, variable, value)
			}

			want := expected(name)["Runtime"]
			got, err := app.Runtime()

			switch {
			case want.missing && (got != "" || !errors.Is(err, pathcheck.ErrInvalidPath)):
				t.Errorf("Runtime = %q, %v; want pathcheck.ErrInvalidPath: the name has no room for the user's id",
					got, err)
			case !want.missing && (err != nil || got != want.path):
				t.Errorf("Runtime = %q, %v; want %q", got, err, want.path)
			}
		})
	}
}

// TestZeroApp: the App that For did not make has no directory, though the
// environment has a place for each.
//
//nolint:paralleltest // sets the process's environment
func TestZeroApp(t *testing.T) {
	root := t.TempDir()

	set(t, homeVariable(), &root)
	set(t, "APPDATA", &root)

	for _, shared := range []bool{false, true} {
		if shared {
			// Runtime's other place, the temporary directory every user shares.
			set(t, "XDG_RUNTIME_DIR", nil)
			set(t, "TMPDIR", nil)
		}

		for name, directory := range directories(dirs.App{}) {
			if dir, err := directory(); err == nil {
				t.Errorf("%s of the zero App = %q, want an error", name, dir)
			}
		}
	}
}

// TestName: each directory has the application's name in it: at its end, or
// one component before for the cache on Windows and the logs off macOS,
// which are directories inside the data's and the state's.
//
//nolint:paralleltest // sets the process's environment
func TestName(t *testing.T) {
	root := t.TempDir()

	set(t, homeVariable(), &root)
	set(t, "APPDATA", &root)

	for _, name := range []string{"one", "another app"} {
		app, err := dirs.For(name)
		if err != nil {
			t.Fatal(err)
		}

		for what, directory := range directories(app) {
			dir, err := directory()
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}

			if !filepath.IsAbs(dir) {
				t.Errorf("%s of %q = %q, want an absolute path", what, name, dir)
			}

			if !strings.Contains(dir, string(filepath.Separator)+name) {
				t.Errorf("%s of %q = %q, want the name in it", what, name, dir)
			}
		}
	}
}
