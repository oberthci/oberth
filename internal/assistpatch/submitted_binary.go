package assistpatch

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Check expanded binary sizes before Git allocates or applies their contents.
// Git still validates object IDs, checksums and the complete patch syntax.
func submittedBinaryBounds(patch string) error {
	if !strings.Contains(patch, "\nGIT binary patch\n") {
		return nil
	}
	lines := strings.Split(patch, "\n")
	header, path := "", ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "diff --git ") {
			header, path = line, ""
		}
		if line == "GIT binary patch" {
			var err error
			path, err = binaryPath(header)
			if err != nil {
				return err
			}
		}
		if path == "" || !strings.HasPrefix(line, "literal ") && !strings.HasPrefix(line, "delta ") {
			continue
		}
		consumed, err := submittedBinaryRecord(lines[i:], path)
		if err != nil {
			return err
		}
		i += consumed
	}
	return nil
}

func submittedBinaryRecord(lines []string, path string) (int, error) {
	kind, size, _ := strings.Cut(lines[0], " ")
	n, err := strconv.ParseInt(size, 10, 64)
	if err != nil || n < 0 {
		return 0, Refuse("invalid source patch")
	}
	if kind == "literal" {
		if err := fileBounds(path, n); err != nil {
			return 0, err
		}
	}
	var compressed bytes.Buffer
	i := 1
	for ; i < len(lines) && lines[i] != ""; i++ {
		b, err := decodeBinaryLine(lines[i])
		if err != nil {
			return 0, err
		}
		_, _ = compressed.Write(b)
	}
	return i, checkBinaryRecord(compressed.Bytes(), path, kind, n)
}

func binaryPath(header string) (string, error) {
	raw := strings.TrimPrefix(header, "diff --git ")
	half := len(raw) / 2
	if len(raw)%2 != 1 || half == 0 || raw[half] != ' ' {
		return "", Refuse("invalid source patch")
	}
	a, b := raw[:half], raw[half+1:]
	if strings.HasPrefix(a, "\"") {
		var err error
		a, err = strconv.Unquote(a)
		if err != nil {
			return "", Refuse("invalid source patch")
		}
		b, err = strconv.Unquote(b)
		if err != nil {
			return "", Refuse("invalid source patch")
		}
	}
	if !strings.HasPrefix(a, "a/") || b != "b/"+a[2:] {
		return "", Refuse("patch path outside source")
	}
	return a[2:], submittedPath(a[2:])
}

func decodeBinaryLine(line string) ([]byte, error) {
	if len(line) == 0 {
		return nil, Refuse("invalid source patch")
	}
	var n int
	switch {
	case line[0] >= 'A' && line[0] <= 'Z':
		n = int(line[0]-'A') + 1
	case line[0] >= 'a' && line[0] <= 'z':
		n = int(line[0]-'a') + 27
	default:
		return nil, Refuse("invalid source patch")
	}
	if n < 1 || n > 52 || len(line) != 1+5*((n+3)/4) {
		return nil, Refuse("invalid source patch")
	}
	out := make([]byte, 0, 52)
	for i := 1; i < len(line); i += 5 {
		word, err := decodeBinaryWord(line[i : i+5])
		if err != nil {
			return nil, err
		}
		out = append(out, byte(word>>24), byte(word>>16), byte(word>>8), byte(word))
	}
	return out[:n], nil
}

func checkBinaryRecord(compressed []byte, path, kind string, size int64) error {
	z, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return Refuse("invalid source patch")
	}
	defer z.Close()
	if kind == "literal" {
		n, err := io.Copy(io.Discard, io.LimitReader(z, MaxFile+1))
		if err != nil || n != size {
			return Refuse("invalid source patch")
		}
		return nil
	}
	// A delta's declared length counts instructions, not its resulting file.
	// Read those instructions without retaining or expanding either file body.
	limited := &io.LimitedReader{R: z, N: size}
	r := bufio.NewReader(limited)
	if err := checkBinaryDelta(r, path); err != nil {
		return err
	}
	if limited.N != 0 {
		return Refuse("invalid source patch")
	}
	var tail [1]byte
	if n, err := z.Read(tail[:]); n != 0 || !errors.Is(err, io.EOF) {
		return Refuse("invalid source patch")
	}
	return nil
}

func checkBinaryDelta(r *bufio.Reader, path string) error {
	source, target, err := binaryDeltaSizes(r, path)
	if err != nil {
		return err
	}
	var produced uint64
	for {
		op, err := r.ReadByte()
		if errors.Is(err, io.EOF) && produced == target {
			return nil
		}
		if err != nil || op == 0 {
			return Refuse("invalid source patch")
		}
		n := uint64(op)
		if op&128 == 0 {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return Refuse("invalid source patch")
			}
		} else {
			n, err = binaryCopy(r, op, source)
			if err != nil {
				return err
			}
		}
		produced += n
		if produced > target {
			return Refuse("invalid source patch")
		}
	}
}

func binaryCopy(r *bufio.Reader, op byte, source uint64) (uint64, error) {
	var offset, n uint64
	for bit := 0; bit < 7; bit++ {
		if op&(1<<bit) == 0 {
			continue
		}
		b, err := r.ReadByte()
		if err != nil {
			return 0, Refuse("invalid source patch")
		}
		if bit < 4 {
			offset |= uint64(b) << (8 * bit)
		} else {
			n |= uint64(b) << (8 * (bit - 4))
		}
	}
	if n == 0 {
		n = 65536
	}
	if offset+n > source {
		return 0, Refuse("invalid source patch")
	}
	return n, nil
}

func binaryDeltaSizes(r *bufio.Reader, path string) (uint64, uint64, error) {
	source, err := binary.ReadUvarint(r)
	if err != nil || source > 1<<63-1 {
		return 0, 0, Refuse("invalid source patch")
	}
	if err := fileBounds(path, int64(source)); err != nil {
		return 0, 0, err
	}
	target, err := binary.ReadUvarint(r)
	if err != nil || target > 1<<63-1 {
		return 0, 0, Refuse("invalid source patch")
	}
	if err := fileBounds(path, int64(target)); err != nil {
		return 0, 0, err
	}
	return source, target, nil
}

func decodeBinaryWord(encoded string) (uint32, error) {
	var word uint64
	for _, c := range []byte(encoded) {
		digit := strings.IndexByte(gitBase85, c)
		if digit < 0 {
			return 0, Refuse("invalid source patch")
		}
		word = word*85 + uint64(digit)
	}
	if word > 1<<32-1 {
		return 0, Refuse("invalid source patch")
	}
	return uint32(word), nil
}
