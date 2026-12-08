package main

import (
	"crypto/x509"
	"errors"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"net"
	"net/http"
	"strings"
	"testing"
)

type releasedRegistryTransport struct{ cause error }

func (r releasedRegistryTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, r.cause
}

func TestReleasedRegistryConfigurationKeepsNativeCause(t *testing.T) {
	previous := remote.DefaultTransport
	t.Cleanup(func() { remote.DefaultTransport = previous })
	for _, cause := range []error{x509.UnknownAuthorityError{}, &net.DNSError{Name: "registry.invalid", IsNotFound: true}} {
		remote.DefaultTransport = releasedRegistryTransport{cause}
		err := checkPublishedImage(t.Context(), "registry.invalid/team/image", "sha256:"+strings.Repeat("a", 64))
		var lookup imageLookupError
		if !errors.As(err, &lookup) || lookup.Error() != registryUnavailable.Error() || !errors.Is(lookup.cause, lookup.Unwrap()) || lookup.Detail() != lookup.cause.Error() {
			t.Fatalf("released registry cause changed: %v", err)
		}
		if lookup.Remedy() != registryUnavailable.Remedy() || !errors.Is(err, cause) {
			t.Fatal("released registry refusal changed", err)
		}
	}
}
