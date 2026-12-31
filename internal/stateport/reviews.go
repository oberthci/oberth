package stateport

import "github.com/oberthci/oberth/internal/publicerr"

func MissingReviewError() error {
	return publicerr.New(publicerr.Forbidden, "This commit needs an independent ok.", "Ask a non-pusher to record an ok for the exact source SHA with review_record.", nil)
}

func SelfReviewError() error {
	return publicerr.New(publicerr.Forbidden, "The pusher cannot review this commit.", "Ask another uplink to record the review.", nil)
}
