package stepmodel

import "time"

// Review binds the authenticated reviewer to one exact run and checkout.
type Review struct {
	Repo       string    `json:"repo"`
	SHA        string    `json:"sha"`
	RunID      string    `json:"run_id"`
	Reviewer   string    `json:"reviewer"`
	Verdict    string    `json:"verdict"`
	Text       string    `json:"text"`
	IssueID    int64     `json:"issue_id,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
}

const ReviewLimit = 20

type ReviewPage struct {
	Reviews     []Review `json:"reviews,omitempty"`
	MoreReviews bool     `json:"more_reviews,omitempty"`
}
