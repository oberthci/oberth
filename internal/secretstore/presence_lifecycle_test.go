package secretstore

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestRVL17PresenceKeepsOperationSequenceAndClearsJWT(t *testing.T) {
	for _, status := range []int{200, 404, 403, 503} {
		for _, revokeStatus := range []int{204, 503} {
			t.Run(fmt.Sprintf("list-%d-revoke-%d", status, revokeStatus), func(t *testing.T) {
				checkPresenceLifecycle(t, status, revokeStatus)
			})
		}
	}
}

func checkPresenceLifecycle(t *testing.T, status, revokeStatus int) {
	t.Helper()
	jwt := []byte("synthetic-projection")
	var calls []string
	client, err := New(Connection{URL: "https://store.oberth.svc", Transport: presenceLifecycleTransport(&calls, status, revokeStatus)})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	writer := Writer{Client: client, Config: presenceConfig(), Token: func(context.Context) ([]byte, error) { return jwt, nil }}
	_, err = writer.Present(t.Context(), "step-one", "registry/key")
	refused := status == 403 || status == 503 || revokeStatus == 503
	if (err != nil) != refused {
		t.Fatalf("error outcome differs: %v", err)
	}
	expected := []string{"POST /v1/auth/kubernetes/login", "LIST /v1/oberth/steps/step-one/registry/", "POST /v1/auth/token/revoke-self"}
	if !reflect.DeepEqual(calls, expected) {
		t.Fatalf("operation sequence differs: %v", calls)
	}
	for _, b := range jwt {
		if b != 0 {
			t.Fatal("projected JWT retained after presence check")
		}
	}
}

func presenceLifecycleTransport(calls *[]string, status, revokeStatus int) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		code, body := 200, `{"auth":{"client_token":"synthetic-session"}}`
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
		case "/v1/auth/token/revoke-self":
			code, body = revokeStatus, ""
		default:
			code, body = status, `{"data":{"keys":["key"]}}`
			if status == 404 {
				body = `{"errors":[]}`
			}
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}
