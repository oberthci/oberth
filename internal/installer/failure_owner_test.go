package installer

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestClusterFailureKeepsObjectWithoutPrivateValues(t *testing.T) {
	cause := apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "oberth-backup", errors.New("secret-SENTINEL"))
	p := NewProblem("cluster", cause, "")
	if !strings.Contains(p.Reason, `ConfigMap "oberth-backup"`) || strings.Contains(p.Error(), "SENTINEL") {
		t.Fatal("cluster identity lost or private cause disclosed", p)
	}
	e := publicerr.Classify(p)
	if e.Owner() != publicerr.OwnerOperator || e.Retryable() {
		t.Fatal("configuration refused as transient", e)
	}
}

func TestBackupAndUpgradeKeepNamedPublicRefusal(t *testing.T) {
	source := publicerr.New(publicerr.Forbidden, `Backup policy "snapshots" refused`, "Ask the operator to repair the snapshots policy.", errors.New("secret-SENTINEL"))
	for _, code := range []string{"backup", "upgrade-failed", "upgrade-schema-failed", "chart"} {
		p := NewProblem(code, source, "Rollback record: own-profile/rollback.json")
		if p.Reason != source.Reason() || p.Remedy != source.Remedy() || strings.Contains(p.Error(), "SENTINEL") || !strings.Contains(p.Detail, "rollback.json") {
			t.Fatal("named refusal replaced or recovery lost", p)
		}
	}
}

func TestInstallerPublicDetailAndPrivateSourceHaveSeparateScopes(t *testing.T) {
	publicDetail := "Destination: own.age\nsource refused"
	if p := NewProblem("backup", errors.New("source refused"), publicDetail); p.Detail != publicDetail {
		t.Fatal("explicit public detail was discarded", p)
	}
	cause := errors.New("private-SENTINEL")
	p := NewProblem("backup", cause, "Backup source refused; destination: own.age")
	if p.Detail != "Backup source refused; destination: own.age" || strings.Contains(p.Error(), "SENTINEL") {
		t.Fatal("deliberate public context changed", p)
	}
	err := described("backup", cause, "Destination: own.age\n"+cause.Error())
	if strings.Contains(err.Error(), "SENTINEL") || !strings.Contains(err.Error(), "own.age") {
		t.Fatal("internal native cause escaped its scope", err)
	}
}
