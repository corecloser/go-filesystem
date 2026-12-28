package iox

import (
	"io"
	"math"
)

// ReadSeeker wraps an io.ReadSeeker with buffered reading. Seeks invalidate
// the buffer except for small forward SeekCurrent operations that fall within
// the buffered data, which reach the source at most once, to learn where it
// stands. If the underlying reader implements io.Closer, Close will close it.
type ReadSeeker struct {
	buf    []byte
	off    int   // read offset within buf
	end    int   // valid data end within buf
	err    error // the source's error, held until the bytes it came with are read
	pos    int64 // the source's offset, once a seek has told it
	known  bool
	source io.ReadSeeker
}

// defaultBufferSize is the buffer NewReadSeeker gives.
const defaultBufferSize = 4096

// NewReadSeeker returns a new ReadSeeker with the default buffer size (4096 bytes).
func NewReadSeeker(source io.ReadSeeker) *ReadSeeker {
	return NewReadSeekerWithSize(source, defaultBufferSize)
}

// NewReadSeekerWithSize returns a new ReadSeeker with a buffer of at least size bytes.
func NewReadSeekerWithSize(source io.ReadSeeker, size int) *ReadSeeker {
	if size <= 0 {
		size = defaultBufferSize
	}

	return &ReadSeeker{
		buf:    make([]byte, size),
		source: source,
	}
}

// Read reads up to len(dest) bytes into dest. Small reads are served from the buffer.
// Reads larger than the buffer bypass it and read directly from the underlying source.
//
//nolint:wrapcheck // I/O wrapper must return unwrapped errors (io.EOF, etc.)
func (rs *ReadSeeker) Read(dest []byte) (int, error) {
	if len(dest) == 0 {
		return 0, nil
	}

	// Serve from buffer if data is available.
	if rs.off < rs.end {
		n := copy(dest, rs.buf[rs.off:rs.end])
		rs.off += n

		return n, nil
	}

	if err := rs.err; err != nil {
		rs.err = nil

		return 0, err
	}

	// Large reads bypass the buffer entirely.
	if len(dest) >= len(rs.buf) {
		n, err := rs.source.Read(dest)
		rs.pos += int64(n)

		return n, err
	}

	// Refill the buffer. Deliver data first; an error that came with it is held
	// for the Read after the buffer empties, as bufio.Reader does.
	n, err := rs.source.Read(rs.buf)
	rs.pos += int64(n)

	if n > 0 {
		rs.end = n
		rs.off = copy(dest, rs.buf[:rs.end])
		rs.err = err

		return rs.off, nil
	}

	return 0, err
}

// Seek sets the offset for the next Read. For io.SeekCurrent with a small
// forward offset within the buffered bytes, the seek is satisfied in the
// buffer: the source is asked where it stands the first time, and the offset
// is tracked from there. All other seeks invalidate the buffer and delegate
// to the underlying source.
//
//nolint:wrapcheck // I/O wrapper must return unwrapped errors
func (rs *ReadSeeker) Seek(offset int64, whence int) (int64, error) {
	// The source is ahead of the logical position by the unread buffered bytes.
	if whence == io.SeekCurrent {
		unread := int64(rs.end - rs.off)

		// Compared, not added to rs.off: the sum wraps for an offset near
		// the largest int64.
		if offset >= 0 && offset <= unread {
			if !rs.known {
				pos, err := rs.source.Seek(0, io.SeekCurrent)
				if err != nil {
					return 0, err
				}

				rs.pos, rs.known = pos, true
			}

			rs.off += int(offset)

			return rs.pos - int64(rs.end-rs.off), nil
		}

		// The difference stops at the least int64, where it would wrap into
		// a seek forward: from there the source, wherever it stands, is
		// asked for an offset before its start, and refuses it.
		offset = max(offset, math.MinInt64+unread) - unread
	}

	// The buffer goes only once the source has moved: a failed seek leaves
	// the position, buffered bytes included, where it was. Where the source
	// stands after a failure is its business, so it is asked again next time.
	pos, err := rs.source.Seek(offset, whence)
	if err != nil {
		rs.known = false

		return 0, err
	}

	rs.pos, rs.known = pos, true
	rs.off = 0
	rs.end = 0
	rs.err = nil

	return pos, nil
}

// Close closes the underlying reader if it implements io.Closer.
//
//nolint:wrapcheck // passthrough to underlying closer
func (rs *ReadSeeker) Close() error {
	if closer, ok := rs.source.(io.Closer); ok {
		return closer.Close()
	}

	return nil
}
