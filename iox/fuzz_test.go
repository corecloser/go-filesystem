package iox_test

// The fuzz targets play arbitrary streams and call sequences, past the bounded
// check's sizes, held to the same contract.

import (
	"io"
	"testing"
)

// decode turns script into calls, three bytes each: what (a read, or a seek
// from one of the three whences), a size or offset, and its sign.
func decode(script []byte) []op {
	var ops []op

	for len(script) >= 3 {
		kind, amount, sign := script[0]%4, int64(script[1]), script[2]%2
		script = script[3:]

		if kind == 0 {
			ops = append(ops, op{size: int(amount)})

			continue
		}

		if sign == 1 {
			amount = -amount
		}

		ops = append(
			ops,
			op{seek: true, offset: amount, whence: []int{io.SeekStart, io.SeekCurrent, io.SeekEnd}[kind-1]},
		)
	}

	return ops
}

func FuzzReadSeeker(f *testing.F) {
	f.Add([]byte("abcdefgh"), byte(2), byte(0), byte(0), []byte{0, 1, 0, 1, 2, 1, 0, 1, 0})
	f.Add([]byte(""), byte(1), byte(1), byte(0), []byte{1, 1, 0, 0, 1, 0})
	f.Add([]byte("abc"), byte(4), byte(0), byte(2), []byte{0, 1, 0, 2, 1, 0, 0, 2, 0, 3, 0, 1})

	f.Fuzz(func(t *testing.T, data []byte, bufferSize, chunk, fault byte, script []byte) {
		faultAt := int(fault) - 1 // 0 for none

		if err := runReadSeeker(data, int(bufferSize%16)+1, int(chunk%4)-1, faultAt, decode(script)); err != nil {
			t.Fatalf(
				"stream %q, buffer %d, chunk %d, fault %d: %v",
				data,
				bufferSize%16+1,
				int(chunk%4)-1,
				faultAt,
				err,
			)
		}
	})
}
