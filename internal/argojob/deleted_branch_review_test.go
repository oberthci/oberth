package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/clock"
)

type rvRefusedPatch struct {
	*fake.Workflows
	attempts int
}

func (f *rvRefusedPatch) Patch(context.Context, argojob.PatchRequest) (*wf.Workflow, error) {
	f.attempts++
	return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "workflows"}, f.Object.Name, errors.New("permanent admission refusal"))
}
func TestRVDeletedStopPermanentRefusalIsBounded(t *testing.T) {
	s, c, n, d := deletedBranchFixture(t)
	_, err := s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	native := &rvRefusedPatch{Workflows: n}
	c.Workflows, c.Cache = native, &fake.Cache{WorkflowObject: n.Object}
	var log bytes.Buffer
	c.Logger = slog.New(slog.NewTextHandler(&log, nil))
	e := newTestExecutor(t, c)
	defer e.RVShutdownForTest()
	r, err := s.Run(t.Context(), "deleted-run")
	compositionOK(t, err)
	_, _, err = e.Find(t.Context(), r)
	compositionOK(t, err)
	for range 12 {
		e.ProcessForTest(t.Context(), n.Object.Name)
	}
	if native.attempts != 1 {
		t.Fatalf("permanent forbidden PATCH attempted %d times; queue retries=%d; no bounded refusal", native.attempts, e.ChildRetriesForTest(n.Object.Name))
	}
	steps, err := s.Steps(t.Context(), r.ID)
	compositionOK(t, err)
	if len(steps) == 0 || strings.Count(log.String(), "native observation failed") != 1 {
		t.Fatal("refused stop blocked progress or repeated its diagnostic", steps, log.String())
	}
	c.Cache.(*fake.Cache).Changed(n.Object.Name)
	e.ProcessForTest(t.Context(), n.Object.Name)
	if native.attempts != 2 {
		t.Fatal("new native notification did not retry the refusal", native.attempts)
	}
}

type rvHistory struct {
	recoveredOwner
	rows  []stateport.Run
	reads int
}

func (s *rvHistory) Runs(_ context.Context, q stateport.RunFilter) ([]stateport.Run, error) {
	if q.Status != stepmodel.RunCancelled {
		return nil, nil
	}
	start := 0
	if q.Cursor != "" {
		for i := range s.rows {
			if s.rows[i].ID == q.Cursor {
				start = i + 1
				break
			}
		}
	}
	return s.rows[start:min(start+q.Limit, len(s.rows))], nil
}
func (s *rvHistory) Run(_ context.Context, id string) (stateport.Run, error) {
	s.reads++
	for _, r := range s.rows {
		if r.ID == id {
			return r, nil
		}
	}
	panic(id)
}
func (s *rvHistory) Steps(context.Context, string) ([]stepmodel.RunStep, error) { return nil, nil }

type rvDownNative struct {
	argojob.Workflows
	gets int
}

func (n *rvDownNative) Get(ctx context.Context, _ string, _ meta.GetOptions) (*wf.Workflow, error) {
	n.gets++
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestRVHistoricalDeletedRecoveryCost(t *testing.T) {
	s, c, _, d := deletedBranchFixture(t)
	_, err := s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	seed, err := s.Run(t.Context(), "deleted-run")
	compositionOK(t, err)
	history := &rvHistory{recoveredOwner: s}
	for i := range 1000 {
		r := seed.Clone()
		r.ID = fmt.Sprintf("old-%04d", i)
		r.Admission.RunID = r.ID
		r.Origin.WorkflowName = "wf-" + r.ID
		r.FinishedAt = new(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
		history.rows = append(history.rows, r)
	}
	synctest.Test(t, func(t *testing.T) {
		native := &rvDownNative{}
		c.Runs, c.Progress, c.Workflows, c.Cache = history, nil, native, &fake.Cache{}
		c.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		e := newTestExecutor(t, c)
		defer e.RVShutdownForTest()
		timer := clock.RealClock{}
		started := timer.Now()
		compositionOK(t, e.RecoverChildrenForTest(t.Context()))
		for _, r := range history.rows {
			e.ProcessForTest(t.Context(), r.Origin.WorkflowName)
		}
		elapsed := timer.Since(started)
		if native.gets > 0 || history.reads > 0 {
			t.Fatalf("1000 old ended rows restored=%d native GETs=%d first observation pass=%s simulated time", history.reads, native.gets, elapsed)
		}
	})
}
