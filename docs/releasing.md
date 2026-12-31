# Release a tested commit
## Rehearse without a tag
Commit `.oberth/rehearse.yaml` as a [CI workflow](pipelines.md). Reuse your release test scripts.
Use test inputs for tag values. Omit signing, publishing, release grants and dependent steps.
Push a new branch or commit. Follow the receipt’s run. This cannot replace a passing build.
`git push oberth HEAD:refs/heads/rehearse -o oberth.run=1 -o oberth.file=.oberth/rehearse.yaml`
## Release your project
Put your publisher in `.oberth/release.yaml`; provision [grants](pipelines.md#secrets-and-identity).
As administrator, promote a full commit ID from any directory with `--repo`.
Save local work: promotion may leave local `HEAD` behind. Fetch and check out its printed commit:
```sh
oberth promote <tested-commit-sha> --repo <repository>
git fetch -- oberth refs/heads/<default-branch>
git switch --detach <resulting-commit-sha>
# Wait for passing, unassisted CI; if default moved, inspect its head and evidence first.
oberth release v0.1.0
```
Release checks grants and eligibility before tagging; refusals create none. Follow grant remedies.
Tags need the same commit; confirm the run and [receipt](operations.md#retention-and-publication).
`check --local` selects no release run or release-tier grants; `release` tags without a dry run.
## Agent promotion
Use a passed unassisted run for the exact commit. Uplinks need `uplinks_may_promote: true` in
`.oberth/promotion.yaml`; `allow_without_branch_ci: true` permits fresh CI without branch evidence.
`{"require_review":1}` (default 0) needs one non-pusher’s latest `ok` on the exact source SHA
at preparation. A later `changes` verdict cannot stop that promotion. An incomplete diff needs `ok`.
`{"require_review":1,"review_paths":["src/*"]}`. Up to 32 repo-relative globs match across folders.
Invalid policy warns admins and requires branch CI without review. Others cannot promote.
Active or failed builds including reviewer reruns block. Skip only neutral cancellations with
matching build-file, template and defaults versions. Missing or unknown evidence blocks. Limit 400.
Direct default-branch pushes refuse. Blocked cancellations name run/status. Assist refusals say why.
## Maintainer release preparation
`vX.Y.Z`, packaging `-rN` and prerelease `-rc.N` release (N ≥ 1; no leading zeros or suffix mixes):
- `version`: never reused, above passed/in-flight releases in MAJOR.MINOR; rc.1 < rc.2 < base < r1.
- `release-tested-commit`: the tag's peeled commit, for lightweight and annotated tags.
- `release-default-commit`: the exact default head used by the server's Git ancestry check.
- `release-build-status`: `passed` from the latest admitted `.oberth/build.yaml` run on that commit.
Missing, active, failed or assisted builds refuse; rebuild before pushing. Releases and admin reruns
need fresh forge ancestry. Reruns retain facts, check floors and refuse identity/assistance changes.
`oberth run rerun <run-id>` by an admin enters release with fresh facts for CI-only suffix tags
after upgrade; no release was published. [Tag routing](pipelines.md#build-tags-and-release-tags).
`release-config.origin`: `https://github.com/oberthci/oberth/releases/download`; tag assets only.
[Canonical address](../internal/releaseverify/origin.go); scripts refuse other addresses.
Signatures are checked only against the committed pinned key; no public log is used.
## Release Oberth through Oberth
Push green CI, promote, wait for the promotion to deliver, then release strictly above `latest`.
The release pipeline prepares the base and signer, builds, signs, pushes both images to the
registry, publishes the tag's GitHub release (`-rc.N` is a prerelease, never latest), verifies
in a clean Pod and advances `latest`. The build checks source; only signing gets the long-lived key,
only the image push the registry key, only publish/finalize the GitHub token. Branch CI reaches
neither credentials nor the release cache. Admission creates the GitHub tag, using the version.
Only admins may rerun releases; agents can release the next version. Reruns rebuild and sign again,
keep published releases and their signatures, and complete drafts.
Edit [resources](../.oberth/pipeline-resources.yaml): storage and HTTPS origin; apply in the
pipeline namespace. Set both .oberth/release.yaml mutexes to `upstream/org/repo/release-publish`.
Semaphores are refused. Caches need uid/gid 65534 access. Build/walk caches are public seeds;
only unarmed warm/save steps write them. Lint writes its own run claim. Then grant:
```sh
oberth access allow --kind pvc --tier ci '<repo>' 'build-cache'
oberth access allow --kind pvc --tier ci '<repo>' 'walk-cache'
oberth access allow --kind pvc --tier release '<repo>' 'release-cache'
oberth access allow --kind configmap '<repo>' '.oberth/release.yaml' \
  'release-published-immutable' 'release-config'
oberth access allow --kind configmap '<repo>' '.oberth/release.yaml' \
  'release-verifies-from-clean-pod' 'release-config'
oberth access allow --kind configmap '<repo>' '.oberth/release.yaml' \
  'latest-advanced-monotonic' 'release-config'
oberth secret put --repo '<repo>' --file .oberth/build.yaml --step policy-names-pass \
  oberth/policy/names < <private-names-file>
oberth secret put --repo '<repo>' --file .oberth/build.yaml --step policy-names-pass \
  oberth/policy/identity < <identity-file>
```
Both stay outside Git; pushers can read them. The identity is the commits' one `Name <email>` line.
## Registry writer key
The owner runs Terraform to create the service account, grant writer access only to this image
repository and enable immutable tags. Terraform must not create or store the private key in state.
With Google Cloud CLI (`gcloud`), the owner pipes a JSON key directly into the store:
```sh
gcloud iam service-accounts keys create /dev/stdout --iam-account '<writer-email>' | \
  oberth secret put --repo '<repo>' --file .oberth/release.yaml --step release-images-pushed \
  oberth/data/release/registry-key
```
Only that step reads it, using `_json_key` and a mode-0600 Docker config on memory-backed
`/run/private`; the config is deleted on exit. Rotate by storing a new key, verify a release, then
revoke the old key in IAM; to stop pushes, revoke its step grant and the key. An existing tag with
the same digest passes; a different digest refuses. The other release secrets are:
- `oberth/data/release/signing` (step `release-files-signed`): the pinned private
  `$RELEASE_WORK/release.key`.
- `oberth/data/release/github-token` (steps `release-published-immutable` and
  `latest-advanced-monotonic`): a token with read/write contents on this repository only.
```sh
oberth secret put --repo '<repo>' --file .oberth/release.yaml --step release-files-signed \
  oberth/data/release/signing < <private-key-file>
oberth secret put --repo '<repo>' --file .oberth/release.yaml --step release-published-immutable \
  oberth/data/release/github-token < <github-token-file>
oberth secret put --repo '<repo>' --file .oberth/release.yaml --step latest-advanced-monotonic \
  oberth/data/release/github-token < <github-token-file>
```
Creating objects grants nothing. Follow refusal remedies. `secretstore exec` delivers files under
`OBERTH_SECRETS_DIR` without exporting values. [Check](pipelines.md#start-with-a-complete-file)
grants for local YAML. [VM walk](../.oberth/walk-vm.yaml) uses [file selection](pipelines.md).
Its [setup](../.oberth/resources/walk-vm.yaml) includes the VM capability and SSH exception.
## First release by hand
Use Linux amd64, Go **go1.26.10**, Python 3, curl, Git, make, grep and `sha256sum` in a clean tree.
The registry recipe also needs GNU `stat`, shell `test` and `find`. Keep work private. Allow 12 GiB
and eight minutes (more cold), plus 0.7 GiB in `$TMPDIR`. Have registry write access and a
repository release-write token. Choose a release tag as above above `latest` (404 means no floor):
```sh
export RELEASE_ORIGIN=https://github.com/oberthci/oberth/releases/download
curl --silent https://api.github.com/repos/oberthci/oberth/releases/latest | grep '"tag_name"'
export VERSION="<version-above-latest>"
export PATH="<go1.26.10-directory>/bin:$PATH" GOTOOLCHAIN=local
go version
export RELEASE_WORK="$HOME/work/oberth/release-$VERSION"
export RELEASE_PRIVATE="$RELEASE_WORK/private" RELEASE_SHARED="$RELEASE_WORK/shared"
export RELEASE_DIR="$RELEASE_WORK/dist" RELEASE_VERIFY_DIR="$RELEASE_WORK/verify"
export RELEASE_TOOL="$RELEASE_WORK/oberth-release" RELEASE_BASE="$RELEASE_WORK/base-image"
export RELEASE_CACHE_A="$RELEASE_WORK/cache-a" RELEASE_CACHE_B="$RELEASE_WORK/cache-b"
export GOTMPDIR="$HOME/.cache/go-tmp" TMPDIR="$HOME/.cache/go-tmp"
mkdir -p "$RELEASE_PRIVATE" "$RELEASE_SHARED" "$RELEASE_VERIFY_DIR" "$GOTMPDIR"
chmod 700 "$RELEASE_WORK" "$RELEASE_PRIVATE"
bash hack/release.sh prepare-signing
export PATH="$RELEASE_PRIVATE:$PATH"
```
`go version` must show the pinned version. `prepare-signing` downloads and checks `cosign` v3.1.1:
https://github.com/sigstore/cosign/releases/download/v3.1.1/cosign-linux-amd64 SHA256
`ae1ecd212663f3693ad9edf8b1a183900c9a52d3155ba6e354237f9a0f6463fc`; exit 0 means the tool is ready.
Create an empty-password key, pin its public half, and commit. Save it in encrypted offline custody.
After replacing the signing key, run upgrades with the new release's client; an older client pins
the earlier key and refuses the new release. Pinning prints the public key hash and updated paths:
```sh
COSIGN_PASSWORD= cosign generate-key-pair --output-key-prefix "$RELEASE_WORK/release" </dev/null
sh hack/release-pin.sh "$RELEASE_WORK/release.pub"
git add internal/releaseverify/release-cosign.pub agent/skills/oberth/fetch-oberth
git commit -m "Pin release verification key"
```
Publish and test that pin commit on the public default branch, then check out its exact full ID.
The built commit must be that public pinned commit. These scripts create no tag. Follow the
[base publication procedure](../hack/base-image/README.md#publish-the-qualified-release-base).
Keep its public digest readback; fetch the verified base and build twice with independent caches:
```sh
git switch --detach "<public-pinned-commit>"
git rev-parse HEAD
bash hack/prepare-base.sh
make release-bytes
go build -p=2 -buildvcs=false -o "$RELEASE_TOOL" ./cmd/oberth-release
grep -E '"commit"|sha256:' "$RELEASE_DIR/release.json"
```
Base preparation exits 0 after checking its pin; the build prints “Release bytes built.” Compare
the printed record's commit with HEAD. Deliver the key and sign offline with closed input:
```sh
export OBERTH_SECRETS_DIR="$RELEASE_WORK/secrets"
mkdir -p "$OBERTH_SECRETS_DIR/oberth/data/release"
chmod 700 "$OBERTH_SECRETS_DIR" "$OBERTH_SECRETS_DIR/oberth/data/release"
cp "$RELEASE_WORK/release.key" "$OBERTH_SECRETS_DIR/oberth/data/release/signing"
chmod 600 "$OBERTH_SECRETS_DIR/oberth/data/release/signing"
bash hack/release.sh sign
"$RELEASE_TOOL" verify --dir "$RELEASE_DIR" --version "$VERSION"
```
Signing prints “Release signature verified.”; local verification prints “Release verified.”
Use the repository-limited JSON key above. Mount `/run/private` as tmpfs before registry login:
```sh
test "$(stat -f -c %T /run/private)" = tmpfs
export DOCKER_CONFIG=/run/private/registry
"$RELEASE_TOOL" registry-login --key-file "<registry-key-file>" \
  --dir "$DOCKER_CONFIG" --registry europe-west4-docker.pkg.dev
"$RELEASE_TOOL" registry-push --dir "$DOCKER_CONFIG" --layout "$RELEASE_DIR/oberth.oci" \
  --target "europe-west4-docker.pkg.dev/skipopsmain/oberth/oberth:$VERSION"
"$RELEASE_TOOL" registry-push --dir "$DOCKER_CONFIG" \
  --layout "$RELEASE_DIR/oberth-source-plugin.oci" \
  --target "europe-west4-docker.pkg.dev/skipopsmain/oberth/oberth-source-plugin:$VERSION"
find "$DOCKER_CONFIG" -depth -delete
"$RELEASE_TOOL" publish --dir "$RELEASE_DIR" --version "$VERSION" --origin "$RELEASE_ORIGIN" \
  --token-file "<github-token-file>"
bash hack/release.sh verify
"$RELEASE_TOOL" finalize --dir "$RELEASE_DIR" --version "$VERSION" --origin "$RELEASE_ORIGIN" \
  --token-file "<github-token-file>" --receipt "$RELEASE_SHARED/verified.json"
```
Clean verification compares registry digests with the record's images. Push the tag to GitHub first,
at the signed commit. Publish checks it, public image reads and existing assets before uploading a
draft. It confirms and publishes without making it latest; it prints version, file count and
destination. Clean verification prints “Release verified.” and writes the receipt. Finalize prints
where `latest` points; if it stays newer, nothing moved and exit 0 is intentional. Keep signed bytes
for identical retries; other bytes for a published asset refuse. Retain the receipt and build
evidence. By hand the token reaches the tool only as `--token-file <path>`: a file only you can read
(mode 600) outside `$RELEASE_DIR`, else it refuses. Publish uploads only the ten signed file names.
After confirming encrypted offline key custody, delete both plaintext copies:
```sh
python3 -c 'import pathlib,sys; [pathlib.Path(p).unlink() for p in sys.argv[1:]]' \
  "$RELEASE_WORK/release.key" "$OBERTH_SECRETS_DIR/oberth/data/release/signing"
```
## Release accounts
Release tags need exact repo/file/step [grants](operations.md#grants-and-secrets). Renames need
new grants. See the [release account-name rule](../internal/identityname/name.go).
Branches and ordinary tags use CI accounts regardless of YAML.
## Verify downloaded bytes
Release files are the assets of `https://github.com/oberthci/oberth/releases/tag/<version>`.
`oberth-release <operation> --help` lists flags. Build from the trusted committed pin. Put the
checksum list, bundle, record and release files in a clean directory, then run:
```sh
oberth-release verify --dir <download-directory> --version <version>
```
Only the pinned key and signed digests decide trust. Versioned objects are create-only; the
[fetcher](../agent/skills/oberth/fetch-oberth) and installer verify before changing local state.
Clean verification checks public images and CLI version before issuing the `latest` receipt.
Clean-Pod verification allows 30 seconds plus the staged file size at 128 KiB/s, rounded up
to whole seconds. A missing file uses its byte cap. Only fresh downloads are verified.
Redirects and existing retries (up to four attempts per hop) share the file's deadline.
Connection setup has a 30-second limit. Transfers below 1 byte/s for 30 seconds time out.
Timeouts stop verification and name the file without printing the address or response.
The workflow's 3,600-second deadline is a budget, not a measured time.
