package api

import (
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
)

// TestDocumentationCatalogue exposes the same admin listing as tools/list without
// a server or handlers: documentation checks only need the typed declarations.
func TestDocumentationCatalogue(t *testing.T) {
	if os.Getenv("OBERTH_DOCS_CATALOGUE") != "1" {
		t.Skip("documentation catalogue export is opt-in")
	}
	r := &Registry{entries: map[string]Tool{}}
	for _, definition := range apicontract.Definitions(apicontract.Bindings{}) {
		r.entries[definition.Name] = bindDefinition(definition)
	}
	r.cacheListings()
	if _, err := fmt.Printf("%s\n", r.listWire(apicontract.Caller{Actor: actor.Actor{Admin: true}})); err != nil {
		t.Fatal(err)
	}
}
