package cronsync

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestScheduleDependencyKeepsNamedRefusalAndOwner(t *testing.T) {
	source := publicerr.New(publicerr.Forbidden, `Workflow policy "run" refused`, "Repair the run policy before trying again.", errors.New("secret-SENTINEL"))
	for _, id := range []diagnostic{nativeFailure, catalogFailure, admissionUnavailable, gitUnavailable, pauseUnavailable} {
		e := problem(id, source)
		if e.Reason() != source.Reason() || e.Owner() != publicerr.OwnerOperator || e.Retryable() || strings.Contains(e.Error(), "SENTINEL") {
			t.Fatal("schedule hid an operator refusal as an outage", e)
		}
	}
}

func TestScheduleTransientStatusKeepsItsStageAndSource(t *testing.T) {
	source := publicerr.New(publicerr.Unavailable, "The forge could not be reached.", "Retry after the connection recovers.", nil)
	var status Status
	refusalStatus(&status, &refusal{source, gitUnavailable})
	if status.Error != messages()[gitUnavailable].reason || status.Owner != publicerr.OwnerInfrastructure || !strings.Contains(status.Detail, source.Reason()) {
		t.Fatal("transient source hid its producing stage", status)
	}
	source = publicerr.New(publicerr.Forbidden, `Policy "schedule" refused`, "Repair the schedule policy.", nil)
	refusalStatus(&status, &refusal{source, gitUnavailable})
	if status.Error != source.Reason() || status.Owner != publicerr.OwnerOperator {
		t.Fatal("named policy was replaced by the stage", status)
	}
	source = publicerr.New(publicerr.Unavailable, "template read failed", "Retry when template access recovers.", nil)
	refusalStatus(&status, &refusal{source, admissionUnavailable})
	if status.Error != source.Reason() || status.Owner != publicerr.OwnerInfrastructure {
		t.Fatal("template source was replaced by a generic admission stage", status)
	}
}
