package fake

import "github.com/oberthci/oberth/internal/publicerr"

func (m *runMemory) archiveAvailable(id string, needsLogs bool) error {
	seen := map[string]bool{}
	for id != "" {
		if seen[id] {
			return runProblem(publicerr.Conflict)
		}
		seen[id] = true
		r, ok := m.runs[id]
		if !ok {
			return runProblem(publicerr.Conflict)
		}
		if p, ok := m.purges[id]; ok && (!p.Completed || needsLogs) {
			return runProblem(publicerr.Conflict)
		}
		id = r.Origin.ResumedFrom
	}
	return nil
}
