package pathcheck_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.farcloser.world/filesystem/pathcheck"
)

// TestPackageFunctionsUseNative checks that the package-level functions, which
// consumers call, answer as the running platform does, error identity
// included. The platform rules themselves are the bounded check's and the fuzz
// targets' to hold.
func TestPackageFunctionsUseNative(t *testing.T) {
	t.Parallel()

	native := pathcheck.Native()

	for _, input := range []string{
		"name", ".", "..", "", "a:b", "nul", "a\\b", "/a/b", "/a/../b", `C:\a\b`, strings.Repeat("x", 108),
	} {
		for name, pair := range map[string][2]error{
			"ValidateComponent": {pathcheck.ValidateComponent(input), native.ValidateComponent(input)},
			"Validate":          {pathcheck.Validate(input), native.Validate(input)},
			"ValidateSocket":    {pathcheck.ValidateSocket(input), native.ValidateSocket(input)},
		} {
			got, want := pair[0], pair[1]
			if (got == nil) != (want == nil) {
				t.Errorf("%s(%q) = %v, the native platform's = %v", name, input, got, want)
			}

			if got != nil && !errors.Is(got, pathcheck.ErrInvalidPath) {
				t.Errorf("%s(%q) = %v, want ErrInvalidPath", name, input, got)
			}
		}
	}
}

func TestValidateSocket_ErrorMessageContainsDetails(t *testing.T) {
	t.Parallel()

	// Create a path that's definitely too long
	longPath := strings.Repeat("a", 200)

	err := pathcheck.ValidateSocket(longPath)
	if err == nil {
		t.Fatal("expected error for long path")
	}

	errMsg := err.Error()

	// Error should contain useful debugging info
	if !strings.Contains(errMsg, runtime.GOOS) {
		t.Errorf("error message should contain OS name, got: %s", errMsg)
	}

	if !strings.Contains(errMsg, "200") {
		t.Errorf("error message should contain actual length (200), got: %s", errMsg)
	}
}

func TestValidateRelativePathInAbsoluteForm(t *testing.T) {
	t.Parallel()

	for _, typed := range []string{"./Dockerfile", "../sibling/Dockerfile", "dir/./file"} {
		t.Run(typed, func(t *testing.T) {
			t.Parallel()

			native := filepath.FromSlash(typed)

			if err := pathcheck.Validate(native); !errors.Is(err, pathcheck.ErrInvalidPath) {
				t.Errorf(
					"Validate(%q) = %v, want ErrInvalidPath: a relative component is refused as typed",
					native,
					err,
				)
			}

			abs, err := filepath.Abs(native)
			if err != nil {
				t.Fatal(err)
			}

			if err = pathcheck.Validate(abs); err != nil {
				t.Errorf("Validate(%q), the absolute form of %q: %v", abs, typed, err)
			}
		})
	}
}

// TestEmptyPathIsNoPath: the empty string names nothing on any platform, and
// Validate refuses it as ValidateComponent refuses the empty name. A root,
// which has no component either, is a path.
func TestEmptyPathIsNoPath(t *testing.T) {
	t.Parallel()

	for _, c := range contracts() {
		err := c.platform.Validate("")
		if !errors.Is(err, pathcheck.ErrInvalidPath) {
			t.Fatalf(`%s: Validate("") = %v, want ErrInvalidPath`, c.name, err)
		}

		if want := c.platform.ValidateComponent(""); fmt.Sprint(err) != fmt.Sprint(want) {
			t.Errorf(`%s: Validate("") = %v, want the empty name's error: %v`, c.name, err, want)
		}

		if err = c.platform.Validate("/"); err != nil {
			t.Errorf(`%s: Validate("/") = %v, want the root accepted`, c.name, err)
		}
	}

	if err := pathcheck.Validate(""); !errors.Is(err, pathcheck.ErrInvalidPath) {
		t.Errorf(`Validate("") = %v, want ErrInvalidPath`, err)
	}
}
