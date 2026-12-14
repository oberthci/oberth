package installer_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestStoreIngressRefusesToStrandScheduledBackups(t *testing.T) {
	t.Parallel()
	f, maintenance := maintenanceFixture(t)
	pod := backupSchedulePod(t)
	pod.Labels = nil
	cron := &batchv1.CronJob{ObjectMeta: metav1.ObjectMeta{Name: "oberth-backup", Namespace: "oberth"}, Spec: batchv1.CronJobSpec{
		JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{Template: pod}},
	}}
	if _, err := f.client.BatchV1().CronJobs("oberth").Create(t.Context(), cron, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	applies := len(f.charts.Applies)
	_, err := maintenance.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	assertBackupNetworkRefusal(t, err)
	if len(f.charts.Applies) != applies {
		t.Fatal("an incompatible backup schedule changed the installation")
	}
	cron.Spec.JobTemplate.Spec.Template = backupSchedulePod(t)
	if _, err = f.client.BatchV1().CronJobs("oberth").Update(t.Context(), cron, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	plan, err := maintenance.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal("reapplied schedule must allow upgrade", err)
	}
	defer plan.Plan.Close()
	// Recheck immediately before writes: a post-review schedule change cannot
	// strand the operator's next backup behind the new ingress policy.
	cron.Spec.JobTemplate.Spec.Template.Labels = nil
	if _, err = f.client.BatchV1().CronJobs("oberth").Update(t.Context(), cron, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err = maintenance.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	assertBackupNetworkRefusal(t, err)
	if len(f.charts.Applies) != applies {
		t.Fatal("schedule changed after review but the chart was applied")
	}
}

func TestStoreIngressWaitsForOlderBackupJobs(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"running", "complete", "failed"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := setup(t)
			pod := corev1.PodTemplateSpec{Spec: corev1.PodSpec{ServiceAccountName: "oberth-backup"}}
			job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "oberth-backup-old", Namespace: "oberth"}, Spec: batchv1.JobSpec{Template: pod}}
			if state == "complete" {
				job.Status.Succeeded = 1
			}
			if state == "failed" {
				job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
			}
			if _, err := f.client.BatchV1().Jobs("oberth").Create(t.Context(), job, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			plan, err := f.engine.Prepare(t.Context(), f.release, f.choices)
			if state == "running" {
				assertBackupNetworkRefusal(t, err)
				return
			}
			if err != nil {
				t.Fatal("completed backups must not block installation", err)
			}
			plan.Close()
		})
	}
}

func assertBackupNetworkRefusal(t *testing.T, err error) {
	t.Helper()
	var problem *installer.Problem
	if !errors.As(err, &problem) || problem.Code != "backup-network" || len(problem.Reason) > 40 ||
		!strings.Contains(problem.Remedy, "backup --print-schedule") || !strings.Contains(problem.Remedy, "finish older backup Jobs") {
		t.Fatal("upgrade did not explain how to preserve scheduled backups", err)
	}
}
