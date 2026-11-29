package service

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
)

func TestObserverReadSharingIdentityError(t *testing.T) {
	for _, identity := range []string{"first", "second"} {
		_, err := readKey(actor.Actor{Identity: identity}, make(chan int))
		var unsupported *json.UnsupportedTypeError
		if !errors.As(err, &unsupported) {
			t.Fatal("unencodable query admitted a shared identity", err)
		}
	}
}
