package argojob

import (
	"strings"
	"testing"
)

func TestLiveCommitOutlivesRunningInspection(t *testing.T) {
	root, sha, wire := liveCheckoutFixture(t)
	r := liveCheckoutRuntime(t, root)
	o, path := startTestHoldOwner(t, r)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, Generation: 1, OperationID: "inspect", UID: "uid", Op: "exec", Argv: []string{"sh", "-c", "echo ready; exec sleep 60"}})
	if f := next(); f.Type != "out" {
		t.Fatal("inspection did not start", f)
	}
	resumeLiveCheckout(t, r, sha, wire)
	finalHold(t, next)
	if head := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD"))); head != sha {
		t.Fatal("the ended inspection replaced the installed checkout", head)
	}
	o.close()
}
