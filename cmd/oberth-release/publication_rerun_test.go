package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/releaseverify"
)

// rerunFixture is a release whose files a first attempt uploaded and signed,
// and a second attempt that signed the same manifest again. The named changed
// file, unless it is the signature, has other local bytes.
func rerunFixture(t *testing.T, changed string, draft bool) (publication, *githubFake, *fakeRelease) {
	t.Helper()
	p, fake := githubFixture(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p.verify = fixtureVerifier(&key.PublicKey)
	local := map[string][]byte{"artifact": []byte("release bytes"), "SHA256SUMS": []byte("manifest")}
	release := fake.add("v1.0.0", draft)
	for _, name := range []string{"artifact", "SHA256SUMS"} {
		release.put(name, local[name])
	}
	release.put(signatureAsset, signedBundle(t, key, local["SHA256SUMS"]))
	if changed != "" && changed != signatureAsset {
		local[changed] = []byte("again " + changed)
	}
	local[signatureAsset] = signedBundle(t, key, local["SHA256SUMS"])
	for name, body := range local {
		if err := os.WriteFile(filepath.Join(p.dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p, fake, release
}

// fixtureVerifier stands in for the compiled pin with the fixture's own key.
func fixtureVerifier(key *ecdsa.PublicKey) func(context.Context, fs.FS) error {
	return func(_ context.Context, files fs.FS) error {
		sums, err := fs.ReadFile(files, "SHA256SUMS")
		if err != nil {
			return err
		}
		bundle, err := fs.ReadFile(files, signatureAsset)
		if err != nil {
			return err
		}
		var signed struct {
			MessageSignature struct {
				Signature []byte `json:"signature"`
			} `json:"messageSignature"`
		}
		if json.Unmarshal(bundle, &signed) != nil {
			return releaseverify.Metadata
		}
		digest := sha256.Sum256(sums)
		if !ecdsa.VerifyASN1(key, digest[:], signed.MessageSignature.Signature) {
			return releaseverify.Signature
		}
		return nil
	}
}

func assetNamed(t *testing.T, release *fakeRelease, name string) *githubAsset {
	t.Helper()
	index := slices.IndexFunc(release.Assets, func(a githubAsset) bool { return a.Name == name })
	if index < 0 {
		t.Fatal("asset is missing", name)
	}
	return &release.Assets[index]
}

const patchRelease = "PATCH " + fakeRepository + "/releases/1"

// A rerun keeps the valid signature that the release already holds, public or
// draft, and replaces nothing.
func TestPublicationRerunKeepsTheHeldSignature(t *testing.T) {
	for _, draft := range []bool{false, true} {
		t.Run(fmt.Sprintf("draft=%v", draft), func(t *testing.T) {
			p, fake, release := rerunFixture(t, signatureAsset, draft)
			held := maps.Clone(release.bytes)
			if err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit); err != nil {
				t.Fatal(err)
			}
			var want []string
			if draft {
				want = []string{patchRelease}
			}
			if !reflect.DeepEqual(fake.writes(), want) || release.Draft || !reflect.DeepEqual(release.bytes, held) {
				t.Fatal("the release was not kept", fake.writes())
			}
		})
	}
}

// A held signature that does not verify for exactly the local manifest refuses
// without any write; a draft's refusal names the draft to delete.
func TestPublicationRefusesAHeldSignatureThatDoesNotVerify(t *testing.T) {
	for name, bundle := range map[string]func(*testing.T) []byte{
		"other key":    func(t *testing.T) []byte { files, _ := signedDownloads(t); return files[signatureAsset] },
		"not a bundle": func(*testing.T) []byte { return []byte("text") },
	} {
		for draft, want := range map[bool]error{true: draftSignature, false: immutable} {
			t.Run(fmt.Sprintf("%s, draft=%v", name, draft), func(t *testing.T) {
				p, fake, release := rerunFixture(t, "", draft)
				release.Assets = slices.DeleteFunc(release.Assets, func(a githubAsset) bool { return a.Name == signatureAsset })
				release.put(signatureAsset, bundle(t))
				err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit)
				if !errors.Is(err, want) || len(fake.writes()) != 0 || release.Draft != draft {
					t.Fatal("unverified signature", err, fake.writes())
				}
				if draft && !strings.Contains(err.Error(), "draft v1.0.0, release ID 1") {
					t.Fatal("refusal does not name the draft", err)
				}
			})
		}
	}
}

// Finished files with other bytes refuse in every state, also a manifest whose
// held signature is valid for the held bytes only.
func TestPublicationRerunRefusesOtherFinishedBytes(t *testing.T) {
	for _, changed := range []string{"artifact", "SHA256SUMS"} {
		for _, draft := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, draft=%v", changed, draft), func(t *testing.T) {
				p, fake, release := rerunFixture(t, changed, draft)
				if err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit); !errors.Is(err, immutable) || len(fake.writes()) != 0 || release.Draft != draft {
					t.Fatal("other bytes were accepted", err, fake.writes())
				}
			})
		}
	}
}

// Only an upload GitHub never finished is deleted, by its ID, and only while
// the release is a draft.
func TestPublicationReplacesOnlyUnfinishedUploads(t *testing.T) {
	for _, name := range []string{"artifact", "SHA256SUMS", signatureAsset} {
		for _, draft := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, draft=%v", name, draft), func(t *testing.T) {
				p, fake, release := rerunFixture(t, "", draft)
				asset := assetNamed(t, release, name)
				id := asset.ID
				asset.State, asset.Digest = "starter", ""
				err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit)
				if !draft {
					if !errors.Is(err, assetUnconfirmed) || len(fake.writes()) != 0 {
						t.Fatal("public release was written", err, fake.writes())
					}
					return
				}
				want := []string{fmt.Sprintf("DELETE %s/releases/assets/%d", fakeRepository, id), "POST " + fakeRepository + "/releases/1/assets?name=" + name, patchRelease}
				if err != nil || !reflect.DeepEqual(fake.writes(), want) || release.Draft {
					t.Fatal("the draft was not completed", err, fake.writes())
				}
			})
		}
	}
}

// Anyone may publish the draft between two calls of this attempt. Whichever
// call comes next, no finished file is deleted and no bytes are uploaded.
func TestPublicationNeverChangesADraftPublishedMeanwhile(t *testing.T) {
	probe, fake, _ := rerunFixture(t, signatureAsset, true)
	if err := probe.publishFiles(t.Context(), "v1.0.0", fakeCommit); err != nil {
		t.Fatal(err)
	}
	calls := len(fake.calls)
	if calls < 5 || !strings.HasPrefix(fake.calls[calls-1], http.MethodPatch) {
		t.Fatal("unexpected publication calls", fake.calls)
	}
	for at := 1; at <= calls; at++ {
		t.Run(fmt.Sprintf("before call %d, %s", at, strings.Fields(fake.calls[at-1])[0]), func(t *testing.T) {
			checkDraftPublishedBefore(t, at)
		})
	}
}

func checkDraftPublishedBefore(t *testing.T, at int) {
	t.Helper()
	p, fake, release := rerunFixture(t, signatureAsset, true)
	held := maps.Clone(release.bytes)
	seen := 0
	fake.before = func(*http.Request) {
		if seen++; seen == at {
			release.Draft = false
		}
	}
	if err := p.publishFiles(t.Context(), "v1.0.0", fakeCommit); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(fake.writes(), func(call string) bool { return call != patchRelease }) {
		t.Fatal("the public release was written", fake.writes())
	}
	if release.Draft || !reflect.DeepEqual(release.bytes, held) {
		t.Fatal("the public bytes changed")
	}
}

// GitHub redirects an asset download to its asset host. The token stays with
// the API, no other host is asked, and the signed query stays out of messages.
func TestAssetDownloadFollowsOnlyTheAssetHost(t *testing.T) {
	const host = "https://release-assets.githubusercontent.com/file?signed=grant"
	for _, tc := range []struct {
		name, target string
		status, want int
		err          error
	}{
		{"asset host", host, http.StatusOK, 2, nil},
		{"asset host fails", host, http.StatusServiceUnavailable, 2, storeFailure},
		{"asset host redirects forever", host, http.StatusFound, 1 + releaseverify.MaxRedirects, storeFailure},
		{"other host", "https://example.test/file?signed=grant", http.StatusOK, 1, storeFailure},
		{"no TLS", strings.Replace(host, "https", "http", 1), http.StatusOK, 1, storeFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := 0
			p := publication{api: "https://api.example.test", repository: "oberthci/oberth", token: "fixture"}
			p.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			p.client.Transport = reviewTransport(func(r *http.Request) (*http.Response, error) {
				asked++
				answer := &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {tc.target}}, Body: io.NopCloser(strings.NewReader("bytes")), Request: r}
				token := "Bearer fixture"
				if asked > 1 {
					answer.StatusCode, token = tc.status, ""
				}
				if r.Header.Get("Authorization") != token {
					t.Error("the token went to the wrong host", r.URL.Host)
				}
				return answer, nil
			})
			body, err := p.assetBytes(t.Context(), 7)
			if !errors.Is(err, tc.err) || asked != tc.want || err == nil && string(body) != "bytes" {
				t.Fatal("download differs", asked, string(body), err)
			}
			if err != nil && strings.Contains(err.Error(), "grant") {
				t.Fatal("the signed address is in the message", err)
			}
		})
	}
}

// The publish command checks a held signature against the compiled pin.
func TestPublicationVerifiesWithTheCompiledPin(t *testing.T) {
	dir, token := tokenFileFixture(t, 0600, "outside")
	p, err := publicationFor(options{token: token, dir: dir, origin: releaseverify.Origin})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := signedDownloads(t)
	signed := t.TempDir()
	for _, name := range []string{"SHA256SUMS", signatureAsset} {
		if err := os.WriteFile(filepath.Join(signed, name), files[name], 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.verify(t.Context(), os.DirFS(signed)); !errors.Is(err, releaseverify.Signature) {
		t.Fatal("another key was accepted", err)
	}
}
