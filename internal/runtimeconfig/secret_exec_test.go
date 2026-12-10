package runtimeconfig_test

import (
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"testing"
)

func TestSecretExecCommandShape(t *testing.T) {
	for _, q := range []struct {
		argv []string
		want bool
	}{
		{nil, false}, {[]string{"oberth"}, false}, {[]string{"oberth", "secretstore"}, false},
		{[]string{"oberth", "secretstore", "exec", "--", "true"}, true},
		{[]string{"/run/oberth/bin/oberth", "secretstore", "exec", "--detail", "--", "true"}, true},
		{[]string{"sh", "-c", "oberth secretstore exec -- true"}, false},
		{[]string{"oberth-copy", "secretstore", "exec"}, false},
		{[]string{"oberth", "secretstore", "status"}, false},
	} {
		if got := runtimeconfig.SecretExecCommand(q.argv); got != q.want {
			t.Errorf("%q: got %t, want %t", q.argv, got, q.want)
		}
	}
}
