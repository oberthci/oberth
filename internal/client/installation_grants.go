package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// InstallationDelegations reads the existing HTTP grant facts independently of
// MCP release negotiation. The server filters kinds and excludes revoked rows.
func (c *Client) InstallationDelegations(ctx context.Context) ([]stateport.GrantChange, error) {
	var grants []stateport.GrantChange
	for _, kind := range []stateport.GrantKind{stateport.GrantReleaseRerun, stateport.GrantReleaseIdentity} {
		page, err := c.installationGrantKind(ctx, string(kind))
		if err != nil {
			return nil, err
		}
		for _, grant := range page.Grants {
			if grant.Status != "approved" && grant.Status != "revoked" {
				return nil, failure("reply", nil)
			}
			grants = append(grants, stateport.GrantChange{Kind: kind, Repository: grant.Repo, Path: grant.Path, Revoke: grant.Status == "revoked"})
		}
	}
	return grants, nil
}

func (c *Client) installationGrantKind(ctx context.Context, kind string) (apicontract.GrantPage, error) {
	d, _ := toolDefinition("access_list")
	ctx, cancel := context.WithTimeout(ctx, callTimeout(d, nil))
	defer cancel()
	address := strings.TrimSuffix(c.endpoint, "/mcp") + d.Get + "?kind=" + url.QueryEscape(kind)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return apicontract.GrantPage{}, failure("url", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.authenticatedRequest(req)
	if err != nil {
		_, classified := exchangeFailure(d, resp, err)
		return apicontract.GrantPage{}, classified
	}
	defer resp.Body.Close()
	var page apicontract.GrantPage
	err = installationReply(resp, d, &page)
	return page, err
}
