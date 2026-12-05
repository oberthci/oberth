package installer

import (
	"context"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Refuse before restricting a scheduled backup that still needs its Pod label.
// The operator owns the CronJob; the installer never rewrites it or its Jobs.
func (e *Engine) checkStoreNetworkClients(ctx context.Context, p *Plan) error {
	values, err := inputs(p.release.chart, p.request.Values, p.choices.Namespace)
	if err != nil {
		return err
	}
	if settingText(values, "secretStore", "bundled") != "on" {
		return nil
	}
	cron, err := e.Cluster.Client.BatchV1().CronJobs(p.choices.Namespace).Get(ctx, "oberth-backup", metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return problem("cluster", err)
	}
	if err == nil && backupNeedsNetworkLabel(cron.Spec.JobTemplate.Spec.Template) {
		return problem("backup-network", nil)
	}
	jobs, err := e.Cluster.Client.BatchV1().Jobs(p.choices.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return problem("cluster", err)
	}
	for _, job := range jobs.Items {
		if !backupJobFinished(job.Status) && backupNeedsNetworkLabel(job.Spec.Template) {
			return problem("backup-network", nil)
		}
	}
	return nil
}

func backupNeedsNetworkLabel(pod corev1.PodTemplateSpec) bool {
	return pod.Spec.ServiceAccountName == "oberth-backup" && pod.Labels["app.kubernetes.io/name"] != "oberth-backup"
}

func backupJobFinished(status batchv1.JobStatus) bool {
	if status.CompletionTime != nil || status.Succeeded > 0 {
		return true
	}
	for _, condition := range status.Conditions {
		if condition.Status == corev1.ConditionTrue && (condition.Type == batchv1.JobComplete || condition.Type == batchv1.JobFailed) {
			return true
		}
	}
	return false
}

func reviewStoreNetwork(p *Plan, values map[string]any) []string {
	if p.history.Deployed.Number == 0 || settingText(values, "secretStore", "bundled") != "on" {
		return nil
	}
	return []string{"Store ingress: TCP 8200 server, runs, backup, peers; TCP 8201 peers."}
}
