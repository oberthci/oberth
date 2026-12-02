package store

import (
	"errors"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"
)

func TestTrimDependencyAdmissionConcurrentWinners(t *testing.T) {
	for _, kind := range []string{"publication", "retry", "promotion", "link", "resume", "carried-resume", "reopen"} {
		for _, winner := range []string{"protection", "trim"} {
			t.Run(kind+"/"+winner, func(t *testing.T) { checkTrimConcurrentWinner(t, kind, winner) })
		}
	}
}

func checkTrimConcurrentWinner(t *testing.T, kind, winner string) {
	t.Helper()
	f := newPurgeStateFixture(t, kind == "resume" || kind == "carried-resume")
	protect := purgeStateProtection(t, f, kind)
	paused, release := make(chan struct{}), make(chan struct{})
	point := "trim.before-acquire"
	if winner == "trim" {
		point = "trim.after-fence"
	}
	f.db.purgeFault = func(at string) error {
		if at == point {
			close(paused)
			<-release
		}
		return nil
	}
	type result struct {
		proof *logcontract.ArchiveProof
		err   error
	}
	trimmed := make(chan result, 1)
	go func() { proof, err := f.db.BeginArchiveTrim(t.Context(), f.run.ID); trimmed <- result{proof, err} }()
	<-paused
	protected := make(chan error, 1)
	if winner == "protection" {
		protected <- protect()
	} else {
		go func() { protected <- protect() }()
	}
	close(release)
	trim, protectionErr := <-trimmed, <-protected
	f.db.purgeFault = nil
	if winner == "protection" {
		requireOK(t, protectionErr)
		if trim.err == nil && trim.proof != nil {
			t.Fatal("trim crossed accepted protection")
		}
	} else {
		requireOK(t, trim.err)
		if trim.proof == nil || protectionErr == nil {
			t.Fatal("dependency crossed committed trim fence", trim, protectionErr)
		}
	}
}

func TestTrimFenceRollsBackOnFailure(t *testing.T) {
	f := newPurgeStateFixture(t, true)
	injected := errors.New("commit interrupted")
	f.db.purgeFault = func(at string) error {
		if at == "trim.after-fence" {
			return injected
		}
		return nil
	}
	proof, err := f.db.BeginArchiveTrim(t.Context(), f.run.ID)
	if !errors.Is(err, injected) || proof != nil {
		t.Fatal("failed trim returned authority", proof, err)
	}
	f.db.purgeFault = nil
	requireOK(t, purgeStateProtection(t, f, "resume")())
}

func TestTrimFenceAllowsFactsAfterCompletedPurge(t *testing.T) {
	f := newPurgeStateFixture(t, false)
	proof, err := f.db.BeginArchiveTrim(t.Context(), f.run.ID)
	requireOK(t, err)
	if proof == nil {
		t.Fatal("trim not authorized")
	}
	requireCode(t, purgeStateProtection(t, f, "publication")(), publicerr.Conflict)
	f.transfer(t)
	f.finish(t)
	requireOK(t, purgeStateProtection(t, f, "publication")())
	if _, err := f.db.ReopenArchive(t.Context(), f.run.ID); err == nil {
		t.Fatal("completed purge reopened trimmed logs")
	}
}
