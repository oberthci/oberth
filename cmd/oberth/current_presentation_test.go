package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestEndedPromotionStatusDoesNotAnnounceWaiting(t *testing.T) {
	b := fake.Bindings()
	b.PromoteStatus.Handler = &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Value: apicontract.PromotionWaitResult{Promotion: &model.Promotion{ID: "promotion1", Status: model.PromotionPassed}}}
	a, out, diag := fixture(t, b)
	if code := a.run(t.Context(), []string{"promote", "status", "promotion1"}); code != 0 || strings.Contains(strings.ToLower(diag.String()), "waiting") || !strings.Contains(out.String(), "passed") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestPublicationListNamesPublications(t *testing.T) {
	b := fake.Bindings()
	b.PublicationList.Handler = &fake.Handler[apicontract.PublicationListArgs, apicontract.PublicationPage]{Value: apicontract.PublicationPage{Publications: []model.Publication{{ID: "publication:one", Ref: "refs/heads/topic", Status: model.PublicationDelivered}, {ID: "deletion:two", Ref: "refs/heads/old", Status: model.PublicationFailed}}}}
	a, out, diag := fixture(t, b)
	if code := a.run(t.Context(), []string{"publication", "list"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	text := out.String()
	if strings.Contains(text, "Run ") || !strings.Contains(text, "Publication publication:one") || !strings.Contains(text, "Publication deletion:two") || len(strings.Split(strings.TrimSpace(text), "\n")) != 2 {
		t.Fatal(text)
	}
}
