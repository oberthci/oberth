package argojob

import (
	"context"
	"io"
	"slices"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
)

// OpenLogCursor supplies physical restart identity only to cursor followers.
func (e *Executor) OpenLogCursor(ctx context.Context, b nativebinding.RunBinding, entry runlog.ContainerLog, follow bool) (io.ReadCloser, error) {
	return e.openLog(ctx, b, entry, logReadOptions{follow: follow, cursor: true})
}

type logRestarted struct{}

func (logRestarted) Error() string      { return "container log restarted" }
func (logRestarted) LogRestarted() bool { return true }

type sourceLog struct {
	io.ReadCloser
	restartCount int32
}

func (s sourceLog) LogRestartCount() int32 { return s.restartCount }

type positionalSourceLog struct {
	sourceLog
	io.ReaderAt
}

func cursorLogSource(stream io.ReadCloser, restartCount int32) io.ReadCloser {
	source := sourceLog{ReadCloser: stream, restartCount: restartCount}
	if positional, ok := stream.(io.ReaderAt); ok {
		return positionalSourceLog{sourceLog: source, ReaderAt: positional}
	}
	return source
}

func logRestartCount(p *core.Pod, container string) int32 {
	for _, status := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		if status.Name == container {
			return status.RestartCount
		}
	}
	return 0
}
