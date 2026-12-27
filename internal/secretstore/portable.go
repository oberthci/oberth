package secretstore

import (
	"context"

	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// ExportReader uses only the operator's separate read token. It never logs
// in as a step or gives the service writer read access.
type ExportReader struct {
	Client *Client
	Mount  string
	Token  []byte
}

func (r ExportReader) Read(ctx context.Context, account, path string) ([]byte, error) {
	if r.Client == nil || len(r.Token) == 0 || len(r.Token) > 64<<10 || !validName(r.Mount) || !validName(account) || !workflowpolicy.ValidSecretPath(path) {
		return nil, refuse("path", nil)
	}
	return r.Client.fetchOne(ctx, r.Token, "/"+r.Mount+"/steps/"+account+"/"+path)
}
