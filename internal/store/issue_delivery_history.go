package store

import (
	"maps"

	"github.com/oberthci/oberth/internal/model"
)

// Retain only the receipt metadata needed by history, alongside delivery facts.
const deliveryHistoryFields = `coalesce(nullif(json_extract(d.value,'$.updated_at'),'0001-01-01T00:00:00Z'),json_extract(d.value,'$.created_at'),'0001-01-01T00:00:00Z'),coalesce(json_extract(d.value,'$.actor'),''),coalesce(json_extract(d.value,'$.release.tag'),'')`

func (st *evidenceState) records() ([]model.Promotion, []model.Publication) {
	promotions := make([]model.Promotion, 0, len(st.promotions))
	for _, p := range st.promotions {
		promotions = append(promotions, model.Promotion{IssueIDs: p.issues, ID: p.id, Repo: p.repo, SourceRef: p.ref, TargetRef: p.target, ResultSHA: p.result, BaseSHA: p.base, SourceSHA: p.source, Status: model.PromotionPassed})
	}
	publications := make([]model.Publication, 0, len(st.receipts))
	for id, d := range st.receipts {
		v := model.Publication{ID: id, Repo: d.repo, PromotionID: d.promotion, Ref: d.ref, ObjectSHA: d.commit, CommitSHA: new(d.commit), Status: model.PublicationDelivered, UpdatedAt: d.at, Actor: d.actor}
		if p := st.promotions[d.promotion]; p != nil {
			v.Repo = p.repo
		}
		if d.release != "" {
			v.Release = &model.ReleaseReceipt{CommitSHA: d.release, Tag: d.tag}
		}
		publications = append(publications, v)
	}
	return promotions, publications
}

func (st *evidenceState) projection() *repositoryEvidence {
	promotions, publications := st.records()
	return &repositoryEvidence{since: st.since, head: st.head, loaded: maps.Clone(st.loaded), dates: deliveryDates(st.promotions, st.receipts), history: model.IssueDeliveryHistory(promotions, publications)}
}
