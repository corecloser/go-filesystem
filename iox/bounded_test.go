package iox_test

// The bounded check: every sequence of up to three calls, over every small
// stream, buffer size and source (one that returns all it can, one that
// returns a byte at a time), held to the contract after every call. Sizes and
// offsets sit at and around the edges: empty, one, the buffer's size and past
// it, the stream's end and past it, before its start.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"testing"
	"testing/iotest"

	"go.farcloser.world/filesystem/iox"
)

var (
	errClose = errors.New("close failed")

	errSeekReachedSource = errors.New("a seek within the buffer reached the source")
)

func streamLengths() []int { return []int{0, 1, 2, 3, 5, 8} }

func bufferSizes() []int { return []int{1, 2, 3, 5} }

// chunks are how a source returns its bytes: all it can, a byte at a time, or
// all it can with io.EOF on the last of them.
func chunks() []int { return []int{0, 1, -1} }

// faults are where a source returns its error with data: never, at the start,
// one byte in, and three.
func faults() []int { return []int{-1, 0, 1, 3} }

func streamData(length int) []byte {
	data := make([]byte, length)
	for i := range data {
		data[i] = byte('a' + i)
	}

	return data
}

// readSeekerOps are the calls on a ReadSeeker: reads around the buffer's size,
// seeks around the stream's start and end, from every whence.
func readSeekerOps(bufferSize int) []op {
	var ops []op

	for _, size := range []int{0, 1, 2, bufferSize - 1, bufferSize, bufferSize + 1, 8} {
		if size >= 0 {
			ops = append(ops, op{size: size})
		}
	}

	for _, whence := range []int{io.SeekStart, io.SeekCurrent, io.SeekEnd} {
		for _, offset := range []int64{-2, -1, 0, 1, 2, 3, 8} {
			ops = append(ops, op{seek: true, offset: offset, whence: whence})
		}
	}

	return ops
}

// sequences calls visit with every sequence of up to depth ops.
func sequences(ops []op, depth int, visit func([]op)) {
	var walk func(prefix []op)

	walk = func(prefix []op) {
		visit(prefix)

		if len(prefix) < depth {
			for _, next := range ops {
				walk(append(slices.Clip(prefix), next))
			}
		}
	}

	walk(nil)
}

// runReadSeeker plays ops on a ReadSeeker over data, held to the contract.
func runReadSeeker(data []byte, bufferSize, chunk, fault int, ops []op) error {
	src := newSource(data, chunk)
	src.faultAt = fault
	wrapper := iox.NewReadSeekerWithSize(src, bufferSize)
	ref := &stream{data: data, source: src}
	buffered := 0  // bytes the wrapper holds that the stream has not yet given out
	known := false // whether a seek has told the wrapper where the source stands

	for i, call := range ops {
		if call.seek {
			seeks := src.seeks

			got, err := wrapper.Seek(call.offset, call.whence)
			if checkErr := ref.seek(call.offset, call.whence, got, err); checkErr != nil {
				return fmt.Errorf(
					"call %d, Seek(%d, %d) = %d, %s: %w",
					i,
					call.offset,
					call.whence,
					got,
					text(err),
					checkErr,
				)
			}

			// A small forward SeekCurrent within the buffered bytes keeps them;
			// any other seek empties the buffer, which a seek from an unknown
			// buffer may or may not have done.
			kind := noSeek

			switch {
			case err != nil:
			case buffered < 0:
				kind = seekUnsure
			case call.whence == io.SeekCurrent && call.offset >= 0 && int64(buffered) >= call.offset:
				kind = seekKept
				buffered -= int(call.offset)
			default:
				kind = seekMoved
				buffered = -1
			}

			if kind == seekUnsure {
				buffered = -1
			}

			// A seek within the buffer asks the source where it stands once;
			// after any seek has, it never does again.
			if kind == seekKept && known && src.seeks != seeks {
				return fmt.Errorf("call %d, Seek(%d, %d): %w", i, call.offset, call.whence, errSeekReachedSource)
			}

			known = err == nil && (known || src.seeks != seeks)

			ref.note(kind)

			continue
		}

		before := src.reads
		buf := make([]byte, call.size)
		n, err := wrapper.Read(buf)

		if checkErr := ref.read(call.size, n, buf, err); checkErr != nil {
			return fmt.Errorf("call %d, Read(%d) = %d, %s: %w", i, call.size, n, text(err), checkErr)
		}

		calls := src.reads - before
		if calls > 1 {
			return fmt.Errorf("%w: call %d, Read(%d) reached the source %d times", errBroken, i, call.size, calls)
		}

		if buffered > 0 && call.size > 0 && calls != 0 {
			return fmt.Errorf(
				"%w: call %d, Read(%d) reached the source with %d bytes buffered",
				errBroken,
				i,
				call.size,
				buffered,
			)
		}

		buffered = trackBuffer(buffered, calls, n, src.gave)

		ref.note(noSeek)
	}

	return nil
}

// text is an error as a failure message shows it, nil included.
func text(err error) string {
	if err == nil {
		return "no error"
	}

	return err.Error()
}

// trackBuffer follows how many bytes the wrapper holds: what the source gave
// it on the Read that reached the source, less what it handed back.
func trackBuffer(buffered, calls, n, gave int) int {
	switch {
	case calls == 1:
		return gave - n
	case buffered < 0:
		return -1
	default:
		return buffered - n
	}
}

func TestBoundedReadSeeker(t *testing.T) {
	t.Parallel()

	for _, length := range streamLengths() {
		for _, bufferSize := range bufferSizes() {
			for _, chunk := range chunks() {
				for _, fault := range faults() {
					data := streamData(length)

					sequences(readSeekerOps(bufferSize), 3, func(ops []op) {
						if err := runReadSeeker(data, bufferSize, chunk, fault, ops); err != nil {
							t.Fatalf(
								"stream %q, buffer %d, chunk %d, fault %d, %+v: %v",
								data,
								bufferSize,
								chunk,
								fault,
								ops,
								err,
							)
						}
					})
				}
			}
		}
	}
}

// TestClose: Close closes the source if, and only if, it is an io.Closer,
// once, and returns its error.
func TestClose(t *testing.T) {
	t.Parallel()

	closing := &closingSource{source: newSource(nil, 0), err: errClose}
	if err := iox.NewReadSeeker(closing).Close(); !errors.Is(err, errClose) || closing.closed != 1 {
		t.Fatalf("Close = %v, closed %d times; want its error, once", err, closing.closed)
	}

	if err := iox.NewReadSeeker(newSource(nil, 0)).Close(); err != nil {
		t.Fatalf("Close over a non-Closer = %v", err)
	}
}

// TestDefaultBufferSize: the default buffer is 4096 bytes, so a small first
// Read asks the source for 4096; a size that is not positive gives the same.
func TestDefaultBufferSize(t *testing.T) {
	t.Parallel()

	for name, wrap := range map[string]func(io.ReadSeeker) *iox.ReadSeeker{
		"NewReadSeeker":                iox.NewReadSeeker,
		"NewReadSeekerWithSize, zero":  func(s io.ReadSeeker) *iox.ReadSeeker { return iox.NewReadSeekerWithSize(s, 0) },
		"NewReadSeekerWithSize, below": func(s io.ReadSeeker) *iox.ReadSeeker { return iox.NewReadSeekerWithSize(s, -1) },
	} {
		src := newSource(streamData(8), 0)
		if _, err := wrap(src).Read(make([]byte, 1)); err != nil || src.asked != 4096 {
			t.Fatalf("%s: a first one-byte Read asked the source for %d bytes (%v), want 4096", name, src.asked, err)
		}
	}
}

// TestBufferSize: NewReadSeekerWithSize gives a buffer of size bytes at
// least, so a stream read a byte at a time reaches the source once for every
// size bytes, at most.
func TestBufferSize(t *testing.T) {
	t.Parallel()

	const fills = 4

	for _, size := range []int{2, 3, 5, 100, 4096, 10000} {
		data := streamData(fills * size)
		src := newSource(data, 0)
		wrapper := iox.NewReadSeekerWithSize(src, size)
		one := make([]byte, 1)

		for i, want := range data {
			if n, err := wrapper.Read(one); n != 1 || err != nil || one[0] != want {
				t.Fatalf("size %d: one-byte Read %d = %d, %q, %v; want %q", size, i, n, one[:n], err, want)
			}
		}

		if src.reads > fills {
			t.Fatalf(
				"size %d: %d one-byte Reads reached the source %d times, want %d at most",
				size,
				len(data),
				src.reads,
				fills,
			)
		}
	}
}

// edgeSeeks are the seeks, from every whence, to an offset at an end of
// int64, or near enough to it that a position or a count of buffered bytes
// takes it past.
func edgeSeeks() []op {
	var seeks []op

	for _, whence := range []int{io.SeekStart, io.SeekCurrent, io.SeekEnd} {
		for _, offset := range []int64{
			math.MinInt64, math.MinInt64 + 1, math.MinInt64 + 2, math.MinInt64 + 8,
			math.MaxInt64 - 8, math.MaxInt64 - 2, math.MaxInt64 - 1, math.MaxInt64,
		} {
			seeks = append(seeks, op{seek: true, offset: offset, whence: whence})
		}
	}

	return seeks
}

// TestSeekAtTheEdgesOfInt64: a Seek to an offset at an end of int64, with and
// without buffered bytes, does what the stream's own does, and the Reads and
// the Seek after it find the position it left.
func TestSeekAtTheEdgesOfInt64(t *testing.T) {
	t.Parallel()

	data := streamData(8)

	for _, bufferSize := range append(bufferSizes(), 4096) {
		for _, chunk := range chunks() {
			for _, before := range []int{0, 1, 2, 8} {
				for _, seek := range edgeSeeks() {
					ops := []op{
						{size: before},
						seek,
						{size: 1},
						{seek: true, offset: 1, whence: io.SeekCurrent},
						{size: 8},
					}

					if err := runReadSeeker(data, bufferSize, chunk, -1, ops); err != nil {
						t.Fatalf("buffer %d, chunk %d, %+v: %v", bufferSize, chunk, ops, err)
					}
				}
			}
		}
	}
}

// TestSeekPastInt64Fails: from two bytes in, with bytes buffered, a
// SeekCurrent to an offset no int64 holds fails, and the bytes read next are
// those that would have been without it. A backward one that the buffered
// bytes take below the least int64 reaches the source as a seek backward
// still.
func TestSeekPastInt64Fails(t *testing.T) {
	t.Parallel()

	data := streamData(8)

	for _, offset := range []int64{math.MaxInt64, math.MaxInt64 - 1, math.MinInt64} {
		src := newSource(data, 0)
		wrapper := iox.NewReadSeekerWithSize(src, 5)
		reference := bytes.NewReader(data)

		for _, reader := range []io.Reader{wrapper, reference} {
			if n, err := reader.Read(make([]byte, 2)); n != 2 || err != nil {
				t.Fatalf("a first Read of two bytes = %d, %v", n, err)
			}
		}

		if _, err := reference.Seek(offset, io.SeekCurrent); err == nil {
			t.Fatalf("Seek(%d, io.SeekCurrent) on the stream itself succeeded", offset)
		}

		if got, err := wrapper.Seek(offset, io.SeekCurrent); err == nil {
			t.Fatalf("Seek(%d, io.SeekCurrent) = %d, no error; want an error", offset, got)
		}

		if offset < 0 && src.sought >= 0 {
			t.Fatalf("Seek(%d, io.SeekCurrent) asked the source to seek by %d, forward", offset, src.sought)
		}

		got, want := make([]byte, 3), make([]byte, 3)

		n, err := io.ReadFull(wrapper, got)
		wantN, wantErr := io.ReadFull(reference, want)

		if n != wantN || !errors.Is(err, wantErr) || !bytes.Equal(got[:n], want[:wantN]) {
			t.Fatalf(
				"after the failed Seek(%d, io.SeekCurrent), the next bytes = %q, %s; want %q, %s",
				offset,
				got[:n],
				text(err),
				want[:wantN],
				text(wantErr),
			)
		}
	}
}

// TestIOTestConformance runs the standard library's own conformance check
// for readers and seekers, testing/iotest.TestReader, on every small stream
// and buffer size.
func TestIOTestConformance(t *testing.T) {
	t.Parallel()

	for _, length := range append(streamLengths(), 100) {
		for _, bufferSize := range append(bufferSizes(), 4096) {
			data := streamData(length)

			if err := iotest.TestReader(
				iox.NewReadSeekerWithSize(bytes.NewReader(data), bufferSize),
				data,
			); err != nil {
				t.Errorf("stream %d, buffer %d: %v", length, bufferSize, err)
			}
		}
	}
}
