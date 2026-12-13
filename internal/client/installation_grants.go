package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Delegation is one release delegation grant read from the installation.
type Delegation struct {
	Kind       string
	Repository string
	Path       string
	Revoked    bool
}

// InstallationDelegations reads the existing HTTP grant facts independently of
// MCP release negotiation. The server filters kinds and excludes revoked rows.
func (c *Client) InstallationDelegations(ctx context.Context) ([]Delegation, error) {
	var grants []Delegation
	for _, kind := range [...]string{"release-rerun", "release-identity"} {
		page, err := c.installationGrantKind(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, grant := range page.Grants {
			if grant.Status != "approved" && grant.Status != "revoked" {
				return nil, failure("reply", nil)
			}
			grants = append(grants, Delegation{Kind: kind, Repository: grant.Repo, Path: grant.Path, Revoked: grant.Status == "revoked"})
		}
	}
	return grants, nil
}

func (c *Client) installationGrantKind(ctx context.Context, kind string) (apicontract.GrantPage, error) {
	d, _ := toolDefinition("access_list")
	ctx, cancel := context.WithTimeout(WithoutReconnect(ctx), callTimeout(d, nil))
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
