package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/oberthci/oberth/internal/releaseverify"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// The release store is the GitHub release of each tag in the repository that
// the canonical origin names, written through the GitHub REST API.
const (
	githubAPI     = "https://api.github.com"
	githubUploads = "https://uploads.github.com"
)

type publication struct {
	api, uploads, repository, token, dir string
	client                               *http.Client
	verify                               func(context.Context, fs.FS) error
}

type githubRelease struct {
	ID     int64         `json:"id"`
	Tag    string        `json:"tag_name"`
	Draft  bool          `json:"draft"`
	Assets []githubAsset `json:"assets"`
}

type githubAsset struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// apiCall is one GitHub request; a body is JSON unless contentType says otherwise.
type apiCall struct {
	method, address, contentType string
	body                         io.Reader
	size                         int64
}

func publicationFor(o options) (publication, error) {
	file, err := os.OpenFile(o.token, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return publication{}, releaseToken
	}
	defer file.Close()
	token, err := readPublicationCredential(file, o.dir)
	if err != nil {
		return publication{}, err
	}
	if o.origin != releaseverify.Origin {
		return publication{}, originDiffers
	}
	repository, ok := githubRepository(releaseverify.Origin)
	if !ok {
		return publication{}, inputs
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return publication{api: githubAPI, uploads: githubUploads, repository: repository, token: strings.TrimSpace(string(token)), dir: o.dir, client: client, verify: releaseverify.VerifySignature}, nil
}

// privateTokenFile accepts the token file only when group and others have no
// access to it and it lies outside the release directory, so neither another
// user nor a publication of that directory can expose it.
func privateTokenFile(opened *os.File, dir string) error {
	info, err := opened.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return releaseToken
	}
	if info.Mode().Perm()&0o077 != 0 {
		return tokenShared
	}
	file, err := realPath(opened.Name())
	if err != nil {
		return releaseToken
	}
	current, err := os.Stat(file)
	if err != nil || !os.SameFile(info, current) {
		return releaseToken
	}
	root, err := realPath(dir)
	if err != nil {
		return nil
	}
	if relative, err := filepath.Rel(root, file); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return tokenInside
	}
	return nil
}

func readPublicationCredential(file *os.File, dir string) ([]byte, error) {
	if err := privateTokenFile(file, dir); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20+1))
	if err != nil || len(data) > 1<<20 || len(bytes.TrimSpace(data)) == 0 {
		clear(data)
		return nil, releaseToken
	}
	return data, nil
}

func realPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// githubRepository reads owner/name from https://github.com/<owner>/<name>/releases/download.
func githubRepository(origin string) (string, bool) {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if len(parts) != 4 || parts[0] == "" || parts[1] == "" || parts[2] != "releases" || parts[3] != "download" {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

func (p publication) repo(format string, values ...any) string {
	return p.api + "/repos/" + p.repository + fmt.Sprintf(format, values...)
}

func get(address string) apiCall { return apiCall{method: http.MethodGet, address: address} }

func jsonCall(method, address string, value any) (apiCall, error) {
	body, err := json.Marshal(value)
	return apiCall{method: method, address: address, body: bytes.NewReader(body), size: int64(len(body))}, err
}

// send performs one call and decodes a successful JSON answer into into.
func (p publication) send(ctx context.Context, call apiCall, into any) (int, error) {
	request, err := http.NewRequestWithContext(ctx, call.method, call.address, call.body)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "Bearer "+p.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if call.body != nil {
		request.ContentLength = call.size
		request.Header.Set("Content-Type", cmp.Or(call.contentType, "application/json"))
	}
	response, err := p.client.Do(request)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if into == nil || response.StatusCode/100 != 2 {
		return response.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, releaseverify.MaxMetadata+1))
	if err != nil {
		return 0, err
	}
	if len(body) > releaseverify.MaxMetadata || json.Unmarshal(body, into) != nil {
		return 0, fmt.Errorf("%w: %s %s answered with invalid JSON", storeFailure, call.method, call.address)
	}
	return response.StatusCode, nil
}

func refused(status int, call apiCall) error {
	return fmt.Errorf("%w: GitHub answered %d to %s %s", storeFailure, status, call.method, call.address)
}

// expect sends call and refuses any status other than want.
func (p publication) expect(ctx context.Context, call apiCall, want int, into any) error {
	status, err := p.send(ctx, call, into)
	if err == nil && status != want {
		err = refused(status, call)
	}
	return err
}

// gitObject is the object a GitHub tag reference or annotated tag points at.
type gitObject struct {
	Object struct {
		Type string `json:"type"`
		SHA  string `json:"sha"`
	} `json:"object"`
}

// tagPublished refuses before any write unless the tag is on GitHub and,
// through any annotated tags, names the signed commit: publishing a draft
// never makes GitHub create the tag, and the release page shows that source.
func (p publication) tagPublished(ctx context.Context, tag, commit string) error {
	var ref gitObject
	call := get(p.repo("/git/ref/tags/%s", url.PathEscape(tag)))
	status, err := p.send(ctx, call, &ref)
	switch {
	case err != nil:
		return err
	case status == http.StatusNotFound:
		return tagMissing
	case status != http.StatusOK:
		return refused(status, call)
	}
	for hop := 0; ref.Object.Type == "tag" && hop < 4; hop++ {
		if err := p.expect(ctx, get(p.repo("/git/tags/%s", url.PathEscape(ref.Object.SHA))), http.StatusOK, &ref); err != nil {
			return err
		}
	}
	if ref.Object.Type != "commit" || ref.Object.SHA != commit {
		return fmt.Errorf("%w: %s on GitHub is %s %s, the record names %s", tagElsewhere, tag, ref.Object.Type, ref.Object.SHA, commit)
	}
	return nil
}

// releaseFor returns the tag's release, a draft left by an earlier attempt, or
// a new draft. A draft is not reachable by its tag, so it is looked for in the
// release list, where it may have become public since the first look.
func (p publication) releaseFor(ctx context.Context, tag string) (githubRelease, error) {
	var release githubRelease
	call := get(p.repo("/releases/tags/%s", url.PathEscape(tag)))
	status, err := p.send(ctx, call, &release)
	if err != nil || status == http.StatusOK {
		return release, err
	}
	if status != http.StatusNotFound {
		return release, refused(status, call)
	}
	listed, err := p.listedRelease(ctx, tag)
	if err != nil || listed.ID != 0 {
		return listed, err
	}
	create, err := jsonCall(http.MethodPost, p.repo("/releases"), map[string]any{"tag_name": tag, "name": tag, "draft": true, "prerelease": workflowpolicy.IsReleasePrerelease(tag)})
	if err != nil {
		return release, err
	}
	return release, p.expect(ctx, create, http.StatusCreated, &release)
}

// maxReleasePages bounds the search for a draft to 1,000 releases. Ten
// releases with their notes and assets keep one answer far below MaxMetadata.
const maxReleasePages = 100

// listedRelease returns the tag's release from GitHub's list, or an empty one
// after the list's end. A search that stops earlier proves nothing: it refuses.
func (p publication) listedRelease(ctx context.Context, tag string) (githubRelease, error) {
	for page := 1; page <= maxReleasePages; page++ {
		var releases []githubRelease
		if err := p.expect(ctx, get(p.repo("/releases?per_page=10&page=%d", page)), http.StatusOK, &releases); err != nil {
			return githubRelease{}, err
		}
		if len(releases) == 0 {
			return githubRelease{}, nil
		}
		for _, candidate := range releases {
			if candidate.Tag == tag {
				return candidate, nil
			}
		}
	}
	return githubRelease{}, fmt.Errorf("%w: searched %d pages for %s", releaseListBound, maxReleasePages, tag)
}

func (p publication) upload(ctx context.Context, id int64, name string) error {
	file, err := os.Open(filepath.Join(p.dir, name))
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	address := fmt.Sprintf("%s/repos/%s/releases/%d/assets?name=%s", p.uploads, p.repository, id, url.QueryEscape(name))
	call := apiCall{method: http.MethodPost, address: address, contentType: "application/octet-stream", body: file, size: info.Size()}
	return p.expect(ctx, call, http.StatusCreated, nil)
}

// assetBytes downloads one finished asset by its ID, so a draft's asset too.
// GitHub answers with the bytes or with a redirect to its asset host, which
// never receives the token.
func (p publication) assetBytes(ctx context.Context, id int64) ([]byte, error) {
	address, token := p.repo("/releases/assets/%d", id), p.token
	for range releaseverify.MaxRedirects + 1 {
		body, target, err := p.assetAnswer(ctx, address, token)
		if err != nil || target == nil {
			return body, err
		}
		if !releaseverify.RedirectAllowed(target) {
			return nil, fmt.Errorf("%w: asset %d redirects to host %s", storeFailure, id, target.Host)
		}
		address, token = target.String(), ""
	}
	return nil, fmt.Errorf("%w: asset %d redirects too often", storeFailure, id)
}

// assetAnswer returns the bytes of one answer, or the redirect it names.
func (p publication) assetAnswer(ctx context.Context, address, token string) ([]byte, *url.URL, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Accept", "application/octet-stream")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	// Messages name the address without its query, which is a signed grant.
	place := request.URL.Host + request.URL.Path
	response, err := p.client.Do(request)
	if err != nil {
		var transport *url.Error
		if errors.As(err, &transport) {
			err = transport.Err
		}
		return nil, nil, fmt.Errorf("GET %s: %w", place, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode/100 == 3 {
		target, err := response.Location()
		return nil, target, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%w: GitHub answered %d to GET %s", storeFailure, response.StatusCode, place)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, releaseverify.MaxMetadata+1))
	if err == nil && len(body) > releaseverify.MaxMetadata {
		err = releaseverify.Limit
	}
	return body, nil, err
}

// publishDraft makes the release public without making it latest; only
// finalization after clean verification moves latest.
func (p publication) publishDraft(ctx context.Context, id int64, tag string) error {
	call, err := jsonCall(http.MethodPatch, p.repo("/releases/%d", id), map[string]any{"draft": false, "prerelease": workflowpolicy.IsReleasePrerelease(tag), "make_latest": "false"})
	if err != nil {
		return err
	}
	return p.expect(ctx, call, http.StatusOK, nil)
}

// latestTag is GitHub's latest release: the newest non-draft, non-prerelease
// release it marks latest. No release yet is the empty tag.
func (p publication) latestTag(ctx context.Context) (string, error) {
	var release githubRelease
	call := get(p.repo("/releases/latest"))
	status, err := p.send(ctx, call, &release)
	switch {
	case err != nil:
		return "", err
	case status == http.StatusNotFound:
		return "", nil
	case status != http.StatusOK:
		return "", refused(status, call)
	case !workflowpolicy.IsReleaseVersion(release.Tag) || workflowpolicy.IsReleasePrerelease(release.Tag):
		return "", fmt.Errorf("%w: latest is %q", latestInvalid, release.Tag)
	}
	return release.Tag, nil
}

func (p publication) makeLatest(ctx context.Context, tag string) error {
	var release githubRelease
	if err := p.expect(ctx, get(p.repo("/releases/tags/%s", url.PathEscape(tag))), http.StatusOK, &release); err != nil {
		return err
	}
	call, err := jsonCall(http.MethodPatch, p.repo("/releases/%d", release.ID), map[string]any{"make_latest": "true"})
	if err != nil {
		return err
	}
	return p.expect(ctx, call, http.StatusOK, nil)
}
