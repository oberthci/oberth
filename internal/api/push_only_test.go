package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPushOnlyCredentialsKeepSamePolicy(t *testing.T) {
	for _, credential := range []string{"bearer", "certificate", "both"} {
		for _, origin := range []string{"", "https://direct.example", "https://web.example"} {
			t.Run(credential+"/"+origin, func(t *testing.T) { checkPushOnlyCredentials(t, credential, origin) })
		}
	}
}

func checkPushOnlyCredentials(t *testing.T, credential, origin string) {
	t.Helper()
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.BrowserOrigins = []string{"https://direct.example"}
		c.BearerBrowserOrigins = []string{"https://web.example"}
	})
	who := admin()
	who.Actor.Admin, who.Actor.Scope = false, []string{":push", "origin/team/widget"}
	f.auth.Set(who, nil)
	for _, tool := range []string{"run_get", "issue_get", "issue_append", "run_hold_list", "run_hold_exec", "run_resume", "run_patch", "run_cancel", "run_hold_abandon"} {
		w := pushOnlyCredentialRequest(f, credential, origin, tool)
		if credential != "bearer" && origin == "https://web.example" {
			if w.Code != 403 {
				t.Fatal("extra origin authorized certificate", w.Code)
			}
			continue
		}
		assertSuccess(t, w)
	}
	h := f.bindings.RunCancel.Handler.(*fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt])
	want := 1
	if credential != "bearer" && origin == "https://web.example" {
		want = 0
	}
	if _, _, calls := h.Observed(); calls != want {
		t.Fatal("push-only cancel did not reach ownership boundary", calls)
	}
}

func pushOnlyCredentialRequest(f *fixture, credential, origin, tool string) *httptest.ResponseRecorder {
	args := map[string]any{"id": "11111111"}
	switch tool {
	case "issue_get":
		args["id"] = 1
	case "issue_append":
		args["id"] = 1
		args["text"] = "progress"
	case "run_hold_abandon":
		args["category"] = "infra"
	case "run_hold_exec":
		args["step"] = "build"
		args["argv"] = []string{"pwd"}
		args["reason"] = "diagnose"
	case "run_resume":
		args["step"] = "build"
		args["pod_uid"] = "pod"
		args["hold_generation"] = 1
	}
	r := wireRequest("tools/call", map[string]any{"name": tool, "arguments": args})
	r.Header.Del("Authorization")
	if credential != "certificate" {
		r.Header.Set("Authorization", "Bearer valid")
	}
	if credential != "bearer" {
		r.TLS = reviewCertificate(f)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func assertPushOnlyRefusalID(t *testing.T, w *httptest.ResponseRecorder, id json.RawMessage) {
	t.Helper()
	payload, refused, _, err := apicontract.ToolPayloadForID(w.Body.Bytes(), id)
	var problem struct {
		Code string `json:"code"`
	}
	if err != nil || !refused || json.Unmarshal(payload, &problem) != nil || problem.Code != "forbidden" {
		t.Fatal("push-only control accepted", w.Code, w.Body.String(), err)
	}
}

func TestPushOwnershipToolsListedFromSharedPolicy(t *testing.T) {
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	c := admin()
	c.Actor.Admin = false
	c.Actor.Scope = []string{":push", "origin/team/widget"}
	listed := map[string]bool{}
	for _, m := range listTools(t, r, c) {
		listed[m.Name] = true
	}
	for _, name := range []string{"issue_get", "issue_append", "run_hold_list", "run_hold_exec", "run_resume", "run_patch", "run_get", "repo_list", "run_logs", "run_wait", "run_cancel", "run_hold_abandon"} {
		if !listed[name] {
			t.Error("push tool missing", name)
		}
	}
	for _, name := range []string{"issue_list", "issue_update", "secret_set", "uplink_add"} {
		if listed[name] {
			t.Error("unrelated push tool listed", name)
		}
	}
}

func TestPushTasksKeepSameOwnershipToolClass(t *testing.T) {
	f := setup(t, nil)
	c := admin()
	c.Actor.Admin = false
	c.Actor.Scope = []string{":push", "origin/team/widget"}
	f.auth.Set(c, nil)
	for _, name := range []string{"issue_get", "issue_append", "run_hold_list", "run_patch", "run_resume", "run_hold_abandon", "run_cancel", "issue_update"} {
		args := map[string]any{"id": "12345678"}
		if name == "issue_get" || name == "issue_append" || name == "issue_update" {
			args["id"] = 1
		}
		if name == "issue_append" {
			args["text"] = "progress"
		}
		if name == "run_hold_abandon" {
			args["category"] = "infra"
		}
		if name == "run_resume" {
			args["step"] = "build"
			args["pod_uid"] = "pod"
			args["hold_generation"] = 1
		}
		w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": args}, true)
		if name == "issue_update" {
			assertPushOnlyRefusalID(t, w, json.RawMessage("1"))
		} else {
			assertSuccess(t, w)
		}
	}
}
