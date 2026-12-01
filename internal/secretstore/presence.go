package secretstore

import (
	"context"
	"encoding/json"
	"net/http"
	"path"

	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// Present lists only the containing directory's keys. The writer has list
// authority, never read authority; no value, length or digest is fetched.
func (w Writer) Present(ctx context.Context, account, secret string) (present bool, err error) {
	if !validName(account) || !workflowpolicy.ValidSecretPath(secret) || w.Client == nil || w.Token == nil {
		return false, refuse("path", nil)
	}
	if err = w.Config.Validate(); err != nil {
		return false, err
	}
	jwt, err := w.Token(ctx)
	if err != nil {
		return false, err
	}
	defer clear(jwt)
	token, err := w.Client.login(ctx, jwt, w.Config.AuthMount, w.Config.WriterRole)
	if err != nil {
		return false, err
	}
	defer clear(token)
	defer func() { err = joinRevoke(ctx, w.Client, token, err) }()
	var result struct {
		Data struct {
			Keys []*string `json:"keys"`
		} `json:"data"`
		Errors json.RawMessage `json:"errors"`
	}
	directory := path.Dir("/" + w.Config.Mount + "/steps/" + account + "/" + secret)
	status, err := w.Client.JSON(ctx, Request{Method: "LIST", Path: directory + "/", Token: token, Accept: http.StatusNotFound}, &result)
	if err != nil || status == http.StatusNotFound {
		return false, err
	}
	if result.Errors != nil {
		return false, refuse("response", nil)
	}
	return listedSecret(result.Data.Keys, path.Base(secret))
}

func listedSecret(keys []*string, secret string) (bool, error) {
	if keys == nil {
		return false, refuse("response", nil)
	}
	present := false
	for _, key := range keys {
		if key == nil || *key == "" {
			return false, refuse("response", nil)
		}
		present = present || *key == secret
	}
	return present, nil
}
