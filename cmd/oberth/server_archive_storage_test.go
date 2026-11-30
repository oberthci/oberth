package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/storetest"
)

func acceptStorageProbe(t *testing.T, db *store.Store) string {
	t.Helper()
	_, r := realServerLogReader(t)
	storetest.Repository(t, db)
	a := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	ci := model.CIRequest{ReceiveID: "storage-probe", Repo: r.Repo, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Trigger: model.TriggerBranch, Actor: a}
	accepted, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: sealLogView(t, r.Admission.Clone())}}})
	archiveTestOK(t, err)
	return accepted.Runs[0].ID
}

func sealLogView(t *testing.T, v admissioncontract.PreparedView) *admissioncontract.PreparedAdmission {
	t.Helper()
	p, err := admissioncontract.Seal(v)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
