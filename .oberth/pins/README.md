The owner creates the signing key pair at the first release and places only the
public PEM at `internal/releaseverify/release-cosign.pub`. The verifier embeds
that single file; its empty unprovisioned contents cannot verify a release.
The private key belongs in the signing step's granted secret, never this tree.

Run `sh hack/release-pin.sh <public-key-file>` to update the canonical PEM and fetcher.
The printed canonical PEM SHA-256 hashes PEM text; use `--replace` for a different key.
`make check` verifies the embedded key and canonical-file hash; an empty pin is unprovisioned.

`base-image.digest` contains the reviewed OCI index digest (`sha256:...`) of a
locally prepared, two-platform base layout. The layout supplies `/usr/bin/git`
with the exact `internal/staticgit` pins, runtime certificates and directories.
Run `hack/base-image/check.sh --base <layout>` offline before accepting a pin.

`base-image.repository` and `base-image.digest` name one public repository and
its exact reviewed two-platform OCI index. Both workflows fetch that pair into
their run's work volume and verify it before building bytes; they use no shared
base cache. Publish and read back a qualified pin before landing it, following
[the base publication commands](../../hack/base-image/README.md).

`hack/gate-pins` holds the exact Go and linter versions shared by all gates,
including `make build-bytes` and `make release-bytes`. The shared preflight
checks local versions and disables automatic Go toolchain selection.
It also declares the coder gate's minimum Python version; the coder gate pins
one compatible interpreter for its Python steps and Go-spawned contracts.

The build's `store-check` init container copies the store executable from the
same digest-pinned image as `storeNative.server.image` in the chart values.
`TestBuildRunsPinnedStoreCheck` requires those pins to match. Image preparation
uses the ordinary native image pull and cache; unavailable pinned bytes fail the
step without a download fallback. The test has no publisher credentials.

`oberth/policy/names` is the private names policy's public secret path in
`.oberth/build.yaml`. Store and grant it to `lint-and-guards-pass` before the
first push; only its guard command receives the delivered file's path.
`oberth/policy/identity` beside it holds the repository identity, one
`Name <email>` line, that every commit's author and committer must match; only
the guard command receives it, as Git configuration.
