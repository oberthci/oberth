# Common shape replay

These four workflows require Oberth fix/resume assistance enabled, the installed
helper image, and Argo Workflows v4.0.16. Submit one fixture through Oberth using
the installation's normal repository admission flow. Repair `/work/defect` to
`fixed` (or repair `/work/Dockerfile` to `FROM scratch` for container-build), then
explicitly resume the held build. Retry has two ordinary failed attempts before
the final attempt holds. The test step consumes the repaired build's artifact.

## Artifact installation prerequisites

The YAMLs use `minio:9000`, HTTP, bucket `shapes`, and `useSDKCreds: true` for
both producer outputs. The installation must supply all of the following before
submission; endpoint and bucket alone are insufficient:

1. A MinIO service reachable as `minio:9000` from workflow Pods in their namespace
   (or a service alias in that namespace), with the `shapes` bucket already created.
   Use an isolated walk installation/network: the fixture endpoint uses HTTP.
2. A dedicated MinIO principal with `s3:GetBucketLocation`, `s3:ListBucket` and
   `s3:ListBucketMultipartUploads` on `arn:aws:s3:::shapes`, and `s3:GetObject`,
   `s3:PutObject`, `s3:AbortMultipartUpload` and `s3:ListMultipartUploadParts` on
   `arn:aws:s3:::shapes/*`. Its access and secret keys must match the next Secret.
3. A Kubernetes Secret named `shapes-artifacts` in **each workflow namespace**,
   with keys `accessKey` and `secretKey`. For example, with credential files
   supplied by the installation operator:

   ```sh
   kubectl -n "$WORKFLOW_NAMESPACE" create secret generic shapes-artifacts \
     --from-file=accessKey=/secure/minio-access-key \
     --from-file=secretKey=/secure/minio-secret-key
   ```

4. Merge `executor-config.yaml` into the installed workflow-controller's config.
   In its ConfigMap this is the `data.executor` YAML string:

   ```yaml
   data:
     executor: |
       env:
       - name: AWS_ACCESS_KEY_ID
         valueFrom:
           secretKeyRef: {name: shapes-artifacts, key: accessKey}
       - name: AWS_SECRET_ACCESS_KEY
         valueFrom:
           secretKeyRef: {name: shapes-artifacts, key: secretKey}
   ```

   Preserve existing executor settings. Verify the controller has loaded the
   config before submitting new workflows. Argo adds these selectors to its
   `init` and `wait` executors; the workflow's main, init-defect and service
   containers do not receive them. Do not add Secret selectors to the authored
   artifacts or containers: that changes hold eligibility. No IAM service or
   cloud identity is needed with this setup. Do not add an AWS session token for
   these static MinIO credentials.

## Offline evidence boundary

`TestCommonShapesNative` checks admission, generated native Pods, helper commands,
repair/resume in the same Pod identity, downstream references and cycle accounting.
It resolves both outputs' credentials through Argo's pinned native S3 driver with
synthetic executor Secret data and intercepts IAM requests. It also checks native
executor credential injection and absence from authored containers.

The HTTP service, Dockerfile/tar builder and byte-copy artifact transport are host
stand-ins. The test does not execute container images, upload/download real S3
objects, capture a repository patch through MCP, or measure time saved. Those
checks still require an installation replay; these fixtures are not a recorded
production walk.
