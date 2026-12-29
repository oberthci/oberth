package stateport

import "github.com/oberthci/oberth/internal/publicerr"

func SelfReviewError() error {
	return publicerr.New(publicerr.Forbidden, "The pusher cannot review this commit.", "Ask another uplink to record the review.", nil)
}
