package store

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// Covers: REQ-C7-021
func TestSchemaNumberPinsBaselineLayout(t *testing.T) {
	t.Parallel()
	// A changed baseline requires a new version entry, preserving each pinned layout.
	layouts := map[int]string{
		23: "7266ddce5cc3405d0af228f03d6c3b5551ea871d72089ea6dc7844e60045d608",
		22: "7266ddce5cc3405d0af228f03d6c3b5551ea871d72089ea6dc7844e60045d608",
		21: "1bec16ea53e75a7d05a3a51b4db45233e1f26fba3d2a57bd9f764feea2aa0048",
		20: "b7ef2143ff009f18443ad6111177b945f1882d020a6c20b85687f9f627e68d11",
		19: "48ca4ead9758c199407777ba71d044240e1dc18a41f80d18d7e47f2602657822",
		18: "7a9ea50453054e7bec4fad7b90fd64b956cd3e732ce86097a77ce8c26ac3bb14",
		17: "8b2d9e0adf7b4b5934c0957d4838020d003268616f850096a211bd5ace0e6c4e",
		16: "15fd310df8bd758edd25148e0a50ad49c69ade94dac6a4bfcecb62e96ae78fc4",
		15: "fe2f387d546b44b4df28fe7fee78b0c4d8e03285bef68acd4635296a4ef4a27a",
		14: "78b8822062df13a3249ee5b47cfd11459d4cdda845dfb62fbce5bf5fafc53a2c",
		13: "d89bb7eb2d01b6aba3a059012ed2d97ac851001d15a4a0268a0248d976834856",
		12: "d89bb7eb2d01b6aba3a059012ed2d97ac851001d15a4a0268a0248d976834856",
		11: "a6024b8a98ba91cb67ef99c1b7719bdbfcdbf8a304201ceb40250321d87ab18d",
		10: "768bbacf2884f0a1afe7ce70a0aea5bc18c688b6d29b2cc7fcf2d8f2f2d23691",
		9:  "e0cf1fb975ba46c262ba93db5f762a6be3365a0dc4f3342036318693875848ce",
		8:  "f76424b33536516a45cfe413e14e9588fc6be8052724efada760086aab11f03e",
		7:  "c71371c593204f11441b9abf6f8fff75d3f9c87c41228d903f2abb5db10c9857",
		6:  "2b60a816b2be80901757d902b06fc7e6e9aa9b513328fd67c4e2347481acc8e4",
		5:  "a181c1bbcb6822bfde71da3298e68aea1645823e1b35a36e2b7f7b4129d7615a",
	}
	for number, definition := range map[int]string{6: baseline6, 7: baseline7, 8: baseline8, 9: baseline9, 10: baseline10, 11: baseline11, 12: baseline12, 13: baseline13, 14: baseline14, 15: baseline15, 16: baseline16, 17: baseline17, 18: baseline18, 19: baseline19, 20: baseline20, 21: baseline21, 22: baseline22, Schema: baseline} {
		want, ok := layouts[number]
		if !ok {
			t.Fatalf("schema %d has no pinned baseline digest", number)
		}
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(definition)))
		if got != want {
			t.Fatalf("baseline changed without a schema bump: schema %d digest %s, want %s", number, got, want)
		}
	}
}
