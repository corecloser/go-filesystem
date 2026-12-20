//go:build windows

package filesystem_test

// On Windows a mode does not say who may open a file: the file's access list
// does. The contract, from WriteFile's docs:
//   - a file written with a mode that gives group and others nothing has a
//     list that takes nothing from its directory, of one entry: every right,
//     allowed to the user the process runs as;
//   - so has its temporary file, from before it holds any content;
//   - a file written with any other mode has the list a file os.WriteFile
//     writes in that directory has, whatever the file it replaces had.
//
// No test here opens a file as another account: what is checked is the list,
// not what the system makes of it.

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"go.farcloser.world/filesystem"
)

// everyRight is FILE_ALL_ACCESS.
const everyRight windows.ACCESS_MASK = 0x1F01FF

// entry is one entry of an access list: whether it allows, how it is
// inherited, the rights, and whose they are.
type entry struct {
	allows bool
	flags  uint8
	rights windows.ACCESS_MASK
	who    string
}

// access is who may open a file: whether its list takes nothing from the
// directory, the list as the system writes it, and its entries.
type access struct {
	protected bool
	text      string
	entries   []entry
}

func accessOf(t *testing.T, path string) access {
	t.Helper()

	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || descriptor == nil {
		t.Fatalf("%s: no security descriptor: %v", path, err)
	}

	control, _, err := descriptor.Control()
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	list, _, err := descriptor.DACL()
	if err != nil || list == nil {
		t.Fatalf("%s: no access list: %v", path, err)
	}

	found := access{protected: control&windows.SE_DACL_PROTECTED != 0, text: descriptor.String()}

	for index := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(list, index, &ace); err != nil || ace == nil {
			t.Fatalf("%s: entry %d: %v", path, index, err)
		}

		// An entry's SID starts where its SidStart is.
		who := (*windows.SID)(unsafe.Pointer(&ace.SidStart))

		found.entries = append(found.entries, entry{
			allows: ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE,
			flags:  ace.Header.AceFlags,
			rights: ace.Mask,
			who:    who.String(),
		})
	}

	return found
}

// me is the user the process runs as.
func me(t *testing.T) string {
	t.Helper()

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}

	return user.User.Sid.String()
}

// alone fails unless the file at path is the user's alone.
func alone(t *testing.T, what, path, user string) {
	t.Helper()

	found := accessOf(t, path)
	want := entry{allows: true, rights: everyRight, who: user}

	if !found.protected || len(found.entries) != 1 || found.entries[0] != want {
		t.Errorf("%s has the access list %s, want one that takes nothing from the directory and allows %s alone",
			what, found.text, user)
	}
}

func TestAPrivateModeIsTheUsersAlone(t *testing.T) {
	t.Parallel()

	user := me(t)
	secret := []byte("a secret")

	for _, perm := range []os.FileMode{0o600, 0o400, 0o700, 0} {
		for _, from := range []string{"missing", "a file of the directory's"} {
			dir := t.TempDir()
			path := filepath.Join(dir, "target")
			what := from + ", " + perm.String()

			if from != "missing" {
				if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			listed := entries(dir)

			pending, err := filesystem.Create(path, perm)
			if err != nil {
				t.Fatalf("%s: Create: %v", what, err)
			}

			temporary := only(t, dir, listed)

			// Windows cannot remove a read-only file: give it back write
			// before the temporary directory goes.
			t.Cleanup(func() { _ = os.Chmod(temporary, 0o644); _ = os.Chmod(path, 0o644) })

			alone(t, what+": the temporary file, still empty,", temporary, user)

			if _, err = pending.Write(secret); err != nil {
				t.Fatalf("%s: Write: %v", what, err)
			}

			if err = pending.Commit(); err != nil {
				t.Fatalf("%s: Commit: %v", what, err)
			}

			alone(t, what+": the file committed", path, user)

			want := snapshot{kind: "file", data: secret, mode: expectedMode(perm)}
			if after := take(path); !after.equal(want) {
				t.Errorf("%s: the file is a %s of %d bytes, mode %v", what, after.kind, len(after.data), after.mode)
			}

			// Windows does not replace a read-only file.
			if err = os.Chmod(path, 0o644); err != nil {
				t.Fatalf("%s: %v", what, err)
			}

			if err = filesystem.WriteFile(path, secret, perm); err != nil {
				t.Fatalf("%s: WriteFile: %v", what, err)
			}

			alone(t, what+": the file WriteFile wrote", path, user)
		}
	}
}

func TestAnyOtherModeIsTheDirectorys(t *testing.T) {
	t.Parallel()

	for _, perm := range []os.FileMode{0o644, 0o640, 0o604, 0o666, 0o444, 0o755} {
		dir := t.TempDir()
		path, reference := filepath.Join(dir, "target"), filepath.Join(dir, "reference")

		if err := os.WriteFile(reference, nil, 0o644); err != nil {
			t.Fatal(err)
		}

		want := accessOf(t, reference)
		if want.protected {
			t.Fatalf("a file os wrote has the access list %s, which takes nothing from its directory", want.text)
		}

		// Over a private file: the name holds a new file after every write.
		if err := filesystem.WriteFile(path, []byte("a secret"), 0o600); err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

		data := []byte("for whoever the directory lets in")
		if err := filesystem.WriteFile(path, data, perm); err != nil {
			t.Fatalf("%v: WriteFile: %v", perm, err)
		}

		if found := accessOf(t, path); found.protected || found.text != want.text {
			t.Errorf("%v: the file has the access list %s, want the directory's, %s", perm, found.text, want.text)
		}

		if read, err := os.ReadFile(path); err != nil || !bytes.Equal(read, data) {
			t.Errorf("%v: the file holds %q, %v", perm, read, err)
		}
	}
}
