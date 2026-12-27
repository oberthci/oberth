package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

type portableGrantReview struct {
	Target apicontract.SecretPutArgs `json:"target"`
	Scope  apicontract.SecretScope   `json:"scope"`
}

type portableReport struct {
	Created     time.Time             `json:"created"`
	Upstreams   []string              `json:"upstreams,omitempty"`
	Required    []portableGrantReview `json:"required_grants,omitempty"`
	Action      string                `json:"action"`
	Scope       string                `json:"scope"`
	Path        string                `json:"path,omitempty"`
	SHA256      string                `json:"sha256,omitempty"`
	Origin      string                `json:"origin,omitempty"`
	Issues      int                   `json:"issues"`
	Secrets     int                   `json:"secrets"`
	Unavailable int                   `json:"unavailable,omitempty"`
}

func (r portableReport) print(out io.Writer, format string) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(r)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Portable backup %s (%s)\nIssues: %d\nWorkflow secrets: %d\n", r.Action, r.Scope, r.Issues, r.Secrets)
	fmt.Fprintln(&b, "Captured:", r.Created.Format(time.RFC3339))
	if r.Action == "preview" {
		fmt.Fprintf(&b, "Missing or unchecked secrets: %d\nNo secret values read. No archive written.\n", r.Unavailable)
	}
	if r.Path != "" {
		fmt.Fprintln(&b, "Backup:", safeDisplay(r.Path))
	}
	if r.SHA256 != "" {
		fmt.Fprintln(&b, "SHA256:", r.SHA256)
	}
	if r.Origin != "" {
		fmt.Fprintln(&b, "Source:", r.Origin)
	}
	if r.Action == "verified" {
		fmt.Fprintln(&b, "Offline review only. No target checked or changed.")
	}
	for _, name := range r.Upstreams {
		fmt.Fprintln(&b, "Required upstream:", safeDisplay(name))
	}
	for _, g := range r.Required {
		data, err := json.Marshal(g)
		if err != nil {
			return err
		}
		fmt.Fprintln(&b, "Required grant:", safeDisplay(string(data)))
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// Show the selectors the destination administrator must approve. Use an
// explicit projection so the private value is never part of report output.
func (r *portableReport) inventory(a portableArchive) error {
	names := map[string]bool{}
	for _, part := range a.parts {
		batch, err := decodeExportFile(part)
		if err != nil {
			return portableInvalid()
		}
		for _, record := range batch.Records {
			if !record.Global {
				names[record.Upstream] = true
			}
		}
	}
	for _, v := range a.secrets {
		r.Required = append(r.Required, portableGrantReview{v.Target, v.Scope})
		name, _, _ := strings.Cut(v.Target.Repo, "/")
		names[name] = true
	}
	r.Upstreams = slices.Sorted(maps.Keys(names))
	return nil
}
