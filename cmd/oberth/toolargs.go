package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/argojob"
	"io"
	"os"
	"reflect"
	"strings"
	"syscall"

	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
	"slices"
)

type commonOptions struct {
	afterHolds         []string
	bearerFile         string
	transport          client.Options
	resultType         reflect.Type
	resultName         string
	input              json.RawMessage
	detail, json, help bool
}

type transportFlag struct {
	name, kind, description string
	value                   *string
}

func transportFlags(o *commonOptions) []transportFlag {
	return []transportFlag{
		{"url", "URL", "Installation's server URL.", &o.transport.URL},
		{"token-file", "path", "Private bearer file.", &o.transport.TokenFile},
		{"ca-file", "path", "Pinned CA file.", &o.transport.CAFile},
		{"client-cert", "path", "Client certificate file.", &o.transport.ClientCert},
		{"client-key", "path", "Private client key file.", &o.transport.ClientKey},
	}
}

func bearerFlags(o *commonOptions) []transportFlag {
	return []transportFlag{{"bearer-file", "path", "Save a new bearer privately before activating its digest.", &o.bearerFile}}
}

func parseCommon(args []string) (commonOptions, []string, []string) {
	var o commonOptions
	var rest, problems []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if commonBooleanFlag(&o, arg) {
			continue
		}
		switch arg {
		case "--after-holds":
			var more []string
			i, o.afterHolds, more = afterHoldArgs(args, i)
			problems = append(problems, more...)
			continue

		case "-o":
			if i+1 < len(args) && args[i+1] == "json" {
				o.json = true
				i++
			} else {
				problems = append(problems, "-o requires json")
			}
			continue
		}
		next, matched, problem := commonFlag(&o, args, i)
		i = next
		if problem != "" {
			problems = append(problems, problem)
		}
		if !matched {
			rest = append(rest, arg)
			if toolFlagTakesValue(rest, args[i:]) {
				i++
				rest = append(rest, args[i])
			}
		}
	}
	if problem := commonFlagProblem(o, rest); problem != "" {
		problems = append(problems, problem)
	}
	return o, rest, problems
}

func toolFlagTakesValue(rest, args []string) bool {
	if len(args) < 2 {
		return false
	}
	arg := args[0]
	if !strings.HasPrefix(arg, "--") || strings.Contains(arg, "=") {
		return false
	}
	row, _, ok := findCommand(commands(), rest)
	if !ok {
		return false
	}
	field, ok := findField(argumentFields(row.definition.InputType), strings.TrimPrefix(arg, "--"))
	return ok && argumentType(field).Kind() != reflect.Bool && !commandStdin(row, field)
}

func commonFlagProblem(o commonOptions, rest []string) string {
	if o.afterHolds == nil && o.bearerFile == "" {
		return ""
	}
	row, _, ok := findCommand(commands(), rest)
	if o.afterHolds != nil && (!ok || row.definition.Name != "run_wait") {
		return "--after-holds requires run wait --until held"
	}
	if o.bearerFile != "" && (!ok || row.definition.Name != "uplink_add") {
		return "--bearer-file is only valid for uplink add"
	}
	return ""
}

func afterHoldArgs(args []string, i int) (int, []string, []string) {
	if i+1 >= len(args) {
		return i, nil, []string{"--after-holds requires a JSON array"}
	}
	var keys []string
	raw := args[i+1]
	if len(raw) > 131072 || json.Unmarshal([]byte(raw), &keys) != nil || keys == nil || len(keys) > 256 {
		return i + 1, nil, []string{"--after-holds requires at most 256 hold keys"}
	}
	return i + 1, keys, nil
}

func commonFlag(o *commonOptions, args []string, i int) (int, bool, string) {
	name, value, has := strings.Cut(strings.TrimPrefix(args[i], "--"), "=")
	for _, f := range append(transportFlags(o), bearerFlags(o)...) {
		if !strings.HasPrefix(args[i], "--") || name != f.name {
			continue
		}
		if !has && i+1 < len(args) {
			i++
			value = args[i]
			has = true
		}
		if !has {
			return i, true, "--" + name + " requires a path or URL"
		}
		*f.value = value
		return i, true, ""
	}
	return i, false, ""
}

type argumentField struct {
	name, flag                      string
	field                           reflect.StructField
	required, sensitive, positional bool
	csrFile                         bool
	position                        int
}

func argumentFields(t reflect.Type) []argumentField {
	var fields []argumentField
	for _, f := range apicontract.Arguments(t) {
		field := argumentField{name: f.Name, flag: strings.ReplaceAll(f.Name, "_", "-"), field: f.Field, required: f.Required, sensitive: f.Sensitive, positional: f.Positional, position: f.Position}
		fields = append(fields, field)
		if f.Name == "csr" && !f.Sensitive && !f.Positional {
			field.flag, field.required, field.position, field.csrFile = "csr-file", false, 0, true
			fields = append(fields, field)
		}
	}
	slices.SortStableFunc(fields, func(a, b argumentField) int { return a.position - b.position })
	return fields
}

func (row command) toolArgs(ctx context.Context, args []string, in io.Reader, problems []string) ([]byte, []string) {
	if row.raw || len(args) > 0 && args[0] == "-" {
		return rawArgs(row, args, in, problems)
	}
	fields := argumentFields(row.definition.InputType)
	values := map[string]json.RawMessage{}
	if row.definition.Name == "run_hold_exec" && slices.Contains(args, "--stdin") {
		args = slices.Clone(args)
		at := slices.Index(args, "--stdin")
		args = slices.Delete(args, at, at+1)
		input, err := argojob.ReadHoldInput(ctx, in)
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			values["stdin"], _ = json.Marshal(string(input))
		}
	}
	var positionals []string
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			positionals = append(positionals, args[i])
			continue
		}
		var more []string
		i, more = argumentFlag(fields, values, args, i)
		problems = append(problems, more...)
	}

	problems = positionalArguments(fields, values, positionals, problems)
	if len(problems) == 0 {
		problems = toolGrantProblems(row, values)
	}
	data, _ := json.Marshal(values)
	return data, problems
}

// Human run advice uses view full with --detail. The named hold stats command
// shows the full report by default. Explicit views and raw tools own their inputs.
func (row command) withDetailView(input []byte, detail bool) []byte {
	full := row.definition.Name == "run_hold_stats" || detail && row.definition.Name == "run_get"
	if row.raw || !full {
		return input
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(input, &values) != nil || values == nil || values["view"] != nil {
		return input
	}
	values["view"] = json.RawMessage(`"full"`)
	input, _ = json.Marshal(values)
	return input
}

func positionalArguments(fields []argumentField, values map[string]json.RawMessage, positionals, problems []string) []string {
	for _, field := range fields {
		if field.position > 0 && len(values[field.name]) == 0 && len(positionals) > 0 {
			problems = setArgument(values, field, positionals[0], problems)
			positionals = positionals[1:]
		}
		if field.required && len(values[field.name]) == 0 {
			problems = append(problems, "missing "+field.usage())
		}
	}
	if len(positionals) > 0 {
		problems = append(problems, "unexpected positional arguments: "+strings.Join(positionals, ", ")+"; use named flags")
	}
	return problems
}

func argumentFlag(fields []argumentField, values map[string]json.RawMessage, args []string, i int) (int, []string) {
	name, value, has := strings.Cut(strings.TrimPrefix(args[i], "--"), "=")
	field, ok := findField(fields, name)
	if !ok {
		end := i
		if !has && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			end++
		}
		return end, []string{"unknown flag " + args[i] + "; use the flags in command help"}
	}
	if !has && argumentType(field).Kind() == reflect.Bool {
		if next := explicitBoolean(args, i); next != "" {
			return i + 1, []string{"Use --" + name + "=" + next + " for a boolean value."}
		}
		value, has = "true", true
	}
	if !has && i+1 < len(args) {
		i++
		value, has = args[i], true
	}
	if !has {
		if name == "csr" {
			return i, []string{"--csr requires a value; use --csr=<PEM> or --csr-file"}
		}
		return i, []string{"--" + name + " requires a value"}
	}
	return i, setArgument(values, field, value, nil)
}

func findField(fields []argumentField, flag string) (argumentField, bool) {
	for _, f := range fields {
		if f.flag == flag && !f.positional {
			return f, true
		}
	}
	return argumentField{}, false
}

// usage names the field as the command line takes it.
func (f argumentField) usage() string {
	if f.positional {
		return "<" + f.flag + ">"
	}
	return "--" + f.flag
}

func argumentType(f argumentField) reflect.Type {
	t := f.field.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func privateField(f argumentField) bool {
	return f.sensitive
}

func (f argumentField) repeatRepository() bool {
	return f.name == "repo" && f.field.Tag.Get("format") == "repos"
}

func appendRepositoryArgument(values map[string]json.RawMessage, field, repo string, problems []string) []string {
	var repos []string
	if raw := values[field]; len(raw) != 0 && json.Unmarshal(raw, &repos) != nil {
		return append(problems, "invalid repository selection")
	}
	values[field], _ = json.Marshal(append(repos, repo))
	return problems
}

func setArgument(values map[string]json.RawMessage, f argumentField, text string, problems []string) []string {
	if privateField(f) {
		return append(problems, "private fields require tool input on stdin")
	}
	if f.repeatRepository() {
		return appendRepositoryArgument(values, f.name, text, problems)
	}
	for name := range values {
		if strings.EqualFold(name, f.name) {
			return append(problems, "duplicate argument "+f.name)
		}
	}
	if f.csrFile {
		value, err := readCSRFile(text)
		if err != nil {
			return append(problems, err.Error())
		}
		text = value
	}
	var data []byte
	if argumentType(f).Kind() == reflect.String {
		data, _ = json.Marshal(text)
	} else {
		data = []byte(text)
	}
	value := reflect.New(f.field.Type)
	if json.Unmarshal(data, value.Interface()) != nil {
		return append(problems, fmt.Sprintf("invalid value for %s; expected %s", f.usage(), argumentKind(f)))
	}
	values[f.name] = data
	return problems
}

func readCSRFile(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errors.New("cannot read --csr-file; choose a readable public PEM CSR file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("cannot read --csr-file; choose a readable public PEM CSR file")
	}
	data, err := io.ReadAll(io.LimitReader(file, apicontract.EnrollmentBytes+1))
	if err != nil {
		return "", errors.New("cannot read --csr-file; choose a readable public PEM CSR file")
	}
	if _, err = clientcert.ParseCSR(data); err != nil {
		return "", errors.New("--csr-file must contain one public PEM CSR")
	}
	return string(data), nil
}

func rawArgs(row command, args []string, in io.Reader, problems []string) ([]byte, []string) {
	if len(args) == 0 {
		return []byte("{}"), problems
	}
	if len(args) != 1 && args[0] != "-" {
		return nil, append(problems, "tool expects one JSON object or -")
	}
	data, object, err := readToolJSON(row, args[0], in)
	if err != nil {
		return nil, append(problems, err.Error())
	}
	if args[0] != "-" && hasPrivateArguments(row, object) {
		problems = append(problems, "private fields require tool input on stdin")
	}
	if args[0] == "-" && len(args) > 1 {
		return stdinFlagArgs(row, object, args[1:], problems)
	}
	return data, problems
}

func readToolJSON(row command, arg string, in io.Reader) ([]byte, map[string]json.RawMessage, error) {
	data := []byte(arg)
	if arg == "-" {
		var err error
		data, err = io.ReadAll(io.LimitReader(in, int64(row.definition.InputBytes)+1))
		if err != nil {
			return nil, nil, errors.New("cannot read tool input")
		}
	}
	var object map[string]json.RawMessage
	if len(data) > row.definition.InputBytes || json.Unmarshal(data, &object) != nil || object == nil {
		return nil, nil, errors.New("tool input must be a bounded JSON object")
	}
	return data, object, nil
}

func hasPrivateArguments(row command, object map[string]json.RawMessage) bool {
	for _, f := range argumentFields(row.definition.InputType) {
		for name := range object {
			if strings.EqualFold(name, f.name) && privateField(f) {
				return true
			}
		}
	}
	return false
}

func stdinFlagArgs(row command, object map[string]json.RawMessage, args, problems []string) ([]byte, []string) {
	fields := argumentFields(row.definition.InputType)
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			problems = append(problems, "stdin JSON accepts only named public flags")
			break
		}
		var more []string
		i, more = argumentFlag(fields, object, args, i)
		problems = append(problems, more...)
	}
	data, _ := json.Marshal(object)
	return data, problems
}

func explicitBoolean(args []string, i int) string {
	if i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
		return args[i+1]
	}
	return ""
}

func commonBooleanFlag(o *commonOptions, arg string) bool {
	switch arg {
	case "--detail":
		o.detail = true
	case "--help", "-h":
		o.help = true
	case "--json":
		o.json = true
	default:
		return false
	}
	return true
}
func commandStdin(row command, field argumentField) bool {
	return row.definition.Name == "run_hold_exec" && field.name == "stdin"
}
