package pathcheck_test

// The fuzz targets hold the package to the same contract as the bounded check,
// past its alphabet: CI's fuzz job mutates bytes freely. A class they find
// belongs in the alphabet. FuzzNativeNamesAreCreatable alone checks against
// the host itself.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"go.farcloser.world/filesystem/pathcheck"
)

func FuzzValidateComponent(f *testing.F) {
	for _, seed := range slices.Concat(atoms(), deviceAtoms(), runAtoms()) {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, name string) {
		for _, c := range contracts() {
			checkComponent(t, c, name)
		}
	})
}

func FuzzValidate(f *testing.F) {
	for _, prefix := range pathPrefixes() {
		f.Add(prefix + `a\b`)
		f.Add(prefix + "a/b")
	}

	f.Fuzz(func(t *testing.T, path string) {
		for _, c := range contracts() {
			checkPath(t, c, path)
		}
	})
}

func FuzzValidateSocket(f *testing.F) {
	for _, length := range []int{0, 103, 104, 107, 108} {
		f.Add(strings.Repeat("x", length))
	}

	f.Fuzz(func(t *testing.T, path string) {
		for _, c := range contracts() {
			checkSocket(t, c, path)
		}
	})
}

// FuzzNativeNamesAreCreatable checks the contract against the host: a name the
// running platform accepts can be created, in an empty directory, as a regular
// file the directory then lists under exactly that name. A host that refuses
// the name, alters it (a dropped trailing character, another Unicode form), or
// opens a device instead fails it. The converse does not hold: pathcheck is
// stricter than a filesystem on purpose.
func FuzzNativeNamesAreCreatable(f *testing.F) {
	for _, seed := range slices.Concat(atoms(), deviceAtoms(), runAtoms()) {
		f.Add(seed)
		f.Add("a" + seed)
	}

	f.Fuzz(func(t *testing.T, name string) {
		if pathcheck.Native().ValidateComponent(name) == nil {
			create(t, t.TempDir(), name)
		}
	})
}

// TestNativeTakesItsLongestRuns: the host creates the longest run pathcheck
// accepts of every combining mark, after the character whose decomposition
// leaves a run the least room, and alone.
func TestNativeTakesItsLongestRuns(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for mark := rune(0); mark <= unicode.MaxRune; mark++ {
		if !unicode.Is(unicode.M, mark) {
			continue
		}

		for count := 64; count > 0; count-- {
			run := strings.Repeat(string(mark), count)
			if pathcheck.Native().ValidateComponent("\u1f82"+run) != nil {
				continue
			}

			for _, name := range []string{run, "\u1f82" + run} {
				create(t, dir, name)

				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					t.Fatalf("removing %q: %v", name, err)
				}
			}

			break
		}
	}
}

// TestNativeTakesItsLongestNames: the host counts a name's length as
// pathcheck does. It creates the longest name pathcheck accepts of characters
// of one, two, three and four bytes, a letter filling what a wider one leaves,
// and refuses that name one letter longer. None of these characters has a
// decomposition, which a filesystem that normalizes names counts instead.
func TestNativeTakesItsLongestNames(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, wide := range []string{"a", "ø", "あ", "😀"} {
		name := ""

		for _, char := range []string{wide, "a"} {
			for pathcheck.Native().ValidateComponent(name+char) == nil {
				name += char
			}
		}

		create(t, dir, name)

		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatalf("removing %q: %v", name, err)
		}

		file, err := os.OpenFile(filepath.Join(dir, name+"a"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()

			t.Fatalf("the host creates a name one letter longer than the longest pathcheck accepts of %q, %d bytes",
				wide, len(name))
		}
	}
}

// create makes name in dir, an empty directory, as a regular file the
// directory then lists under exactly that name.
func create(t *testing.T, dir, name string) {
	t.Helper()

	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("pathcheck accepts %q, but the host cannot create it: %v", name, err)
	}

	if err = file.Close(); err != nil {
		t.Fatalf("closing %q: %v", name, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("listing the directory holding %q: %v", name, err)
	}

	if len(entries) != 1 || entries[0].Name() != name || !entries[0].Type().IsRegular() {
		t.Fatalf("pathcheck accepts %q, but the host made %v of it", name, entries)
	}
}
