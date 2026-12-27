package api

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

func (s *Server) readRoutes() {
	for name, t := range s.config.Registry.entries {
		if t.meta.Get != "" {
			s.mux.HandleFunc("GET "+t.meta.Get, s.private(s.leasedEndpoint(name, s.read(name))))
		}
		if t.meta.Post != "" {
			s.mux.HandleFunc("POST "+t.meta.Post, s.private(s.leasedEndpoint(name, s.action(name))))
		}
	}

	for _, d := range apicontract.ViewDefinitions(s.config.Views) {
		s.mux.HandleFunc("GET "+d.Get, s.private(s.leasedEndpoint(d.Name, s.readView(bindDefinition(d)))))
	}
}
func (s *Server) read(name string) endpoint {
	return func(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
		c.PassiveRead = true
		c.HTTPRead = true
		t := s.config.Registry.entries[name]
		if name == "run_list" {
			c.WebRunTodayStart = r.Header.Get("Oberth-Web-Today-Start")
		}
		raw, err := queryObject(r, t.meta.InputSchema)
		if err != nil {
			s.writeError(w, r, err, 400)
			return
		}
		ctx := s.httpBudget(w, r)
		if !s.config.Registry.entries[name].meta.Mutation {
			var cancel context.CancelFunc
			ctx, cancel = s.observationContext(ctx)
			defer cancel()
		}
		value, err := s.config.Registry.Invoke(ctx, c, name, raw)
		err = s.auditAgentRead(ctx, c, value, err)
		if requestBudget(ctx).expired {
			return
		}
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
		view := r.URL.Query().Get("view")
		if record, ok := value.(apicontract.RunRecord); ok && (view == "dashboard" || view == "full") {
			value = s.runDashboard(c, record)
		}
		s.writeJSON(w, r, jsonReply{200, value, t.meta.OutputBytes})
	}
}

//nolint:gochecknoglobals // Immutable command declarations shared by dashboard reads.
var dashboardCommands = sync.OnceValue(func() []apicontract.Definition {
	return apicontract.Definitions(apicontract.Bindings{})
})

func (s *Server) runDashboard(c apicontract.Caller, record apicontract.RunRecord) apicontract.RunRecord {
	if record.Next != nil && !s.executableNext(c, record.Next) {
		record.Next = s.fallbackNext(c, "Ask an operator for this action.")
	}
	record.NextDisplay = apicontract.CommandForm(record.Next, dashboardCommands())
	return record
}

func (s *Server) readView(t Tool) endpoint {
	return func(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
		c.PassiveRead = true
		c.HTTPRead = true
		c.WebIssuePriorities = t.meta.Name == "issue_list" && r.Header.Get("Oberth-Web-Priority-Defaults") == "true"
		if !t.bound || metricsOnly(c) {
			s.writeError(w, r, refusal("forbidden"), 403)
			return
		}
		raw, err := queryObject(r, t.meta.InputSchema)
		if err != nil {
			s.writeError(w, r, err, 400)
			return
		}
		ctx := s.httpBudget(w, r)
		if !t.meta.Mutation {
			var cancel context.CancelFunc
			ctx, cancel = s.observationContext(ctx)
			defer cancel()
		}
		p, err := t.prepare(ctx, c, raw)
		if requestBudget(ctx).expired {
			return
		}
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
		value, err := p.call(ctx)
		err = s.auditAgentRead(ctx, c, value, err)
		if requestBudget(ctx).expired {
			return
		}
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
		s.writeJSON(w, r, jsonReply{200, value, apicontract.ResponseBytes})
	}
}
func queryObject(r *http.Request, schema apicontract.Schema) ([]byte, error) {
	query, err := parseQuery(r)
	if err != nil {
		return nil, err
	}
	obj := map[string]any{}
	properties, _ := schema["properties"].(apicontract.Schema)
	for k, values := range query {
		prop, ok := properties[k].(apicontract.Schema)
		if !ok {
			return nil, argumentError(k)
		}
		value, err := queryArgument(k, values, prop)
		if err != nil {
			return nil, err
		}
		obj[k] = value
	}
	if id := r.PathValue("run"); id != "" {
		obj["id"] = id
	}
	if id := r.PathValue("id"); id != "" {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return nil, argumentError("id")
		}
		obj["id"] = n
	}
	return json.Marshal(obj)
}
func queryArgument(name string, values []string, prop apicontract.Schema) (any, error) {
	if prop["type"] == "array" {
		switch name {
		case "repos", "repo", "label":
			return values, nil
		case "milestones":
			return queryMilestones(name, values, prop)
		}
	}
	if len(values) != 1 {
		return nil, argumentError(name)
	}
	value, err := queryValue(values[0], prop)
	if err != nil {
		return nil, argumentError(name)
	}
	return value, nil
}

func queryMilestones(name string, values []string, prop apicontract.Schema) ([]any, error) {
	ids := []any{}
	for _, value := range values {
		parts, err := queryArray(value, prop)
		if err != nil {
			return nil, argumentError(name)
		}
		ids = append(ids, parts...)
	}
	return ids, nil
}

func queryValue(value string, schema apicontract.Schema) (any, error) {
	if variants, ok := schema["anyOf"].([]apicontract.Schema); ok {
		schema = variants[0]
	}
	switch schema["type"] {
	case "boolean":
		return strconv.ParseBool(value)
	case "integer":
		return strconv.ParseInt(value, 10, 64)
	case "array":
		return queryArray(value, schema)
	}
	return value, nil
}
func queryArray(value string, schema apicontract.Schema) ([]any, error) {
	values := []any{}
	if value == "" {
		return values, nil
	}
	items, _ := schema["items"].(apicontract.Schema)
	for _, part := range strings.Split(value, ",") {
		item, err := queryValue(part, items)
		if err != nil {
			return nil, err
		}
		values = append(values, item)
	}
	return values, nil
}
func (s *Server) action(name string) endpoint {
	return func(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
		if !visible(c, s.config.Registry.entries[name].meta) {
			s.writeError(w, r, refusal("forbidden"), 403)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.URL.RawQuery != "" {
			s.writeError(w, r, refusal("media"), 400)
			return
		}
		limit := s.config.Registry.entries[name].meta.InputBytes
		raw, err := readBody(w, r, limit)
		defer clear(raw)
		if err != nil {
			s.writeError(w, r, err, bodyStatus(err))
			return
		}
		ctx := s.httpBudget(w, r)
		if !s.config.Registry.entries[name].meta.Mutation {
			var cancel context.CancelFunc
			ctx, cancel = s.observationContext(ctx)
			defer cancel()
		}
		if name == "secret_put" {
			var body apicontract.SecretPutBody
			err = decode(raw, &body, apicontract.SecretBodyBytes)
			defer clear(body.Value)
			if err != nil || body.Value == nil {
				s.writeError(w, r, refusal("input"), 400)
				return
			}
			raw, _ = json.Marshal(body.SecretPutArgs)
			ctx = withSecretBody(ctx, body)
		}
		value, err := s.config.Registry.Invoke(ctx, c, name, raw)
		err = s.auditAgentRead(ctx, c, value, err)
		if requestBudget(ctx).expired {
			return
		}
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
		s.writeJSON(w, r, jsonReply{200, value, apicontract.ResponseBytes})
	}
}

func withSecretBody(ctx context.Context, body apicontract.SecretPutBody) context.Context {
	ctx = apicontract.WithSecretValue(ctx, body.Value)
	if body.Restore != nil {
		return apicontract.WithRestoreScope(ctx, *body.Restore)
	}
	return ctx
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	action := r.PathValue("action")
	if action == "database-backup" {
		s.backup(w, r, c)
		return
	}
	for name, t := range s.config.Registry.entries {
		if t.meta.AdminAction == action {
			s.leasedEndpoint(name, s.action(name))(w, r.WithContext(withLookupTool(r.Context(), name)), c) //nolint:contextcheck // The action derives its budget and drain context from this request.
			return
		}
	}
	s.writeError(w, r, refusal("unknown"), 404)
}

func parseQuery(r *http.Request) (url.Values, error) {
	if len(r.URL.RawQuery) > apicontract.RequestBytes {
		return nil, refusal("input")
	}
	v, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, refusal("input")
	}
	return v, nil
}
