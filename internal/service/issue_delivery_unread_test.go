package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type unreadableDeliveryStore struct {
	service.IssueStore
	fail bool
}

func (s unreadableDeliveryStore) IssueDelivery(_ context.Context, _ stateport.IssueScope, ids []int64) (map[int64]string, error) {
	if s.fail {
		return nil, errors.New("delivery unavailable")
	}
	return map[int64]string{ids[0]: "unknown"}, nil
}

func TestUnreadableIssueDeliveryIsUnknown(t *testing.T) {
	for _, fail := range []bool{false, true} {
		p := people(t)
		v, noCode := evidenceIssue(t, p, repository), createTask(t, p, "origin", "no code")
		p.f.c.People.Issues = unreadableDeliveryStore{p.state, fail}
		p.f.restart(t)
		get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
		if one, err := execute(t.Context(), get, err); err != nil || one.Delivery != "unknown" {
			t.Fatal(fail, one.Delivery, err)
		}
		many, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{v.ID, noCode.ID}})
		page, err := execute(t.Context(), many, err)
		// An issue without code has no delivery, which differs from an unread one.
		if err != nil || page.Issues[0].Issue.Delivery != "unknown" || page.Issues[1].Issue.Delivery != "" {
			t.Fatal(fail, page, err)
		}
	}
}
