//go:build windows

package filesystem

// syncDir flushes nothing: FlushFileBuffers asks for write access, and a
// directory opens without it.
func syncDir(_ string) error {
	return nil
}
