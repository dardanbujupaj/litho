package filter

import "fmt"

// decodeRunLength implements the RunLengthDecode filter (ISO 32000-1, 7.4.5).
// It uses the PackBits compression scheme:
//   - A length byte n in 0–127 means copy the next (n+1) literal bytes.
//   - A length byte n in 129–255 means repeat the next byte (257-n) times.
//   - Byte 128 (0x80) is the EOD marker and terminates the stream.
//
// Two input bytes can ask for 128 output bytes, so the output grows 64 times
// faster than the input. It is bounded by limit, the stream budget: a run that
// would take the output past limit fails the stream with
// [ErrDecompressionBomb]. The whole of data is measured before the output is
// allocated, once and at its size, so a refused stream allocates none of it.
//
// Data that breaks off inside a run is refused whole: no byte is kept. Data
// that ends between runs without the EOD byte decodes whole. Data holding no
// run decodes to nil.
func decodeRunLength(data []byte, limit int64) ([]byte, error) {
	size, err := runLengthSize(data, limit)
	if err != nil || size == 0 {
		return nil, err
	}

	// Every run up to size is whole: runLengthSize checked it.
	out := make([]byte, size)
	for i, at := 0, 0; at < len(out); {
		n := int(data[i])
		i++

		if n < 128 {
			count := n + 1
			at += copy(out[at:], data[i:i+count])
			i += count
			continue
		}

		run := out[at : at+257-n]
		b := data[i]
		for j := range run {
			run[j] = b
		}
		i++
		at += len(run)
	}

	return out, nil
}

// runLengthSize returns the number of bytes data decodes to, or the error of
// its first run that breaks off or passes limit.
func runLengthSize(data []byte, limit int64) (int, error) {
	var size int64
	i := 0

scan:
	for i < len(data) {
		n := data[i]
		i++

		var count int
		switch {
		case n < 128:
			count = int(n) + 1
			if count > len(data)-i {
				return 0, fmt.Errorf("runlength decode: need %d literal bytes at offset %d but only %d remain", count, i, len(data)-i)
			}
			i += count

		case n > 128:
			if i >= len(data) {
				return 0, fmt.Errorf("runlength decode: missing repeat byte at offset %d", i)
			}
			count = 257 - int(n)
			i++

		default:
			// n == 128: EOD marker.
			break scan
		}

		size += int64(count)
		if size > limit {
			return 0, fmt.Errorf("RunLengthDecode output exceeds %d bytes: %w", limit, ErrDecompressionBomb)
		}
	}

	return int(size), nil // fits int: at most limit, a stream budget, whose ceiling is math.MaxInt
}
