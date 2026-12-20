package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
)

func (a application) mcpEntry(ctx context.Context, args []string) (int, bool) {
	if len(args) == 0 || (args[0] != "mcp" && args[0] != "channel") {
		return 0, false
	}
	profile, account, err := a.stdioProfile(ctx, args[1:], args[0])
	if err != nil {
		var problems usageProblems
		if errors.As(err, &problems) {
			return a.usage(problems), true
		}
		return a.failed(err), true
	}
	a.config.IssueAccount = account
	if args[0] == "channel" {
		return a.runBridge(ctx, profile, true), true
	}
	return a.runMCP(ctx, profile), true
}

type agentDisplayWriter struct{ *bytes.Buffer }

// Display uses the concise CLI views; complete facts remain in the JSON block.
func Display(tool string, structured json.RawMessage) (string, bool) {
	switch tool {
	case "run_list", "run_get", "run_wait", "commit_wait", "commit_status":
		var out bytes.Buffer
		a := application{out: agentDisplayWriter{&out}}
		options := commonOptions{}
		var guidance string
		for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
			if d.Name == tool {
				options.resultType = d.ResultType
				guidance = d.TimeoutGuidance()
				break
			}
		}
		if a.render(structured, false, options) != nil {
			return "", false
		}
		display := out.String()
		if tool == "run_wait" || tool == "commit_wait" {
			var result apicontract.WaitResult
			if json.Unmarshal(structured, &result) == nil && result.TimedOut {
				display = strings.Replace(display, "Wait timed out.", guidance, 1)
			}
		}
		return safeDisplay(display), true
	default:
		return "", false
	}
}

func (a application) agentTools(profile string) error {
	if profile == "" {
		return writeWrapped(a.out, "agent tools: run oberth join <file> to create an uplink connection.")
	}
	path, err := a.clientExecutable()
	if err != nil {
		return flowError("agent", err)
	}
	if strings.ContainsAny(path, " \t\r\n\"") {
		path = strconv.Quote(path)
	}
	_, err = fmt.Fprintf(a.out, "agent tools: stdio MCP server \"oberth\" = %s mcp --profile %s\n", path, commandWord(profile))
	if err != nil {
		return err
	}
	return writeWrapped(a.out, "agent guidance: connect this bridge, then approve and load its versioned oberth-ci skill and references. Without MCP Tasks, use oberth run wait <run> and oberth log <run>.")
}
