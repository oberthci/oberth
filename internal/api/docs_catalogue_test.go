package api

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

// TestDocumentationCatalogue exposes the typed declarations, including
// internal output schemas and call-only routes, to the documentation checks.
func TestDocumentationCatalogue(t *testing.T) {
	if os.Getenv("OBERTH_DOCS_CATALOGUE") != "1" {
		t.Skip("documentation catalogue export is opt-in")
	}
	catalogue := struct {
		Tools []apicontract.Metadata `json:"tools"`
	}{}
	for _, entry := range builtinTools(apicontract.Bindings{}) {
		catalogue.Tools = append(catalogue.Tools, entry.meta)
	}
	if err := json.NewEncoder(os.Stdout).Encode(catalogue); err != nil {
		t.Fatal("encode documentation catalogue", err)
	}
}

func (r *Registry) TestToolMetadata(name string) apicontract.Metadata {
	return r.entries[name].meta
}
