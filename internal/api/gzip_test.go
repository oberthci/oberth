package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGzipReplyReuseDoesNotMixResponses(t *testing.T) {
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			s := &Server{}
			for j := range 3 {
				value := fmt.Sprintf("response-%d-%d:%s", i, j, strings.Repeat("x", 2200-j*500))
				checkGzipReply(t, s, value)
			}
		})
	}
}

func checkGzipReply(t *testing.T, s *Server, value string) {
	t.Helper()
	r := httptest.NewRequest("GET", "/data", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	s.writeJSON(w, r, jsonReply{200, value, 4096})
	z, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(value)
	if !bytes.Equal(body, want) || w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("response bytes crossed request boundaries")
	}
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	cached := httptest.NewRecorder()
	s.writeJSON(cached, r, jsonReply{200, value, 4096})
	if cached.Code != 304 || cached.Body.Len() != 0 {
		t.Fatal("gzip reuse changed conditional replies", cached.Code)
	}
}

func TestGzipReplyReusesCompressionState(t *testing.T) {
	data := bytes.Repeat([]byte("response data "), 200)
	allocs := testing.AllocsPerRun(1000, func() { _ = gzipJSON(data) })
	t.Log("allocations per warm gzip response", allocs)
	if allocs > 10 {
		t.Fatal("response allocates fresh compression state", allocs)
	}
}

func BenchmarkGzipJSONReply(b *testing.B) {
	s := &Server{}
	r := httptest.NewRequest("POST", "/mcp", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	value := map[string]string{"runs": strings.Repeat("run metadata ", 300)}
	b.ReportAllocs()
	for b.Loop() {
		s.writeJSON(httptest.NewRecorder(), r, jsonReply{200, value, 8192})
	}
}

func TestSmallJSONRepliesSkipCompression(t *testing.T) {
	for _, size := range []int{0, 100, 1021, 1022} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/events/wait", nil)
			r.Header.Set("Accept-Encoding", "gzip")
			w := httptest.NewRecorder()
			value := strings.Repeat("x", size)
			s := &Server{}
			s.writeJSON(w, r, jsonReply{200, value, 2048})
			if size < 1022 {
				want, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), want) {
					t.Fatal("small reply paid compression cost")
				}
			} else if w.Header().Get("Content-Encoding") != "gzip" {
				t.Fatal("larger reply lost compression")
			}
		})
	}
}

func TestSmallJSONHonorsEncodingSelection(t *testing.T) {
	for _, tc := range []struct {
		header     string
		compressed bool
	}{
		{"gzip", false}, {"gzip, identity;q=0", true}, {"gzip, identity; q=0.0", true},
		{"gzip, *;q=0", true}, {"gzip, identity;q=1, *;q=0", false},
		{"gzip, *;q=1", false}, {"gzip;q=0, identity", false},
	} {
		t.Run(tc.header, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/events/wait", nil)
			r.Header.Set("Accept-Encoding", tc.header)
			w := httptest.NewRecorder()
			s := &Server{}
			s.writeJSON(w, r, jsonReply{200, "event", 100})
			if (w.Header().Get("Content-Encoding") == "gzip") != tc.compressed {
				t.Fatal("reply ignored coding selection", w.Header())
			}
		})
	}
}
