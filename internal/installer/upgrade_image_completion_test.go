package installer_test

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestCompletionReviewRequiresReviewedImage(t *testing.T) {
	f, m, target := interruptedCrossSchemaFixture(t)
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	d, pod := imageEvidence(t, f)
	mutatePodEvidence(pod, "running image", f.engine.Now())
	saveImagePod(t, f, pod)
	before := directoryBytes(t, f.dir)
	applies := len(f.charts.Applies)
	_, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{NoBackup: true})
	assertUpgradeRepairRefusal(t, err)
	if readUpgradeRecord(t, f).State != "pending" || !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || len(f.charts.Applies) != applies {
		t.Fatal("image review changed recovery state")
	}
	pod.Status.ContainerStatuses[0].ImageID = d.Spec.Template.Spec.Containers[0].Image
	saveImagePod(t, f, pod)
	f.release = target
	completeFailedRolloutWithVerifier(t, f, m)
}

func TestCompletionAuthenticatesRecordedImageBeforeAdvancing(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ready", "wrong image", "missing loader", "unavailable", "tampered", "wrong schema"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			recordedImageBeforeAdvancing(t, mode)
		})
	}
}

func recordedImageBeforeAdvancing(t *testing.T, mode string) {
	f, m, target := interruptedCrossSchemaFixture(t)
	f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
	m.LiveState = func(context.Context) (stateport.Options, error) {
		return stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: 2}, nil
	}
	next := loadFixture(t, releaseFor(t, "v0.30.27", 2))
	if mode == "wrong image" {
		_, pod := imageEvidence(t, f)
		mutatePodEvidence(pod, "pod image", f.engine.Now())
		saveImagePod(t, f, pod)
	}
	calls := 0
	m.ReleaseFiles = recordedImageFiles(t, target.Version(), mode, &calls)
	before := directoryBytes(t, f.dir)
	applies := len(f.charts.Applies)
	plan, err := m.PlanUpgrade(t.Context(), next, f.choices, installer.UpgradeOptions{NoBackup: true})
	if plan != nil {
		defer plan.Plan.Close()
	}
	if mode == "ready" {
		if err != nil || plan == nil || calls != 1 {
			t.Fatal("recorded release cannot advance", err, calls)
		}
	} else if err == nil {
		t.Fatal("unverified recorded image can advance", mode)
	}
	if readUpgradeRecord(t, f).State != "pending" || !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || len(f.charts.Applies) != applies {
		t.Fatal("review wrote recovery state")
	}
}

func recordedImageFiles(t *testing.T, recordedVersion, mode string, calls *int) func(context.Context, string) (fs.FS, error) {
	if mode == "missing loader" {
		return nil
	}
	return func(ctx context.Context, version string) (fs.FS, error) {
		(*calls)++
		if version != recordedVersion {
			t.Fatal("wrong image authority", version)
		}
		if mode == "unavailable" {
			return nil, errors.New("offline release unavailable")
		}
		data := releaseFor(t, version, 2)
		if mode == "tampered" {
			data.files["oberth.tgz"].Data[9] ^= 1
		}
		if mode == "wrong schema" {
			data = releaseFor(t, version, 1)
		}
		return data.files, ctx.Err()
	}
}
