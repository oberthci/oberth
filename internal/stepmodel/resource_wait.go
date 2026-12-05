package stepmodel

// ResourceWait accepts only the two literal resource summaries.
func ResourceWait(reason string) bool {
	return reason == "not enough CPU on any node" || reason == "not enough memory on any node"
}
