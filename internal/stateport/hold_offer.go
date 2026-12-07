package stateport

// HoldOfferRecorded permits one initial receipt and one terminal receipt per
// native identity. Replayed live observations cannot replace a terminal fact.
func HoldOfferRecorded(previous, next string) bool {
	return previous != "" || next == ""
}
