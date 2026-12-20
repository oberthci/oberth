package assistpatch

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1" // Git object IDs identify patch preimages, not authentication.
	"crypto/sha256"
	"fmt"
	"strings"
)

const gitBase85 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz!#$%&()*+-;<=>?@^_`{|}~"

func binaryChange(a, b File) bool {
	return (!text(a.Data) || !text(b.Data)) && !bytes.Equal(a.Data, b.Data)
}

func binaryDiff(out *patchBuffer, a, b File, wide bool) {
	fmt.Fprintf(out, "index %s..%s\nGIT binary patch\n", binaryBlobID(a, wide), binaryBlobID(b, wide))
	binaryLiteral(out, b.Data)
	binaryLiteral(out, a.Data)
}

func binaryBlobID(f File, wide bool) string {
	h := sha1.New()
	if wide {
		h = sha256.New()
	}
	if f.Deleted {
		return strings.Repeat("0", h.Size()*2)
	}
	_, _ = fmt.Fprintf(h, "blob %d%c", len(f.Data), 0)
	_, _ = h.Write(f.Data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func binaryLiteral(out *patchBuffer, data []byte) {
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	_, _ = z.Write(data)
	_ = z.Close()
	fmt.Fprintf(out, "literal %d\n", len(data))
	for b := compressed.Bytes(); len(b) > 0; {
		n := min(52, len(b))
		prefix := byte('A' + n - 1)
		if n > 26 {
			prefix = byte('a' + n - 27)
		}
		_ = out.WriteByte(prefix)
		for i := 0; i < n; i += 4 {
			var word uint32
			for j := 0; j < 4; j++ {
				word <<= 8
				if i+j < n {
					word |= uint32(b[i+j])
				}
			}
			var encoded [5]byte
			for j := 4; j >= 0; j-- {
				encoded[j] = gitBase85[word%85]
				word /= 85
			}
			_, _ = out.Write(encoded[:])
		}
		_ = out.WriteByte('\n')
		b = b[n:]
	}
	_ = out.WriteByte('\n')
}
