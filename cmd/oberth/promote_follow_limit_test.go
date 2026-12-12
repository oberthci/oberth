package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPromoteObservationLimitKeepsSuccess(t *testing.T) {
	for _, reason := range []string{"Observation retention limit reached.", "Identity observation limit reached.", "Identity wait limit reached.", "Server wait limit reached."} {
		for _, mode := range []string{"text", "json"} {
			t.Run(reason+"/"+mode, func(t *testing.T) {
				checkPromoteObservationLimit(t, reason, mode)
			})
		}
	}
}

func checkPromoteObservationLimit(t *testing.T, reason, mode string) {
	t.Helper()
	b, sha := deliveredPromotionBindings()
	problem := publicerr.New(publicerr.Unavailable, reason, "3/1 used; next slot frees in ~9m.", nil)
	wait := &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{}
	// A successful timeout must not replace the durable promotion in JSON.
	wait.Run = func(context.Context) (apicontract.WaitResult, error) {
		if _, _, calls := wait.Observed(); calls == 1 {
			return apicontract.WaitResult{TimedOut: true}, nil
		}
		return apicontract.WaitResult{}, problem
	}
	b.CommitWait.Handler = wait
	app, out, diagnostic := fixture(t, b)
	args := []string{"promote", strings.Repeat("b", 40), "--repo", "project"}
	if mode == "json" {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal("completed promotion reported failure after follow refusal", code, out.String(), diagnostic.String())
	}
	command := "oberth commit wait --repo 'project' --sha '" + sha + "'"
	if mode == "json" {
		checkPromotionFollowJSON(t, out.Bytes(), sha, problem)
	} else {
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, want := range []string{"Promoted; CI following stopped.", "follow notice:", reason, problem.Remedy(), command} {
			if !strings.Contains(text, want) {
				t.Fatal("promotion lost success or follow notice", want, out.String())
			}
		}
	}
	if strings.Contains(out.String(), "oberth release") || strings.Contains(out.String()+diagnostic.String(), "Promotion failed.") {
		t.Fatal("unobserved CI claimed success or promotion claimed failure", out.String(), diagnostic.String())
	}
	inputs, _, calls := wait.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[1].SHA != sha {
		t.Fatal("follow retried a refusal or selected the wrong commit", inputs, calls)
	}
}

func checkPromotionFollowJSON(t *testing.T, raw []byte, sha string, problem *publicerr.Error) {
	t.Helper()
	var got struct {
		apicontract.PromotionWaitResult
		Status        string                                `json:"status"`
		FollowCommand string                                `json:"follow_command"`
		FollowNotice  struct{ Code, Reason, Remedy string } `json:"follow_notice"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal("invalid promotion JSON", err, string(raw))
	}
	if got.Promotion == nil || got.Publication == nil {
		t.Fatal("promotion JSON lost durable state", string(raw))
	}
	if got.Status != "promoted" || got.Promotion.ResultSHA != sha || got.Publication.Status != model.PublicationDelivered || got.TimedOut {
		t.Fatal("promotion JSON lost success", string(raw))
	}
	if got.FollowNotice.Code != string(publicerr.Unavailable) || got.FollowNotice.Reason != problem.Reason() || got.FollowNotice.Remedy != problem.Remedy() || got.FollowCommand != "oberth commit wait --repo 'project' --sha '"+sha+"'" {
		t.Fatal("promotion JSON lost success or follow notice", string(raw))
	}
}

func TestPromoteFollowNoticeDoesNotHideOtherFailures(t *testing.T) {
	for _, phase := range []string{"promote", "promote_status", "wait unavailable", "wait forbidden"} {
		t.Run(phase, func(t *testing.T) {
			b, _ := deliveredPromotionBindings()
			code, reason := publicerr.Unavailable, "Observation retention limit reached."
			if phase == "wait unavailable" {
				reason = "Server is restarting."
			}
			if phase == "wait forbidden" {
				code = publicerr.Forbidden
			}
			problem := publicerr.New(code, reason, "Read current state before retrying.", nil)
			switch phase {
			case "promote":
				b.Promote.Handler = &fake.Handler[apicontract.PromoteArgs, apicontract.PromoteResult]{Error: problem}
			case "promote_status":
				b.PromoteStatus.Handler = &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Error: problem}
			default:
				b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Error: problem}
			}
			app, out, diagnostic := fixture(t, b)
			if got := app.run(t.Context(), []string{"promote", strings.Repeat("b", 40), "--repo", "project"}); got != 1 || strings.Contains(out.String(), "Promoted;") || !strings.Contains(diagnostic.String(), reason) {
				t.Fatal("promotion notice hid a failure", got, out.String(), diagnostic.String())
			}
		})
	}
}

func deliveredPromotionBindings() (apicontract.Bindings, string) {
	b := fake.Bindings()
	sha := strings.Repeat("a", 40)
	b.Promote.Handler = &fake.Handler[apicontract.PromoteArgs, apicontract.PromoteResult]{Value: apicontract.PromoteResult{ID: "promotion", TestedRunID: "tested-run"}}
	b.PromoteStatus.Handler = &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Value: apicontract.PromotionWaitResult{Promotion: &model.Promotion{ID: "promotion", Status: model.PromotionPassed, ResultSHA: sha}, Publication: &model.Publication{ID: "publication:promotion", Status: model.PublicationDelivered}}}
	return b, sha
}
