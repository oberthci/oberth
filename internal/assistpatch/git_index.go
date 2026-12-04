package assistpatch

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

// gitIndexDigest follows gitformat-index (v2-v4). Stat fields, path encoding
// and cache extensions are not semantic; unknown mandatory formats fail closed.
func gitIndexDigest(data []byte) (string, error) {
	size, err := gitIndexHashSize(data)
	if err != nil {
		return "", err
	}
	data = data[:len(data)-size]
	version, count := binary.BigEndian.Uint32(data[4:8]), binary.BigEndian.Uint32(data[8:12])
	if version < 2 || version > 4 || count > MaxInventory {
		return "", Refuse(GitMetadataReason)
	}
	h, previous := sha256.New(), ""
	data = data[12:]
	for range count {
		entry, name, rest, err := gitIndexEntry(data, version, size, previous)
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%q:%x\n", name, entry)
		previous, data = name, rest
	}
	for len(data) > 0 {
		extension, rest, err := gitIndexExtension(data)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(extension)
		data = rest
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func gitIndexHashSize(data []byte) (int, error) {
	if len(data) >= 12+sha1.Size && string(data[:4]) == "DIRC" {
		sum := sha1.Sum(data[:len(data)-sha1.Size])
		if bytes.Equal(sum[:], data[len(data)-sha1.Size:]) {
			return sha1.Size, nil
		}
		if len(data) >= 12+sha256.Size {
			sum := sha256.Sum256(data[:len(data)-sha256.Size])
			if bytes.Equal(sum[:], data[len(data)-sha256.Size:]) {
				return sha256.Size, nil
			}
		}
	}
	return 0, Refuse(GitMetadataReason)
}

func gitIndexExtension(data []byte) ([]byte, []byte, error) {
	if len(data) < 8 || uint64(binary.BigEndian.Uint32(data[4:8])) > uint64(len(data)-8) {
		return nil, nil, Refuse(GitMetadataReason)
	}
	n := 8 + int(binary.BigEndian.Uint32(data[4:8]))
	switch string(data[:4]) {
	case "TREE", "UNTR", "FSMN", "REUC", "EOIE", "IEOT":
		return nil, data[n:], nil
	case "link", "sdir":
		return nil, nil, Refuse(GitMetadataReason)
	}
	if data[0] < 'A' || data[0] > 'Z' {
		return nil, nil, Refuse(GitMetadataReason)
	}
	return data[:n], data[n:], nil
}

func gitIndexEntry(data []byte, version uint32, size int, previous string) ([]byte, string, []byte, error) {
	fail := func() ([]byte, string, []byte, error) { return nil, "", nil, Refuse(GitMetadataReason) }
	pos := 40 + size + 2
	if len(data) < pos {
		return fail()
	}
	flags, extended := binary.BigEndian.Uint16(data[pos-2:pos]), uint16(0)
	if flags&0x4000 != 0 {
		if version == 2 || len(data) < pos+2 {
			return fail()
		}
		extended = binary.BigEndian.Uint16(data[pos : pos+2])
		pos += 2
		if extended & ^uint16(0x6000) != 0 {
			return fail()
		}
	}
	name, consumed, err := gitIndexPath(data[pos:], previous, version == 4)
	if err != nil {
		return fail()
	}
	pos += consumed
	if version != 4 {
		pos = (pos + 7) & ^7
	}
	if pos > len(data) {
		return fail()
	}
	semantic := append([]byte{}, data[24:28]...)
	semantic = append(semantic, data[40:40+size]...)
	semantic = binary.BigEndian.AppendUint16(semantic, flags&0xb000)
	semantic = binary.BigEndian.AppendUint16(semantic, extended)
	return semantic, name, data[pos:], nil
}

func gitIndexPath(data []byte, previous string, compressed bool) (string, int, error) {
	strip, pos := 0, 0
	if compressed {
		for {
			if pos >= len(data) {
				return "", 0, Refuse(GitMetadataReason)
			}
			c := data[pos]
			pos++
			strip = strip<<7 | int(c&127)
			if strip > len(previous) {
				return "", 0, Refuse(GitMetadataReason)
			}
			if c&128 == 0 {
				break
			}
			strip++
		}
	} else {
		previous = ""
	}
	end := bytes.IndexByte(data[pos:], 0)
	if end < 0 {
		return "", 0, Refuse(GitMetadataReason)
	}
	name := previous[:len(previous)-strip] + string(data[pos:pos+end])
	if name == "" {
		return "", 0, Refuse(GitMetadataReason)
	}
	return name, pos + end + 1, nil
}
