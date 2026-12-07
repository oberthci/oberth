package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
)

func TestRepoListCountsEveryBranchCLI(t *testing.T) {
	for _, tc := range []struct {
		name string
		refs []gitport.Ref
		want int
	}{
		{"main only", []gitport.Ref{{Name: "refs/heads/main"}}, 1},
		{"main plus two open", []gitport.Ref{{Name: "refs/heads/main"}, {Name: "refs/heads/one"}, {Name: "refs/heads/two"}, {Name: "refs/tags/v1"}}, 3},
		{"empty mirror", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, _ := repositoryKeyFixture(t)
			svc := repositoryListService(t, a, tc.refs)
			app, out, diagnostic := fixture(t, svc.Bindings())
			if code := app.run(t.Context(), []string{"repo", "list", "--json"}); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			var page apicontract.RepoPage
			if err := json.Unmarshal(out.Bytes(), &page); err != nil || len(page.Repositories) != 2 {
				t.Fatal(out.String(), err)
			}
			for _, r := range page.Repositories {
				if r.BranchCount == nil || *r.BranchCount != tc.want {
					t.Fatalf("branch count want %d: %+v", tc.want, r)
				}
			}
			out.Reset()
			if code := app.run(t.Context(), []string{"repo", "list"}); code != 0 || strings.Count(out.String(), fmt.Sprintf("branch count: %d\n", tc.want)) != 2 {
				t.Fatal("plain CLI lost branch count", code, out.String(), diagnostic.String())
			}
		})
	}
}
