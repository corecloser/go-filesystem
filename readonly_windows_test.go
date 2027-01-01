//go:build windows

package filesystem_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"go.farcloser.world/filesystem"
)

// TestAReadOnlyFileIsNotReplaced: on Windows a file that is read-only is not
// replaced, by WriteFile or by Publish. The rename is refused, as os.Rename
// over it is, and the name keeps the old file.
func TestAReadOnlyFileIsNotReplaced(t *testing.T) {
	t.Parallel()

	for name, replace := range map[string]func(dir, held string) error{
		"WriteFile": func(_, held string) error { return filesystem.WriteFile(held, []byte("new"), 0o600) },
		"Publish": func(dir, held string) error {
			source := filepath.Join(dir, "source")
			if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
				return err
			}

			return filesystem.Publish(source, held)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			held := filepath.Join(dir, "held")

			if err := os.WriteFile(held, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}

			if err := os.Chmod(held, 0o400); err != nil {
				t.Fatal(err)
			}

			// A read-only file is not removed either, and the directory is.
			t.Cleanup(func() { _ = os.Chmod(held, 0o600) })

			if err := replace(dir, held); !errors.Is(err, os.ErrPermission) {
				t.Errorf("over a read-only file: %v, want a refusal that is os.ErrPermission", err)
			}

			if content, err := os.ReadFile(held); err != nil || string(content) != "old" {
				t.Errorf("the name holds %q, %v; want the old file", content, err)
			}
		})
	}
}
