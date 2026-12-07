package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNotFoundCLIDetailNamesServerAndIdentity(t *testing.T) {
	for _, args := range [][]string{{"run", "get", "12345678"}, {"issue", "get", "1"}, {"run", "hold", "list", "12345678"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			b := fake.Bindings()
			missing := publicerr.New(publicerr.NotFound, "The requested object was not found.", "Select a visible object.", nil)
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: missing}
			b.IssueGet.Handler = &fake.Handler[apicontract.IssueGetArgs, model.Issue]{Error: missing}
			b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Error: missing}
			app, out, diag := fixture(t, b)
			if code := app.run(t.Context(), append(args, "--detail")); code != 1 || out.Len() != 0 {
				t.Fatal(code, out.String(), diag.String())
			}
			for _, want := range []string{missing.Reason(), `Server: "https://127.0.0.1"`, `Identity: "operator"`} {
				if !strings.Contains(strings.Join(strings.Fields(diag.String()), " "), want) {
					t.Fatalf("missing %q: %s", want, diag.String())
				}
			}
		})
	}
}
