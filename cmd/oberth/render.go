package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

func (c command) resultOptions(o commonOptions, refused bool) commonOptions {
	o.resultType = c.definition.ResultType
	o.resultName = c.definition.Name
	if c.path == "statusline" {
		o.resultName = "statusline"
	}
	o.detail = o.detail || c.definition.Name == "run_resume" || c.definition.Name == "run_patch" || c.definition.Name == "schedule_list" || c.definition.Name == "run_hold_list" || refused && c.definition.Name == "access_revoke"
	return o
}

func (a application) render(data json.RawMessage, refused bool, o commonOptions) error {
	if o.json {
		_, err := fmt.Fprintln(a.out, string(data))
		return err
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	if refused {
		return a.renderRefusal(data, o)
	}
	if o.resultName == "statusline" {
		var page apicontract.RunPage
		if err := json.Unmarshal(data, &page); err != nil {
			return err
		}
		_, err := fmt.Fprintln(a.out, client.RunStatusLine(page, a.config.Time()))
		return err
	}
	if v, ok := value.(map[string]any); ok {
		if o.resultName == "run_list" {
			runs, _ := v["runs"].([]any)
			return renderRuns(a.out, runs, v, o)
		}
		if publications, ok := v["publications"].([]any); ok {
			return renderPublications(a.out, publications, v)
		}
		if v["totals"] != nil && v["row_cap"] != nil {
			return renderHoldStats(a.out, v, o.detail)
		}
	}
	if handled, err := a.renderReceipt(data, value, o); handled {
		return err
	}
	declareEmptyLists(value, o.resultType)
	return renderFacts(a.out, "", value, o.detail)
}

func renderFacts(out io.Writer, path string, value any, detail bool) error {
	switch v := value.(type) {
	case map[string]any:
		return renderObject(out, path, v, detail)
	case []any:
		if len(v) == 0 {
			return writeWrapped(out, "no "+strings.ReplaceAll(path, "_", " "))
		}
		for i, child := range v {
			if err := renderFacts(out, path+"["+strconv.Itoa(i)+"]", child, detail); err != nil {
				return err
			}
		}
	default:
		return renderFact(out, path, v)
	}
	return nil
}

func renderObject(out io.Writer, path string, value map[string]any, detail bool) error {
	if _, ok := value["patch"]; ok {
		return renderPatch(out, value)
	}
	if handled, err := renderView(out, value, detail); handled {
		return err
	}
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if key == "detail" && !detail {
			continue
		}
		label := key
		if path != "" {
			label = path + "." + key
		}
		if handled, err := renderRepositoryRuns(out, label, key, value[key]); handled || err != nil {
			if err != nil {
				return err
			}
			continue
		}
		if err := renderFacts(out, label, cliHoldFact(key, value), detail); err != nil {
			return err
		}
	}
	return nil
}

func factLine(path, value string) string {
	var out strings.Builder
	_ = writeWrapped(&out, path+": "+value)
	return strings.TrimSuffix(out.String(), "\n")
}

func renderView(out io.Writer, value map[string]any, detail bool) (bool, error) {
	if _, ok := value["locks"].([]any); ok {
		return true, renderLocks(out, value, detail)
	}
	if _, ok := value["settings"].([]any); ok {
		return true, renderSettings(out, value, detail)
	}
	if _, ok := value["tested_run_id"]; ok {
		return true, renderPromotion(out, value, detail)
	}
	if _, ok := value["run"]; ok && value["timed_out"] != nil {
		return true, renderWait(out, value, detail)
	}
	if runs, ok := value["runs"].([]any); ok {
		return true, renderRuns(out, runs, value, commonOptions{detail: detail})
	}
	if _, ok := value["counts"].(map[string]any); ok && value["issues"] != nil {
		return true, renderIssues(out, value, detail)
	}
	if value["id"] != nil && value["status"] != nil && value["ref"] != nil {
		return true, renderRun(out, value, detail)
	}
	return false, nil
}

// JSON null and [] both denote an empty list for a declared slice field.
func declareEmptyLists(value any, t reflect.Type) {
	object, ok := value.(map[string]any)
	if !ok || t == nil {
		return
	}
	for _, f := range apicontract.Arguments(t) {
		if f.Field.Type.Kind() == reflect.Slice && object[f.Name] == nil {
			object[f.Name] = []any{}
		}
	}
}

func (a application) renderRefusal(data json.RawMessage, o commonOptions) error {
	var refusal refusalMessage
	if err := json.Unmarshal(data, &refusal); err != nil {
		return err
	}
	if refusal.Reason == "" || refusal.Remedy == "" {
		return fmt.Errorf("invalid refusal")
	}
	var args map[string]any
	_ = json.Unmarshal(o.input, &args)
	refusal.Remedy = cliHoldReleaseRemedy(refusal.Remedy, args)
	return a.writeRefusal(refusal, o.detail)
}

type refusalMessage struct {
	Context                []string
	Reason, Remedy, Detail string
}

func (a application) writeRefusal(refusal refusalMessage, detail bool) error {
	lines := []string{refusal.Reason}
	if refusal.Remedy != "" {
		lines = append(lines, cliHoldReleaseRemedy(refusal.Remedy, nil))
	}
	lines = append(lines, refusal.Context...)
	if refusal.Detail != "" {
		text := "More detail is available with --detail."
		if detail || strings.HasPrefix(refusal.Detail, "Reference: ") {
			text = refusal.Detail
		}
		lines = append(lines, text)
	}
	for _, line := range lines {
		if command, ok := strings.CutPrefix(line, "next: "); ok {
			if err := renderNext(a.diagnostic, command); err != nil {
				return err
			}
			continue
		}
		if err := writeWrapped(a.diagnostic, safeDisplay(line)); err != nil {
			return err
		}
	}
	return nil
}

func (a application) renderReceipt(data json.RawMessage, value any, o commonOptions) (bool, error) {
	switch o.resultName {
	case "events_wait":
		var page apicontract.EventResult
		if err := json.Unmarshal(data, &page); err != nil {
			return true, err
		}
		if len(page.Events) > 0 && page.Events[0].NextCommand != nil {
			return true, a.renderEventLines(page)
		}
		return false, nil
	case "issue_create", "issue_close":
		var receipt apicontract.IssueResult
		if err := json.Unmarshal(data, &receipt); err != nil {
			return true, err
		}
		verb := "created"
		if o.resultName == "issue_close" {
			verb = "closed"
		}
		_, err := fmt.Fprintf(a.out, "#%d %s\n", receipt.ID, verb)
		return true, err
	case "run_resume":
		var receipt apicontract.ResumeResult
		if err := json.Unmarshal(data, &receipt); err != nil {
			return true, err
		}
		if err := renderFacts(a.out, "", value, o.detail); err != nil {
			return true, err
		}
		if receipt.Run != "" {
			return true, renderNext(a.out, "oberth run wait "+publicerr.ShellWord(receipt.Run))
		}
		return true, nil
	}
	return false, nil
}

func renderFact(out io.Writer, path string, v any) error {
	if path == "other_open_holds" {
		return renderOtherOpenHolds(out, publicText(v))
	}
	if v == nil || v == "" {
		return nil
	}
	if path == "" {
		path = "result"
	}
	text := fmt.Sprint(v)
	if path == "display_reason" || strings.HasSuffix(path, ".display_reason") {
		text = displayReason(out, text)
	}
	for _, line := range strings.Split(text, "\n") {
		if _, err := fmt.Fprintln(out, factLine(factLabel(path), line)); err != nil {
			return err
		}
	}
	return nil
}
