package stepmodel

import "testing"

func TestNextCallCloneOwnsNestedArguments(t *testing.T) {
	next := NextCall("run_check", map[string]any{"repo": "origin/team/widget", "files": []any{map[string]any{"path": ".oberth/build.yaml", "content": "invented"}}})
	copy := next.Clone()
	next.Arguments["repo"] = "origin/team/changed"
	next.Arguments["files"].([]any)[0].(map[string]any)["content"] = "changed"
	if copy.Arguments["repo"] != "origin/team/widget" || copy.Arguments["files"].([]any)[0].(map[string]any)["content"] != "invented" {
		t.Fatal("advice shares mutable argument storage", copy)
	}
	var absent *NextStep
	if absent.Clone() != nil {
		t.Fatal("clone changed absent advice")
	}
}

func TestNextRunSummaryCloneOwnsCall(t *testing.T) {
	original := RunSummary{Next: NextCall("run_logs", map[string]any{"id": "12345678"})}
	copy := original.Clone()
	original.Next.Arguments["id"] = "changed"
	original.Next.Message = "changed"
	if copy.Next.Arguments["id"] != "12345678" || copy.Next.Message != "" {
		t.Fatal("run summary clone shares advice", copy.Next)
	}
}
