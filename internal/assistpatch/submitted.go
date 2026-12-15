package assistpatch

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Submission parses a unified diff without consulting a held filesystem.
// Git runs only in an empty private directory with no repository configuration.
type Submission struct {
	patch string
	Paths []string
	sizes map[string][]submissionSize
}

func ParseSubmission(ctx context.Context, patch string) (Submission, error) {
	s := Submission{patch: patch}
	if len(patch) > MaxPatchBytes {
		return s, boundRefusal("patch exceeds byte bound", "patch", int64(len(patch)), MaxPatchBytes)
	}
	if patch == "" {
		return s, nil
	}
	if err := submissionEncoding(patch); err != nil {
		return s, err
	}
	sizes, err := submittedSizes(patch)
	if err != nil {
		return s, err
	}
	s.sizes = sizes
	dir, err := os.MkdirTemp("", "oberth-submission-")
	if err != nil {
		return s, Unavailable()
	}
	defer os.RemoveAll(dir)
	raw, err := s.git(ctx, dir, "--numstat", "-z")
	if err != nil {
		return s, Refuse("invalid source patch")
	}
	if err := s.readPaths(raw); err != nil {
		return s, err
	}
	if err := s.checkHeaders(); err != nil {
		return s, err
	}
	return s, nil
}

func (s Submission) checkHeaders() error {
	headers := map[string]bool{}
	names := map[string]bool{"/dev/null": true}
	for _, p := range s.Paths {
		a, b := "a/"+p, "b/"+p
		headers["diff --git "+a+" "+b] = true
		headers["diff --git "+quote(a)+" "+quote(b)] = true
		names[a], names[b] = true, true
	}
	remaining := 0
	for line := range strings.SplitSeq(s.patch, "\n") {
		if remaining > 0 {
			remaining -= submittedHunkWeight(line)
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			remaining = submittedHunkSize(line)
			continue
		}
		if err := checkSubmissionHeader(line, headers, names); err != nil {
			return err
		}
	}
	return nil
}

func (s Submission) git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "apply", "--whitespace=nowarn"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir), "LC_ALL=C"}
	cmd.Stdin = strings.NewReader(s.patch)
	// Never return Git diagnostics: source context belongs only to trusted input.
	return cmd.Output()
}

// Capture applies only to trusted source bytes. No held-Pod bytes enter a patch.
func (s Submission) Capture(ctx context.Context, base, overlay map[string]File) (Capture, error) {
	c := Capture{Changes: map[string]Change{}, Delivered: map[string]Stamp{}}
	if s.patch == "" {
		return c, nil
	}
	if err := s.checkCaptureBounds(base, overlay); err != nil {
		return c, err
	}
	dir, err := os.MkdirTemp("", "oberth-submission-")
	if err != nil {
		return c, Unavailable()
	}
	defer os.RemoveAll(dir)
	if err := s.seed(dir, base, overlay, &c); err != nil {
		return c, err
	}
	if _, err := s.git(ctx, dir); err != nil {
		return c, Refuse("patch does not match source")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return c, Unavailable()
	}
	defer root.Close()
	for _, p := range s.Paths {
		f, err := submittedFile(ctx, root, p)
		if err != nil {
			return c, err
		}
		change := c.Changes[p]
		change.File = f
		c.Changes[p] = change
	}
	return c, validateSubmission(c)
}

func submittedFile(ctx context.Context, root *os.Root, p string) (File, error) {
	if err := ctx.Err(); err != nil {
		return File{}, err
	}
	if err := submissionParents(root, p); err != nil {
		return File{}, err
	}
	info, err := root.Lstat(p)
	if os.IsNotExist(err) {
		return File{Deleted: true}, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return File{}, Refuse("patch file type unsupported")
	}
	if err := fileBounds(p, info.Size()); err != nil {
		return File{}, err
	}
	file, err := regularSourceFile(root.OpenFile(p, sourceReadFlags, 0))
	if err != nil {
		return File{}, Unavailable()
	}
	defer file.Close()
	b, err := readBoundedFile(file, p)
	if err != nil {
		return File{}, err
	}
	return File{Data: b, Exec: info.Mode()&0111 != 0}, nil
}

func validateSubmission(c Capture) error {
	paths := Paths(c.Changes)
	if len(paths) > MaxFiles {
		return countBounds(paths[MaxFiles], len(paths))
	}
	total := 0
	for _, p := range paths {
		change := c.Changes[p]
		if err := submittedPath(p); err != nil {
			return err
		}
		f := change.File
		total += len(f.Data)
		if err := fileBounds(p, int64(len(f.Data))); err != nil {
			return err
		}
		if err := totalBounds(p, total); err != nil {
			return err
		}
		if f.Deleted && (len(f.Data) != 0 || f.Exec) {
			return Refuse("patch file type unsupported")
		}
	}
	return nil
}

func submissionParents(root *os.Root, p string) error {
	for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.IsDir() {
			return Refuse("patch path outside source")
		}
	}
	return nil
}

func submissionEncoding(patch string) error {
	for line := range strings.SplitSeq(patch, "\n") {
		if strings.HasPrefix(line, "Binary files ") {
			return Refuse("invalid source patch")
		}
		for _, prefix := range []string{"old mode ", "new mode ", "new file mode ", "deleted file mode "} {
			if strings.HasPrefix(line, prefix) && line != prefix+"100644" && line != prefix+"100755" {
				return Refuse("patch file type unsupported")
			}
		}
		if strings.HasPrefix(line, "rename ") || strings.HasPrefix(line, "copy ") {
			return Refuse("patch rename unsupported")
		}
	}
	return nil
}

func (s *Submission) readPaths(raw []byte) error {
	seen := map[string]bool{}
	for _, row := range bytes.Split(raw, []byte{0}) {
		if len(row) == 0 {
			continue
		}
		fields := bytes.SplitN(row, []byte{'\t'}, 3)
		if len(fields) != 3 {
			return Refuse("invalid source patch")
		}
		for _, n := range fields[:2] {
			if bytes.Equal(n, []byte("-")) {
				continue
			}
			if _, err := strconv.ParseUint(string(n), 10, 32); err != nil {
				return Refuse("invalid source patch")
			}
		}
		p := string(fields[2])
		if err := submittedPath(p); err != nil {
			return err
		}
		if !seen[p] {
			s.Paths = append(s.Paths, p)
			seen[p] = true
		}
		if err := countBounds(p, len(s.Paths)); err != nil {
			return err
		}
	}
	if len(s.Paths) == 0 {
		return Refuse("invalid source patch")
	}
	return nil
}

func (s Submission) seed(dir string, base, overlay map[string]File, c *Capture) error {
	for _, p := range s.Paths {
		f, ok := overlay[p]
		if !ok {
			f, ok = base[p]
		}
		if !ok {
			f.Deleted = true
		}
		c.Changes[p] = Change{Before: f.Stamp()}
		c.Delivered[p] = f.Stamp()
		if f.Deleted {
			continue
		}
		if err := seedSubmittedFile(dir, p, f); err != nil {
			return err
		}

	}
	return nil
}

func seedSubmittedFile(dir, p string, f File) error {
	target := filepath.Join(dir, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return Refuse("invalid source patch")
	}
	mode := os.FileMode(0600)
	if f.Exec {
		mode = 0700
	}
	if err := os.WriteFile(target, f.Data, mode); err != nil {
		return Unavailable()
	}
	return nil
}

func checkSubmissionHeader(line string, headers, names map[string]bool) error {
	if strings.HasPrefix(line, "diff --git ") && !headers[line] {
		return Refuse("patch path outside source")
	}
	if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") {
		name, err := submittedHeaderName(line[4:])
		if err != nil {
			return err
		}
		if !names[name] {
			return Refuse("patch path outside source")
		}
	}
	return nil
}

func submittedHeaderName(raw string) (string, error) {
	name, _, _ := strings.Cut(raw, "\t")
	if strings.HasPrefix(name, "\"") {
		decoded, err := strconv.Unquote(name)
		if err != nil {
			return "", Refuse("patch path outside source")
		}
		name = decoded
	}
	return name, nil
}

func submittedHunkWeight(line string) int {
	if strings.HasPrefix(line, " ") {
		return 2
	}
	if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
		return 1
	}
	return 0
}

func submittedHunkSize(line string) int {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return 0
	}
	total := 0
	for _, field := range fields[1:3] {
		_, count, ok := strings.Cut(field, ",")
		if !ok {
			total++
			continue
		}
		n, _ := strconv.Atoi(count)
		total += n
	}
	return total
}

func submittedPath(p string) error {
	if !validPath(p) {
		return Refuse("patch path outside source")
	}
	if p == ".oberth" || strings.HasPrefix(p, ".oberth/") {
		return Refuse("patch includes .oberth files")
	}
	return nil
}
