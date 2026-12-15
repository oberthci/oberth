package assistpatch

import "strings"

type submissionSize struct {
	before, after               int
	decodedBefore, decodedAfter int
	binary                      bool
}

type submissionFile struct {
	size               submissionSize
	remaining, records int
	previous           byte
}

func submittedSizes(patch string) (map[string][]submissionSize, error) {
	sizes := map[string][]submissionSize{}
	lines := strings.Split(patch, "\n")
	path := ""
	var file submissionFile
	for i := 0; i < len(lines); i++ {
		next, reset, err := file.header(lines[i], path)
		if err != nil {
			return nil, err
		}
		if reset {
			recordSubmissionSize(sizes, path, file.size)
			path, file = next, submissionFile{}
			if path != "" {
				if _, ok := sizes[path]; !ok {
					sizes[path] = nil
				}
				if err := countBounds(path, len(sizes)); err != nil {
					return nil, err
				}
			}
			continue
		}
		consumed, err := file.read(lines[i:], path)
		if err != nil {
			return nil, err
		}
		i += consumed
	}
	recordSubmissionSize(sizes, path, file.size)
	return sizes, checkSubmittedSizes(sizes)
}

func recordSubmissionSize(sizes map[string][]submissionSize, path string, size submissionSize) {
	if path != "" && size != (submissionSize{}) {
		sizes[path] = append(sizes[path], size)
	}
}

func (s submissionSize) apply(n int) int {
	if s.binary {
		return s.after
	}
	return n + s.after - s.before
}

func (f submissionFile) header(line, path string) (string, bool, error) {
	if strings.HasPrefix(line, "diff --git ") {
		p, err := binaryPath(line)
		return p, true, err
	}
	if f.remaining > 0 {
		return path, false, nil
	}
	if strings.HasPrefix(line, "--- ") || path == "" && strings.HasPrefix(line, "+++ ") {
		name, err := submittedHeaderName(line[4:])
		if err != nil {
			return "", false, err
		}
		if name == "/dev/null" {
			return "", true, nil
		}
		if !strings.HasPrefix(name, "a/") && !strings.HasPrefix(name, "b/") {
			return "", false, Refuse("patch path outside source")
		}
		return name[2:], true, submittedPath(name[2:])
	}
	return path, false, nil
}

func (f *submissionFile) read(lines []string, path string) (int, error) {
	line := lines[0]
	if path == "" {
		// After "--- /dev/null" Git still names a record from its diff --git line.
		if line == "GIT binary patch" {
			return 0, Refuse("invalid source patch")
		}
		return 0, nil
	}
	if line == "GIT binary patch" {
		f.size.binary = true
	} else if f.size.binary && (strings.HasPrefix(line, "literal ") || strings.HasPrefix(line, "delta ")) {
		consumed, record, err := submittedBinaryRecord(lines, path)
		if err != nil {
			return 0, err
		}
		if f.records == 1 {
			record.before, record.after = record.after, record.before
			record.decodedBefore, record.decodedAfter = record.decodedAfter, record.decodedBefore
		}
		f.size.before, f.size.after = max(f.size.before, record.before), max(f.size.after, record.after)
		f.size.decodedBefore += record.decodedBefore
		f.size.decodedAfter += record.decodedAfter
		f.records++
		if f.records > 2 {
			return 0, Refuse("invalid source patch")
		}
		return consumed, nil
	} else if !f.size.binary {
		f.textLine(line)
	}
	return 0, nil
}

func (f *submissionFile) textLine(line string) {
	switch {
	case strings.HasPrefix(line, "@@ "):
		f.remaining = submittedHunkSize(line)
	case line == `\ No newline at end of file`:
		f.size.addLine(f.previous, -1)
		f.previous = 0
	case f.remaining > 0 && len(line) > 0:
		f.previous = line[0]
		f.size.addLine(f.previous, len(line))
		f.remaining -= submittedHunkWeight(line)
	}
}

func (s *submissionSize) addLine(prefix byte, n int) {
	switch prefix {
	case ' ':
		s.before += n
		s.after += n
	case '-':
		s.before += n
	case '+':
		s.after += n
	}
}

func checkSubmittedSizes(sizes map[string][]submissionSize) error {
	before, after := 0, 0
	for _, path := range Paths(sizes) {
		pre, post := disclosedSubmissionSizes(sizes[path])
		if err := fileBounds(path, int64(max(pre, post))); err != nil {
			return err
		}
		// Git retains every decoded binary record, even for repeated paths.
		// Text edits still use their sequential peak, not a sum of hunks.
		binaryBefore, binaryAfter := 0, 0
		for _, size := range sizes[path] {
			if size.binary {
				binaryBefore += max(size.before, size.decodedBefore)
				binaryAfter += max(size.after, size.decodedAfter)
			}
		}
		before += max(pre, binaryBefore)
		after += max(post, binaryAfter)
		if err := totalBounds(path, max(before, after)); err != nil {
			return err
		}
	}
	return nil
}

func disclosedSubmissionSizes(sizes []submissionSize) (int, int) {
	before, after, n := 0, 0, 0
	for _, size := range sizes {
		before = max(before, size.before)
		n = size.apply(max(n, size.before))
		after = max(after, n)
	}
	return before, after
}

// Text hunks carry partial context; trusted preimages supply their full sizes.
// Binary records already describe complete bodies, including delta targets.
func (s Submission) checkCaptureBounds(base, overlay map[string]File) error {
	before, after := 0, 0
	for _, path := range s.Paths {
		f, ok := overlay[path]
		if !ok {
			f = base[path]
		}
		n, high := len(f.Data), 0
		for _, size := range s.sizes[path] {
			n = size.apply(n)
			if n < 0 {
				return Refuse("patch does not match source")
			}
			high = max(high, n)
		}
		high = max(high, n)
		if err := fileBounds(path, int64(max(len(f.Data), high))); err != nil {
			return err
		}
		before, after = before+len(f.Data), after+high
		if err := totalBounds(path, max(before, after)); err != nil {
			return err
		}
	}
	return nil
}
