package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Release measurements must include serverLogs.Usage and its durable protection
// read. REL_LOG_TIMING repeats the same real reads; limit97c.py judges the samples.
func TestReleaseLogReadTiming(t *testing.T) {
	for _, scale := range []int{1, 10} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) { releaseLogReadTiming(t, scale) })
	}
}

func releaseLogReadTiming(t *testing.T, scale int) {
	t.Helper()
	f := newPurgeComposition(t, false, false, false)
	f.run = retainedPassedRun(t, f, "12341234123412341234123412341234", 16)
	seedReleaseLogHistory(t, f, scale)
	reader := serverLogs{owner: &serverOwners{c: &composition{store: f.db.Store, logs: f.logs, clock: serverClock{Now: purgeStoreOptions().Clock}}}}
	saveReaderStep(t, reader, f.run, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepPassed})
	captureReaderContainers(t, reader, f.run)
	svc := failedMainLogService(t, reader)
	t.Cleanup(func() { archiveTestOK(t, svc.Shutdown(context.Background())) })
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Scope: []string{"origin"}}}
	want, err := f.db.LogProtection(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	reads := map[string]func(){
		"run_get": func() {
			get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: f.run.ID})
			archiveTestOK(t, err)
			out, err := get(t.Context())
			archiveTestOK(t, err)
			if out.LogUsage == nil || out.LogUsage.ProtectionReason != want || out.LogUsage.Body.Logical == 0 {
				t.Fatal("run get omitted real log usage")
			}
		},
		"run_logs": func() {
			logs, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build"})
			archiveTestOK(t, err)
			out, err := logs(t.Context())
			archiveTestOK(t, err)
			if out.Content != "main output\n" || out.Usage == nil || out.Usage.ProtectionReason != want {
				t.Fatal("real log read lost output or usage", out)
			}
		},
	}
	samples := map[string][]float64{}
	count := 1
	if os.Getenv("REL_LOG_TIMING") != "" {
		count = 20
	}
	for name, read := range reads {
		read()
		for range count {
			start := time.Now() //nolint:forbidigo // Release measurement; judged externally, no wall-time assertion.
			read()
			samples[fmt.Sprintf("%s_%d_deliveries", name, 604*scale)] = append(samples[fmt.Sprintf("%s_%d_deliveries", name, 604*scale)], float64(time.Since(start))/1e6) //nolint:forbidigo // Release sample, not a timing window.
		}
	}
	body, err := json.Marshal(samples)
	archiveTestOK(t, err)
	t.Logf("RELEASE_LOG_SAMPLES %s", body)
}

func seedReleaseLogHistory(t *testing.T, f purgeComposition, scale int) {
	t.Helper()
	ctx := t.Context()
	// All fixture values are invented. The current landing shares its branch
	// with 10x history; unrelated promotion sources must not add per-read work.
	_, err := f.db.sql.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO publications(id,repo_id,status,value)
 SELECT printf('timing-delivery-%d',i),?,'delivered',json_object('ref',?,'object_sha',printf('%040d',i),
 'commit_sha',printf('%040d',i),'updated_at','2026-01-01T00:00:00Z') FROM n`, 604*scale-1, f.run.RepositoryID, f.run.Ref)
	archiveTestOK(t, err)
	_, err = f.db.sql.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO promotions(id,repo_id,revision,status,caller,value)
 SELECT printf('timing-promotion-%d',i),?,1,'passed','{}',json_object('source_run_id',printf('absent-%d',i),'reason',?) FROM n`, 100*scale, f.run.RepositoryID, strings.Repeat("p", 1500))
	archiveTestOK(t, err)
	_, err = f.db.sql.ExecContext(ctx, `INSERT INTO promotions(id,repo_id,revision,status,caller,value)
 VALUES('timing-landing',?,1,'passed','{}',json_object('source_run_id',?,'target_ref',?,'result_sha',?))`, f.run.RepositoryID, f.run.ID, f.run.Ref, f.run.ObjectSHA)
	archiveTestOK(t, err)
	_, err = f.db.sql.ExecContext(ctx, `INSERT INTO publications(id,repo_id,run_id,status,value)
 VALUES('timing-current',?,?,'delivered',json_object('promotion_id','timing-landing','ref',?,'object_sha',?,'commit_sha',?,'updated_at',?))`, f.run.RepositoryID, f.run.ID, f.run.Ref, f.run.ObjectSHA, f.run.ObjectSHA, purgeStoreOptions().Clock().UTC().Format(time.RFC3339Nano))
	archiveTestOK(t, err)
	var deliveries int
	archiveTestOK(t, f.db.sql.QueryRowContext(ctx, `SELECT count(*) FROM publications WHERE status='delivered'`).Scan(&deliveries))
	if deliveries != 604*scale {
		t.Fatal("release fixture delivery count", deliveries)
	}
	// Pin that a real usage call sees exactly the store's answer.
	want, err := f.db.LogProtection(ctx, f.run.ID)
	archiveTestOK(t, err)
	t.Logf("deliveries=%d promotions=%d protection=%q", deliveries, 100*scale+1, want)
}
