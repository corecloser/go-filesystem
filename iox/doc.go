// Package iox holds a buffered io.ReadSeeker, which bufio does not have.
//
// A decoder reads a few bytes at a time, a header, a sample, a code, and
// skips ahead by small steps. On a file each of those is a system call.
// [ReadSeeker] reads the source a buffer at a time, serves the small reads
// from it, and keeps it across a small forward seek, so that thousands of
// calls on the source become a handful.
//
// A reader that never seeks is bufio.Reader's job, and a writer bufio.Writer's.
package iox
