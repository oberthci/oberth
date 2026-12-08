package installer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestInstallerTemporaryKubernetesPresentation(t *testing.T) {
	for _, code := range []string{"cluster", "chart", "backup", "upgrade-failed", "upgrade-schema-failed"} {
		for _, tc := range []struct {
			name, reason, remedy string
			cause                error
		}{
			{"503", "Cluster temporarily unavailable", "Read the operation's current state before retrying after cluster recovery.", apierrors.NewServiceUnavailable("private-SENTINEL")},
			{"429", "Cluster object temporarily unavailable", "Read the operation's current state before retrying after cluster recovery.", apierrors.NewTooManyRequests("private-SENTINEL", 1)},
			{"timeout", "Cluster object temporarily unavailable", "Read the operation's current state before retrying after cluster recovery.", apierrors.NewTimeoutError("private-SENTINEL", 1)},
			{"wrapped", "Cluster temporarily unavailable", "Read the operation's current state before retrying after cluster recovery.", fmt.Errorf("private-SENTINEL: %w", apierrors.NewServiceUnavailable("private"))},
			{"preflight", "Cluster API is busy", "Read the operation's state before retrying after API capacity recovers.", errors.New("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline")},
		} {
			t.Run(code+"/"+tc.name, func(t *testing.T) {
				for _, detail := range []string{"", "Rollback record: own-profile/rollback.json"} {
					p := NewProblem(code, tc.cause, detail)
					want := Problem{Reason: tc.reason, Remedy: tc.remedy, Detail: detail}
					checkInstallerTemporaryPresentation(t, p, want, tc.cause)
				}
			})
		}
	}
}

func checkInstallerTemporaryPresentation(t *testing.T, p *Problem, want Problem, cause error) {
	t.Helper()
	if p.Reason != want.Reason || p.Remedy != want.Remedy || len(p.Reason) > 40 || len(p.Remedy) > 120 {
		t.Errorf("temporary diagnosis hidden: reason=%q remedy=%q", p.Reason, p.Remedy)
	}
	if !strings.HasPrefix(p.Error(), want.Reason+"\n"+want.Remedy) || strings.Contains(p.Error(), "SENTINEL") || !errors.Is(p, cause) {
		t.Errorf("display or private cause changed: %s", p)
	}
	if want.Detail != "" && p.Detail != want.Detail {
		t.Errorf("recovery detail lost: %q", p.Detail)
	}
}

func TestInstallerOtherPresentationUnchanged(t *testing.T) {
	for code, catalogue := range problems() {
		causes := []error{nil, errors.New("private-SENTINEL"), context.DeadlineExceeded,
			publicerr.New(publicerr.Unavailable, "Public service is unavailable", "Read its current state before retrying.", nil)}
		if !genericProblem(code) {
			causes = append(causes, apierrors.NewServiceUnavailable("private-SENTINEL"))
		}
		for _, cause := range causes {
			p := NewProblem(code, cause, "Operation: own-profile")
			if p.Reason != catalogue.Reason || p.Remedy != catalogue.Remedy || p.Detail != "Operation: own-profile" || p.Code != code {
				t.Errorf("%s: unchanged operation guidance lost: %s", code, p)
			}
			if strings.Contains(p.Error(), "SENTINEL") || !errors.Is(p, cause) && cause != nil {
				t.Errorf("%s: private cause escaped or was discarded: %s", code, p)
			}
		}
	}
}

func TestInstallerTemporaryKubernetesFrontends(t *testing.T) {
	for _, frontend := range []struct {
		name string
		call func(string, error) error
	}{
		{"plain", problem},
		{"chart", chartError},
		{"described", func(code string, cause error) error {
			return described(code, cause, "Rollback record: own-profile/rollback.json\n"+cause.Error())
		}},
	} {
		t.Run(frontend.name, func(t *testing.T) {
			cause := apierrors.NewServiceUnavailable("private-SENTINEL")
			err := frontend.call("cluster", cause)
			var p *Problem
			if !errors.As(err, &p) || p.Reason != "Cluster temporarily unavailable" || p.Remedy != "Read the operation's current state before retrying after cluster recovery." || !errors.Is(err, cause) || strings.Contains(err.Error(), "SENTINEL") {
				t.Fatal("frontend hid diagnosis or disclosed cause", err)
			}
			if frontend.name == "described" && !strings.Contains(p.Detail, "Rollback record: own-profile/rollback.json") {
				t.Fatal("frontend lost recovery context", p)
			}
		})
	}
}

func TestInstallerNestedTemporaryKubernetesPresentation(t *testing.T) {
	for _, code := range []string{"cluster", "chart", "backup", "upgrade-failed", "upgrade-schema-failed"} {
		for _, tc := range []struct {
			name, reason, remedy string
			cause                error
		}{
			{"503", "Cluster temporarily unavailable", "Read the operation's current state before retrying after cluster recovery.", apierrors.NewServiceUnavailable("private-SENTINEL")},
			{"preflight", "Cluster API is busy", "Read the operation's state before retrying after API capacity recovers.", errors.New("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline")},
		} {
			t.Run(code+"/"+tc.name, func(t *testing.T) {
				inner := chartError("chart", tc.cause)
				want := Problem{Reason: tc.reason, Remedy: tc.remedy, Detail: "Rollback record: own-profile/rollback.json"}
				p := NewProblem(code, inner, want.Detail)
				checkInstallerTemporaryPresentation(t, p, want, tc.cause)
			})
		}
	}
}
