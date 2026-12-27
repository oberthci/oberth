package installer

import (
	"context"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
)

// WithExportReader connects to the owned installation's bundled store over
// the pinned loopback forward. Only the operator supplies read authority.
func (e *Engine) WithExportReader(ctx context.Context, token []byte, read func(secretstore.ExportReader) error) error {
	unlock, err := e.Credentials.lock()
	if err != nil {
		return err
	}
	defer unlock()
	profile, err := e.Credentials.profile()
	if err != nil {
		return problem("custody", err)
	}
	uid, err := e.Cluster.UID(ctx)
	if err != nil {
		return problem("cluster", err)
	}
	if err = e.Credentials.checkTarget(e.Cluster.Context, uid, profile.Namespace); err != nil {
		return err
	}
	source, err := e.installationBackupSource(ctx, nil, profile, uid)
	if err != nil {
		return err
	}
	if !source.info.BundledStore {
		return publicerr.New(publicerr.InvalidInput, "External store needs its configuration.", "Supply --config and --ca-file for the source store or choose --only issues.", nil)
	}
	client, closeClient, err := e.storeClient(ctx, secretstore.Config{ServerNamespace: profile.Namespace})
	if err != nil {
		return err
	}
	defer closeClient()
	defer client.Close()
	return read(secretstore.ExportReader{Client: client, Mount: valueText(source.info.Values, "secretStore", "kv_mount"), Token: token})
}
