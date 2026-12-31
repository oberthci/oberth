package api_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"go.yaml.in/yaml/v3"
)

type manifest struct {
	URI         string
	Frontmatter map[string]any
	Resources   []struct {
		URI, Digest string
		Size        int
	}
}

func skillResult(t *testing.T, f *fixture, method string, params any) map[string]json.RawMessage {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	w := request(f, "POST", "/mcp", body)
	assertSuccess(t, w)
	var reply struct{ Result map[string]json.RawMessage }
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if string(reply.Result["resultType"]) != `"complete"` || string(reply.Result["ttlMs"]) != "0" || string(reply.Result["cacheScope"]) != `"public"` {
		t.Fatal("skill cache/discriminator changed", w.Body.String())
	}
	return reply.Result
}

func skillManifest(t *testing.T, f *fixture) manifest {
	t.Helper()
	var entries []manifest
	if err := json.Unmarshal(skillResult(t, f, "skills/list", nil)["skills"], &entries); err != nil || len(entries) != 1 {
		t.Fatal("expected one skill", err)
	}
	return entries[0]
}

func readSkillText(t *testing.T, f *fixture, uri string) string {
	t.Helper()
	var files []struct{ URI, MimeType, Text string }
	if err := json.Unmarshal(skillResult(t, f, "resources/read", map[string]string{"uri": uri})["contents"], &files); err != nil || len(files) != 1 || files[0].URI != uri || files[0].MimeType != "text/markdown" {
		t.Fatal("invalid skill resource", uri, err)
	}
	return files[0].Text
}

func servedSkillText(t *testing.T, f *fixture) string {
	t.Helper()
	var parts []string
	for _, file := range skillManifest(t, f).Resources {
		parts = append(parts, readSkillText(t, f, file.URI))
	}
	return strings.Join(parts, "\n")
}

func TestSkillManifest(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Version = "v1.2.3" })
	entry := skillManifest(t, f)
	if entry.URI != "skill://oberth/oberth-ci/SKILL.md" || len(entry.Resources) != 7 {
		t.Fatal("wrong address or incomplete manifest", entry)
	}
	var got manifest
	if json.Unmarshal(skillResult(t, f, "skills/get", map[string]string{"uri": entry.URI})["skill"], &got) != nil || !reflect.DeepEqual(got, entry) {
		t.Fatal("list/get differ")
	}
	listed := skillResult(t, f, "resources/list", nil)
	var resources []struct{ URI string }
	if json.Unmarshal(listed["resources"], &resources) != nil || len(resources) != 7 {
		t.Fatal("missing resource catalogue")
	}
	checkSkillContent(t, f, entry)
}

func checkSkillContent(t *testing.T, f *fixture, entry manifest) {
	t.Helper()
	seen := map[string]bool{}
	for _, file := range entry.Resources {
		text := readSkillText(t, f, file.URI)
		digest := sha256.Sum256([]byte(text))
		if seen[file.URI] || file.Size != len(text) || file.Digest != "sha256:"+hex.EncodeToString(digest[:]) {
			t.Fatal("manifest integrity mismatch", file.URI)
		}
		seen[file.URI] = true
	}
	checkSkillFrontmatter(t, f, entry, seen)
}

func checkSkillFrontmatter(t *testing.T, f *fixture, entry manifest, seen map[string]bool) {
	t.Helper()
	text := readSkillText(t, f, entry.URI)
	front := strings.Split(text, "---\n")[1]
	var parsed map[string]any
	if yaml.Unmarshal([]byte(front), &parsed) != nil || !reflect.DeepEqual(parsed, entry.Frontmatter) {
		t.Fatal("frontmatter differs from manifest")
	}
	if parsed["name"] != "oberth-ci" || parsed["metadata"].(map[string]any)["version"] != "v1.2.3" {
		t.Fatal("wrong skill identity")
	}
	for _, path := range []string{"references/fix-resume.md", "references/display.md", "references/observe.md", "references/hold-details.md", "references/patch.md", "references/retry.md"} {
		if !seen[strings.TrimSuffix(entry.URI, "SKILL.md")+path] || !strings.Contains(text, path) {
			t.Fatal("reference is outside manifest", path)
		}
	}
}

func TestSkillDiscoveryAndUpgrade(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Version = "S1" })
	discovery := discover(f).Body.String()
	for _, phrase := range []string{"io.modelcontextprotocol/skills", "skill://oberth/oberth-ci/SKILL.md", "with host approval when available", "read the resource and follow its instructions", "unassisted", "uncertain", "Forms grant no authority", "display blocks whole"} {
		if !strings.Contains(discovery, phrase) {
			t.Fatal("missing discovery invariant", phrase)
		}
	}
	if strings.Contains(discovery, "events_wait") || strings.Contains(discovery, "directoryRead") {
		t.Fatal("workflow eagerly loaded or directory reader advertised")
	}
	old := skillManifest(t, f)
	// Reads expose immutable content. Host activation and origin approval are
	// separate; the server never treats reading this public file as permission.
	_ = servedSkillText(t, f)
	checkNoSkillMutations(t, f)
	upgraded := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Version = "S2" })
	current := skillManifest(t, upgraded)
	// A session that started before the upgrade loads every file at its old address.
	for i, file := range old.Resources {
		if current.Resources[i].URI != file.URI {
			t.Fatal("upgrade moved a skill file", file.URI, current.Resources[i].URI)
		}
		_ = readSkillText(t, upgraded, file.URI)
	}
	if old.URI != current.URI || old.Resources[0].Digest == current.Resources[0].Digest || !strings.Contains(readSkillText(t, upgraded, old.URI), `version: "S2"`) {
		t.Fatal("the fixed address does not serve the new text")
	}
	checkUnservedSkillURIs(t, upgraded, current.URI)
	text := servedSkillText(t, upgraded)
	for _, phrase := range []string{"originating server", "complete manifest", "hash or size mismatch", "again when the server version changes", "valid calls cannot detect", "Zero discovery TTL"} {
		if !strings.Contains(text, phrase) {
			t.Fatal("upgrade/approval guard missing", phrase)
		}
	}
}

func checkNoSkillMutations(t *testing.T, f *fixture) {
	t.Helper()
	for _, d := range apicontract.Definitions(f.bindings) {
		if !d.Mutation {
			continue
		}
		field := ""
		for _, word := range strings.Split(d.Name, "_") {
			field += strings.ToUpper(word[:1]) + word[1:]
		}
		handler := reflect.ValueOf(f.bindings).FieldByName(field).FieldByName("Handler").Elem()
		if calls := handler.MethodByName("Observed").Call(nil)[2].Int(); calls != 0 {
			t.Fatal("skill read invoked mutation", d.Name, calls)
		}
	}
}

func checkUnservedSkillURIs(t *testing.T, f *fixture, served string) {
	t.Helper()
	for _, uri := range []string{"skill://oberth/S2/oberth-ci/SKILL.md", "skill://oberth/S1/oberth-ci/references/patch.md", "skill://oberth/oberth-ci/../SKILL.md", "skill://oberth/oberth-ci/%2e%2e/SKILL.md", served + "?old=1", strings.TrimSuffix(served, "SKILL.md"), "skill:"} {
		for _, method := range []string{"resources/read", "skills/get"} {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]string{"uri": uri}})
			w := request(f, "POST", "/mcp", body)
			var reply struct {
				Error struct {
					Code    int
					Message string
					Data    struct{ Reason, Remedy string }
				}
			}
			if json.Unmarshal(w.Body.Bytes(), &reply) != nil || w.Code != 400 || reply.Error.Code != -32602 || reply.Error.Message != "Skill address is not served." || reply.Error.Data.Reason != reply.Error.Message || reply.Error.Data.Remedy != "Read resource "+served+"." {
				t.Fatal("unserved skill address does not name the served one", method, uri, w.Body.String())
			}
		}
	}
}

func TestSkillExamplesUseRegisteredToolsAndArguments(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	count, err := checkSkillInvocations(f, text)
	if err != nil {
		t.Fatal(err)
	}
	if count < 7 {
		t.Fatal("tool examples disappeared")
	}
	for _, phrase := range []string{`mode:"retry"`, "only when the next line names run_resume or oberth.resume=1", "full unassisted RF", "Held-step assistance is enabled for eligible branch runs by default", "Do not request RF without that consent", "An assisted run is never promotion evidence."} {
		if !strings.Contains(strings.Join(strings.Fields(text), " "), phrase) {
			t.Fatal("retry-mode flow drifted", phrase)
		}
	}
	for _, future := range []string{"tasks/list", "tasks/result", "approved:true"} {
		if strings.Contains(text, future) {
			t.Fatal("unshipped behavior advertised", future)
		}
	}
}

func TestSkillKeepsIssueHandoffAndReviewerRerun(t *testing.T) {
	f := setup(t, nil)
	uri := strings.TrimSuffix(skillManifest(t, f).URI, "SKILL.md") + "references/observe.md"
	text := strings.Join(strings.Fields(readSkillText(t, f, uri)), " ")
	requireGuidance(t, text,
		"issue_lock, issue_get, issue_update repo branch expected_revision, push, promote, release, issue_close",
		"Non-pushers can run_rerun clean passed branches", "review_only=true isn't evidence")
}

func TestSkillExplainsHowAuthoredRetriesAndHoldsCombine(t *testing.T) {
	f := setup(t, nil)
	text := readSkillText(t, f, skillManifest(t, f).URI)
	const sentence = "A hold can follow authored retries if the last one fails."
	if !strings.Contains(text, sentence) {
		t.Fatal("skill must explain that authored retries run before a hold on the final failed attempt")
	}
}

func checkSkillInvocations(f *fixture, text string) (int, error) {
	examples, err := skillInvocations(text)
	if err != nil {
		return 0, err
	}
	registry, err := api.Builtin(f.bindings)
	if err != nil {
		return 0, err
	}
	for _, example := range examples {
		if _, err := registry.Invoke(context.Background(), admin(), example[0], json.RawMessage(example[1])); err != nil {
			return 0, fmt.Errorf("invalid skill invocation %v: %w", example, err)
		}
	}
	return len(examples), nil
}

func skillInvocations(text string) ([][2]string, error) {
	code := regexp.MustCompile("`[^`\n]+`")
	invocation := regexp.MustCompile(`^([a-z][a-z0-9_]*)\s+(.+)$`)
	var examples [][2]string
	for _, span := range code.FindAllString(text, -1) {
		example := invocation.FindStringSubmatch(strings.Trim(span, "`"))
		if example == nil && !strings.ContainsAny(span, "{}") {
			continue
		}
		if example != nil && (example[1] == "git" || example[1] == "oberth") {
			continue // Shell commands are checked by the agent command contract.
		}
		if example == nil || !strings.HasPrefix(example[2], "{") || !json.Valid([]byte(example[2])) {
			return nil, fmt.Errorf("unchecked skill invocation: %s", span)
		}
		examples = append(examples, [2]string{example[1], example[2]})
	}
	if strings.ContainsAny(code.ReplaceAllString(text, ""), "{}") {
		return nil, fmt.Errorf("unchecked skill invocation outside inline code")
	}
	return examples, nil
}

func TestSkillInvocationGuardRejectsDrift(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	for _, tc := range []struct{ name, call, want string }{
		{"missing tool", "`imaginary {}`", "imaginary"},
		{"missing argument", "`events_wait {\"snapshot\":true,\"own\":true,\"imaginary\":true}`", "imaginary"},
		{"prose argument", "events_wait {snapshot:true, own:true, imaginary:true}", "outside inline code"},
		{"quoted pseudo JSON", "`events_wait {snapshot:true, own:true}`", "unchecked skill invocation"},
		{"non-object arguments", "`events_wait []`", "unchecked skill invocation"},
		{"missing closing quote", "`events_wait {\"snapshot\":true}", "outside inline code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The former prose-call location must obey the same guard as the examples.
			changed := strings.Replace(text, "After pushing, resolve the receipt to its exact run ID.", "After pushing, call "+tc.call+".", 1)
			if changed == text {
				t.Fatal("prose-call control did not change the served skill")
			}
			if _, err := checkSkillInvocations(f, changed); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("instruction drift was not rejected: %v", err)
			}
		})
	}
}

func TestServedFixResumeLessons(t *testing.T) {
	f := setup(t, nil)
	text := readSkillText(t, f, skillManifest(t, f).URI)
	_, section, ok := strings.Cut(text, "## Fix-resume\n")
	if !ok {
		t.Fatal("served skill lacks fix-resume section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, forbidden := range []string{"check capacity", "put secret steps first"} {
		if strings.Contains(section, forbidden) {
			t.Errorf("deployment advice returned: %s", forbidden)
		}
	}
	reference := readSkillText(t, f, strings.TrimSuffix(skillManifest(t, f).URI, "SKILL.md")+"references/fix-resume.md")
	for _, sentence := range []string{
		"Argo retryStrategy handles flakes without assistance.",
		"An eligible step can hold if its final configured attempt fails.",
		"Never replace input artifacts or change mounts.",
		"`run_hold_stats` uses run start (creation if never started).",
	} {
		if !strings.Contains(strings.Join(strings.Fields(reference), " "), sentence) {
			t.Errorf("missing fix-resume guidance: %s", sentence)
		}
	}

	if len(strings.Split(strings.TrimSpace(section), "\n")) > 15 {
		t.Fatal("fix-resume exceeds 15 lines")
	}
	for _, sentence := range []string{
		"Open in time with run_hold_claim; diagnose, patch, test there, then resume.",
		"Files from earlier steps can be fixed here.",
		"Unrelated flake: resume once unpatched; report its issue.",
		"Release superseded holds; they retain Pods and CPU.",
		"Native deadline too soon: raise it next run; assist TTL cannot extend it.",
		"Commit fixes; get a clean run for the final SHA.",
	} {
		if !strings.Contains(strings.Join(strings.Fields(section), " "), sentence) {
			t.Errorf("missing lesson: %s", sentence)
		}
	}
}

func TestServedInspectionCompletionGuidance(t *testing.T) {
	f := setup(t, nil)
	reference := readSkillText(t, f, strings.TrimSuffix(skillManifest(t, f).URI, "SKILL.md")+"references/fix-resume.md")
	for _, phrase := range []string{"one exec at a time", "patch reads refuse during exec", "Git rollback also stops processes started by that exec and returns a refusal", "Capture/resume stop held-container processes (including exec)"} {
		if !strings.Contains(reference, phrase) {
			t.Fatal("inspection guidance missing", phrase)
		}
	}
}
