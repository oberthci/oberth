package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// githubFake keeps releases in memory and answers the REST calls publication
// makes, refusing what GitHub refuses: a second asset of one name, deletes.
type githubFake struct {
	mu        sync.Mutex
	t         *testing.T
	tags      map[string]string
	annotated map[string]bool
	releases  []*fakeRelease
	latest    string
	corrupt   string
	calls     []string
	bodies    []map[string]any
	assetIDs  int64
	// before runs ahead of each answer, to change GitHub between two calls.
	before func(*http.Request)
}

type fakeRelease struct {
	githubRelease
	Prerelease bool `json:"prerelease"`
	bytes      map[string][]byte
	nextID     func() int64
}

const fakeRepository = "/repos/oberthci/oberth"

// fakeCommit is the commit every fixture tag and signed record names.
const fakeCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func githubFixture(t *testing.T) (publication, *githubFake) {
	t.Helper()
	fake := &githubFake{t: t, tags: map[string]string{"v1.0.0": fakeCommit, "v2.0.0": fakeCommit, "v3.0.0": fakeCommit}, annotated: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "artifact"), []byte("release bytes"), 0644); err != nil {
		t.Fatal(err)
	}
	return publication{api: server.URL, uploads: server.URL, repository: "oberthci/oberth", token: "fixture", dir: dir, client: server.Client()}, fake
}

func (f *githubFake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	if r.Header.Get("Authorization") != "Bearer fixture" || !strings.HasPrefix(r.URL.Path, fakeRepository+"/") {
		f.t.Error("missing authorization or other repository", r.URL)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.before != nil {
		f.before(r)
	}
	path := strings.TrimPrefix(r.URL.Path, fakeRepository)
	switch {
	case strings.HasPrefix(path, "/releases/assets/"):
		f.assetCall(w, r, path)
	case r.Method == http.MethodGet:
		f.read(w, r, path)
	case r.Method == http.MethodPost && path == "/releases":
		f.create(w, r)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/assets"):
		f.upload(w, r, path)
	case r.Method == http.MethodPatch && strings.HasPrefix(path, "/releases/"):
		f.update(w, r, path)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *githubFake) read(w http.ResponseWriter, r *http.Request, path string) {
	var release *fakeRelease
	switch {
	case strings.HasPrefix(path, "/git/ref/tags/"), strings.HasPrefix(path, "/git/tags/"):
		f.tagObject(w, path)
		return
	case path == "/releases":
		f.answer(w, true, f.list(r.URL.Query()))
		return
	case strings.HasPrefix(path, "/releases/tags/"):
		release = f.find(strings.TrimPrefix(path, "/releases/tags/"), false)
	case path == "/releases/latest":
		release = f.find(f.latest, false)
	case strings.HasPrefix(path, "/releases/"):
		release = f.byID(path)
	}
	f.answer(w, release != nil, release)
}

// tagObject answers a tag reference with its commit, or for an annotated tag
// with a tag object that /git/tags/ resolves to the commit.
func (f *githubFake) tagObject(w http.ResponseWriter, path string) {
	object := gitObject{}
	if tag, ok := strings.CutPrefix(path, "/git/ref/tags/"); ok {
		object.Object.Type, object.Object.SHA = "commit", f.tags[tag]
		if f.annotated[tag] {
			object.Object.Type, object.Object.SHA = "tag", "tag-object-"+tag
		}
	} else {
		object.Object.Type, object.Object.SHA = "commit", f.tags[strings.TrimPrefix(path, "/git/tags/tag-object-")]
	}
	f.answer(w, object.Object.SHA != "", object)
}

func (f *githubFake) answer(w http.ResponseWriter, ok bool, value any) {
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err := json.NewEncoder(w).Encode(value); err != nil {
		f.t.Error(err)
	}
}

func (f *githubFake) find(tag string, drafts bool) *fakeRelease {
	for _, release := range f.releases {
		if release.Tag == tag && (drafts || !release.Draft) {
			return release
		}
	}
	return nil
}

func (f *githubFake) byID(path string) *fakeRelease {
	id, _ := strconv.ParseInt(strings.Split(strings.TrimPrefix(path, "/releases/"), "/")[0], 10, 64)
	for _, release := range f.releases {
		if release.ID == id {
			return release
		}
	}
	return nil
}

// list answers one page, newest release first; after the last page it is empty.
func (f *githubFake) list(query url.Values) []githubRelease {
	releases := []githubRelease{}
	for index := len(f.releases) - 1; index >= 0; index-- {
		releases = append(releases, f.releases[index].githubRelease)
	}
	size, sizeErr := strconv.Atoi(query.Get("per_page"))
	page, pageErr := strconv.Atoi(query.Get("page"))
	if sizeErr != nil || pageErr != nil || size < 1 || page < 1 {
		f.t.Error("release list without a page", query)
		return nil
	}
	start := min((page-1)*size, len(releases))
	return releases[start:min(start+size, len(releases))]
}

func (f *githubFake) body(r *http.Request) map[string]any {
	var value map[string]any
	if err := json.NewDecoder(r.Body).Decode(&value); err != nil {
		f.t.Error(err)
	}
	f.bodies = append(f.bodies, value)
	return value
}

func (f *githubFake) create(w http.ResponseWriter, r *http.Request) {
	value := f.body(r)
	tag, _ := value["tag_name"].(string)
	if f.find(tag, false) != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	draft, _ := value["draft"].(bool)
	release := f.add(tag, draft)
	release.Prerelease, _ = value["prerelease"].(bool)
	w.WriteHeader(http.StatusCreated)
	f.answer(w, true, release.githubRelease)
}

func (f *githubFake) add(tag string, draft bool) *fakeRelease {
	release := &fakeRelease{githubRelease: githubRelease{ID: int64(len(f.releases) + 1), Tag: tag, Draft: draft}, bytes: map[string][]byte{}, nextID: func() int64 { f.assetIDs++; return f.assetIDs }}
	f.releases = append(f.releases, release)
	return release
}

func (f *githubFake) upload(w http.ResponseWriter, r *http.Request, path string) {
	release := f.byID(path)
	name := r.URL.Query().Get("name")
	if release == nil || r.Header.Get("Content-Type") != "application/octet-stream" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if _, ok := release.bytes[name]; ok {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		return
	}
	if name == f.corrupt {
		body = append(body, " changed in transit"...)
	}
	release.put(name, body)
	w.WriteHeader(http.StatusCreated)
}

func (f *githubFake) assetCall(w http.ResponseWriter, r *http.Request, path string) {
	switch r.Method {
	case http.MethodGet:
		f.download(w, r, path)
	case http.MethodDelete:
		f.remove(w, path)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// asset finds an asset by its ID, which is unique across releases.
func (f *githubFake) asset(path string) (*fakeRelease, int) {
	for _, release := range f.releases {
		for i, asset := range release.Assets {
			if path == fmt.Sprintf("/releases/assets/%d", asset.ID) {
				return release, i
			}
		}
	}
	return nil, 0
}

// remove deletes an asset by its ID. GitHub does that on a public release too,
// unless the repository has turned on immutable releases.
func (f *githubFake) remove(w http.ResponseWriter, path string) {
	release, i := f.asset(path)
	if release == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	delete(release.bytes, release.Assets[i].Name)
	release.Assets = slices.Delete(release.Assets, i, i+1)
	w.WriteHeader(http.StatusNoContent)
}

// download answers with a finished asset's bytes when they are asked for.
func (f *githubFake) download(w http.ResponseWriter, r *http.Request, path string) {
	release, i := f.asset(path)
	if release == nil || release.Assets[i].State != "uploaded" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Header.Get("Accept") != "application/octet-stream" {
		f.answer(w, true, release.Assets[i])
		return
	}
	_, _ = w.Write(release.bytes[release.Assets[i].Name])
}

func (r *fakeRelease) put(name string, body []byte) {
	r.bytes[name] = body
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	r.Assets = append(r.Assets, githubAsset{ID: r.nextID(), Name: name, State: "uploaded", Digest: digest, Size: int64(len(body))})
}

func (f *githubFake) update(w http.ResponseWriter, r *http.Request, path string) {
	release := f.byID(path)
	if release == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	value := f.body(r)
	if draft, ok := value["draft"].(bool); ok {
		release.Draft = draft
	}
	if prerelease, ok := value["prerelease"].(bool); ok {
		release.Prerelease = prerelease
	}
	if value["make_latest"] == "true" && !release.Draft {
		f.latest = release.Tag
	}
	f.answer(w, true, release.githubRelease)
}

// writes lists the calls that change GitHub.
func (f *githubFake) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var writes []string
	for _, call := range f.calls {
		if !strings.HasPrefix(call, http.MethodGet) {
			writes = append(writes, call)
		}
	}
	return writes
}
