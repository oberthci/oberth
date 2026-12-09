package main

import (
	"context"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/store"
	"reflect"
	"slices"
	"testing"
)

func TestRetentionPreservesLiveDependenciesAfterCandidateSnapshot(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"publication", "promotion", "link", "retry", "resume", "carried-resume", "obligation", "inspection"} {
		t.Run(kind, func(t *testing.T) {
			f := newPurgeComposition(t, false, false, kind == "resume" || kind == "carried-resume")
			logs := f.logs
			candidates, err := f.db.LogRetentionCandidates(t.Context())
			archiveTestOK(t, err)
			if !reflect.DeepEqual(candidates, []string{f.run.ID}) {
				t.Fatal("fixture not a retention candidate", candidates)
			}
			switch kind {
			case "obligation":
				_, err = f.db.sql.ExecContext(t.Context(), `INSERT INTO obligations VALUES('run','cancel',1,'pending','operator')`)
			case "inspection":
				_, err = f.db.sql.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES('run',1,'build','operator','uid','node','pod',1,'now','open')`)
			default:
				archiveTestOK(t, compositionProtection(t, f, kind)())
			}
			archiveTestOK(t, err)
			reason, err := f.db.LogProtection(t.Context(), f.run.ID)
			archiveTestOK(t, err)
			current, err := f.db.LogRetentionCandidates(t.Context())
			archiveTestOK(t, err)
			if reason == "archive eligibility unknown" || slices.Contains(current, f.run.ID) {
				t.Fatal("protected archive still applies trim pressure", kind, reason, current)
			}
			// Return the snapshot taken before the dependency was admitted.
			logs.BindRetention(1, func(context.Context) ([]string, error) { return candidates, nil })
			if err := logs.EnforceRetention(t.Context()); err == nil {
				t.Fatal("protected trim was authorized")
			}
			body, meta, err := logs.Read(t.Context(), f.run.ID, runlog.ReadRequest{})
			archiveTestOK(t, err)
			if string(body) != "archive bytes\n" || meta.Reason == "log trimmed" {
				t.Fatal("protected archive lost bytes", reason, string(body), meta)
			}
		})
	}
}

func TestTrimFenceSurvivesRestartBeforeUnlink(t *testing.T) {
	f := newPurgeComposition(t, false, false, true)
	logs := f.logs
	proof, err := f.db.BeginArchiveTrim(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if proof == nil {
		t.Fatal("trim not authorized")
	}
	archiveTestOK(t, f.db.Close())
	reopened, err := store.Open(t.Context(), f.db.path, purgeStoreOptions())
	archiveTestOK(t, err)
	defer func() { archiveTestOK(t, reopened.Close()) }()
	f.db.Store = reopened
	if err := compositionProtection(t, f, "resume")(); publicerr.Classify(err).Code() != publicerr.Conflict {
		t.Fatal("restart lost trim fence", err)
	}
	logs.BindArchiveOwner(reopened)
	logs.BindRetention(1, reopened.LogRetentionCandidates)
	archiveTestOK(t, logs.EnforceRetention(t.Context()))
	body, meta, err := logs.Read(t.Context(), f.run.ID, runlog.ReadRequest{})
	archiveTestOK(t, err)
	if len(body) != 0 || meta.Reason != "log trimmed" {
		t.Fatal("authorized trim was not completed", string(body), meta)
	}
}
