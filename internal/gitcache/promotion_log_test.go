package gitcache

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
)

func TestForgeDiagnosticOwnerKeepsOrdinaryLoggingAndSafeFacts(t *testing.T) {
	for _, owned := range []bool{false, true} {
		var cacheLogs, promotionLogs []string
		c := &Cache{config: Config{Log: func(_, detail string) { cacheLogs = append(cacheLogs, detail) }}}
		remote := &Remote{repository: "origin/team/widget"}
		if owned {
			owner := gitport.PromotionFailure{Repository: remote.repository, Source: strings.Repeat("a", 40), Stage: "policy read"}
			owner.Report = func(err *gitport.UnavailableError) {
				promotionLogs = append(promotionLogs, owner.Diagnostic(err).Error())
			}
			remote.promotionFailure = &owner
		}
		detail := &nativeDetail{}
		_, _ = detail.Write([]byte("permission denied; https://fixture-user:credential-SENTINEL@forge.example/repo; token=token-SENTINEL"))
		_ = c.commandFailure(command{remote: remote, args: []string{"fetch", "argument-SENTINEL"}}, detail, errors.New("fixture transport failed"))
		if len(cacheLogs)+len(promotionLogs) != 1 || owned != (len(promotionLogs) == 1) {
			t.Fatal("failure lost its owner or ordinary cache logging changed")
		}
		line := strings.Join(append(cacheLogs, promotionLogs...), "")
		if strings.Contains(line, "SENTINEL") || !strings.Contains(line, "permission denied") || !strings.Contains(line, "fetch") {
			t.Fatal("diagnostic copied credentials/arguments or lost safe native facts")
		}
	}
}

func TestNativeFailureCauseNamesShimReasons(t *testing.T) {
	for _, reason := range []string{gitssh.ReasonUnanswered, gitssh.ReasonLost, gitssh.ReasonTransport, gitssh.ReasonEnded, gitssh.ReasonRefused, gitssh.ReasonIdentityRefused, gitssh.ReasonNoPin, gitssh.HostKeyMismatchReason} {
		t.Run(reason, func(t *testing.T) {
			detail := &nativeDetail{}
			_, _ = detail.Write([]byte(reason + "\nfatal: Could not read from remote repository. https://user:credential-SENTINEL@forge.example/repo"))
			var logs []string
			c := &Cache{config: Config{Log: func(_, detail string) { logs = append(logs, detail) }}}
			err := c.commandFailure(command{remote: &Remote{repository: "origin/team/widget"}, args: []string{"fetch"}}, detail, errors.New("fixture transport failed"))
			var outage *gitport.UnavailableError
			if !errors.As(err, &outage) {
				t.Fatal("shim failure lost outage", err)
			}
			want := strings.TrimSuffix(strings.ToLower(reason), ".")
			if got := outage.NativeFailureCause(); got != want || len(logs) != 1 || !strings.HasSuffix(logs[0], "cause="+want) {
				t.Fatalf("shim cause lost or leaked: %q, logs %q", got, logs)
			}
		})
	}
}

// Common native Git and forge answers reach the forge log, and a promotion
// owner's line, only as their fixed class, never as native text.
func TestNativeAnswersLogOnlyTheirClass(t *testing.T) {
	for _, tc := range []struct{ answer, class string }{
		{"ERROR: Repository not found.", "repository not found"},
		{"fatal: repository '/srv/git/widget.git' does not exist", "repository not found"},
		{"remote: The project you were looking for could not be found or you don't have permission to view it.", "repository not found"},
		{"remote: widget..git is not a valid repository name", "invalid repository name"},
		{"fatal: couldn't find remote ref refs/heads/topic", "remote ref missing"},
		{"error: unable to delete 'topic': remote ref does not exist", "remote ref missing"},
		{"fatal: remote error: upload-pack: not our ref 0123456789abcdef0123456789abcdef01234567", "remote object missing"},
		{"error: src refspec topic does not match any", "source ref missing"},
		{"git@forge.example: Permission denied (publickey).", "authentication refused"},
		{"fatal: Authentication failed for 'https://forge.example/team/widget.git/'", "authentication refused"},
		{"ERROR: Permission to team/widget.git denied to deploy-key.", "write access refused"},
		{"ERROR: The key you are authenticating with has been marked as read only.", "write access refused"},
		{"fatal: unable to access 'https://forge.example/team/widget.git/': The requested URL returned error: 403", "access refused"},
		{"remote: error: GH006: Protected branch update failed for refs/heads/main.", "protected branch refused"},
		{"remote: GitLab: You are not allowed to push code to protected branches on this project.", "protected branch refused"},
		{"remote: error: GH013: Repository rule violations found for refs/heads/main.", "protected branch refused"},
		{"ERROR: This repository was archived so it is read-only.", "repository archived"},
		{" ! [rejected]        main -> main (non-fast-forward)", "non-fast-forward"},
		{" ! [rejected]        main -> main (fetch first)", "non-fast-forward"},
		{" ! [rejected]        main -> main (stale info)", "stale lease"},
		{" ! [rejected]        v1.0.0 -> v1.0.0 (already exists)", "ref already exists"},
		{" ! [remote rejected] main -> main (pre-receive hook declined)", "remote hook refused"},
		{" ! [remote rejected] main -> main (failed to update ref)", "remote refused the update"},
		{" ! [remote rejected] main -> main (shallow update not allowed)", "shallow update refused"},
		{"remote: fatal: pack exceeds maximum allowed size", "pack too large"},
		{"error: RPC failed; curl 92 HTTP/2 stream 0 was not closed cleanly", "pack transfer failed"},
		{"fatal: early EOF\nfatal: index-pack failed", "pack transfer failed"},
		{"fatal: bad object 0123456789abcdef0123456789abcdef01234567", "object missing"},
		{"error: object file .git/objects/01/23 is empty\nfatal: loose object 0123 is corrupt", "object store corrupt"},
		{"fatal: the remote end hung up unexpectedly", "connection lost"},
		{"ssh: connect to host forge.example port 22: Connection timed out", "connection timed out"},
		{"ssh: connect to host forge.example port 22: Network is unreachable", "network unreachable"},
		{"fatal: unable to access 'https://forge.example/team/widget.git/': The requested URL returned error: 502", "forge server error"},
		{"ssh: connect to host forge.example port 22: Connection refused", "connection refused"},
		{"ssh: Could not resolve hostname forge.example: Name or service not known", "could not resolve hostname"},
		{"Host key verification failed.", "host key verification failed"},
		{"fatal: '/srv/git/widget.git' does not appear to be a git repository", "does not appear to be a git repository"},
		{"fatal: not a git repository (or any of the parent directories): .git", "not a git repository"},
		{"error: cannot lock ref 'refs/heads/main': is at 0123 but expected 4567", "cannot lock ref"},
		{"error: 'refs/oberth/keep' exists; cannot create 'refs/oberth/keep/a': non-directory in the way", "non-directory in the way"},
		{"fatal: Unable to create '/srv/cache/widget.git/packed-refs.lock': File exists.", "lock file exists"},
		{"error: unable to write file: No space left on device", "no space left on device"},
		{"error: unable to write file: Disk quota exceeded", "disk quota exceeded"},
		{"fatal: Out of memory, malloc failed", "out of memory"},
		{"error: unable to create temporary file: Read-only file system", "read-only file system"},
		{"error: open(/srv/cache/widget.git/HEAD): Permission denied", "permission denied"},
		{"fatal: cannot open '/srv/cache/widget.git/FETCH_HEAD': No such file or directory", "no such file or directory"},
		{"the forge evidence was superseded", "the forge evidence was superseded"},
		{"fatal: Could not read from remote repository.", "remote read failed"},
		{"fatal: something no class names", "unclassified native failure"},
	} {
		t.Run(tc.class, func(t *testing.T) {
			for _, owned := range []bool{false, true} {
				var logs []string
				c := &Cache{config: Config{Log: func(_, detail string) { logs = append(logs, detail) }}}
				remote := &Remote{repository: "origin/team/widget"}
				if owned {
					owner := gitport.PromotionFailure{Repository: remote.repository, Source: strings.Repeat("a", 40), Stage: "policy read"}
					owner.Report = func(err *gitport.UnavailableError) { logs = append(logs, owner.Diagnostic(err).Error()) }
					remote.promotionFailure = &owner
				}
				detail := &nativeDetail{}
				_, _ = detail.Write([]byte(tc.answer + "\nhttps://user:credential-SENTINEL@forge.example/repo"))
				_ = c.commandFailure(command{remote: remote, args: []string{"push"}}, detail, errors.New("exit status 128"))
				want := "cause=" + tc.class
				if owned {
					want = `cause="` + tc.class + `"`
				}
				if len(logs) != 1 || !strings.HasSuffix(logs[0], want) || strings.Contains(logs[0], "SENTINEL") {
					t.Fatalf("answer %q logged %q; want only class %q", tc.answer, logs, tc.class)
				}
			}
		})
	}
}
