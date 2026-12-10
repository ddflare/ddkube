# Publish an installable release

Status: implemented. The image and the release are published when
`v0.1.0-alpha` is tagged.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

- The [`Makefile`](../../Makefile) defaults to `IMG ?= controller:latest`.
  No image is published.
- There is no install bundle, so users must build from source.

## Proposed change

- Derive the image tag from git in the `Makefile`:
  `VERSION` is `git describe --tags --always --dirty` without the leading
  `v`, and `IMG ?= quay.io/ddflare/ddkube:$(VERSION)`. On the tagged commit,
  `v0.1.0-alpha` gives `quay.io/ddflare/ddkube:0.1.0-alpha`. Other commits
  give tags such as `0.1.0-alpha-3-gabc1234`, with `-dirty` for uncommitted
  changes, so a local image is never `latest` and `kind load` keeps
  working. Without git, `VERSION` is `dev`. `VERSION` is evaluated once
  per `make` run with `:=`, so a `VERSION` environment variable does not
  change it; `make VERSION=...` still does. Leave the scaffold's
  `PLATFORMS` and `docker-buildx` unchanged.
- Do not commit the install bundle. The release workflow generates it with
  `make build-installer` and attaches `install.yaml` to the GitHub release.
  Ignore `dist/` so a local `make build-installer` is not committed by
  mistake.
- Add two workflows, split like ddflare's `container-image.yaml` and
  `releaser.yaml`. Both have top-level `permissions: {}`; each job gets only
  what it needs. Actions are pinned by SHA: ddflare's versions, `setup-go`
  as in the other ddkube workflows, and the artifact actions.
  - **`.github/workflows/container-image.yml`** builds, pushes, and signs
    the image. It runs from `workflow_dispatch` or `workflow_call`, with a
    `push-image` input (default `false` when run by hand), and returns the
    image name as the `img` output. It checks out the full history, sets up
    Go from `go.mod` (the Makefile runs `go env` when parsed), and reads
    `IMG` from the Makefile. On branches, a publishing run fails if `HEAD`
    is tagged: `main` right after a release would otherwise rebuild and
    re-sign the release image with the branch identity. It builds the
    existing `Dockerfile` for `linux/amd64` and `linux/arm64` with QEMU,
    with an SBOM and `provenance: mode=max`. When publishing, it logs in to
    quay with the secrets `QUAY_USERNAME` and `QUAY_PASSWORD`, pushes, signs
    the digest with keyless cosign, and verifies the signature against
    `container-image.yml@<ref>`. The identity is the same whether the
    workflow runs alone or is called by the release workflow.
  - **`.github/workflows/release.yml`** runs only on pushed `v*` tags, in a
    concurrency group per tag. Its jobs:
    - **`image`** calls `container-image.yml` with `push-image: true`,
      passing `contents: read`, `id-token: write`, and the quay secrets.
    - **`bundle`** (`contents: read`) runs `make build-installer` with the
      image job's `img` and uploads `dist/install.yaml` as a workflow
      artifact, overwriting it when the jobs are re-run.
    - **`release`** (`contents: write`) creates the GitHub release with
      generated notes and `install.yaml` attached, marked as a prerelease
      when the tag has a `-`. If the release exists, it replaces the asset.
      It runs no project code.
- Document installing from the release asset in the README:
  `kubectl apply -f https://github.com/ddflare/ddkube/releases/download/v0.1.0-alpha/install.yaml`.
  Install a release first; keep the current steps under "Build from
  source". Uninstall with `kubectl delete -f` on the same URL. The Quick
  start applies the ConfigMap sample from its raw GitHub URL at the release
  tag, and the DNS provider section downloads the Cloudflare sample with
  `curl` for editing, so no clone is needed.
- Skip cert-manager in the e2e suite by default: the `Makefile` sets
  `CERT_MANAGER_INSTALL_SKIP ?= true` and passes it to `go test`. The
  suite code stays. This answers the [e2e](e2e.md#open-questions) open
  question.

### One-time setup

Done by the maintainer before the first tag:

- Create the public quay repository `ddflare/ddkube`.
- Add a robot account with write access to it, and store its credentials
  as the GitHub repository secrets `QUAY_USERNAME` and `QUAY_PASSWORD`.

### Release procedure

Keep the README on `main` matching a published release. Push the README
version bump together with its tag, so the tagged commit carries matching
instructions and the release URLs are missing only while the release
workflow runs.

1. Push the changes for the release to `main`, except the README version
   bump. Check that the test, lint, and e2e workflows passed.
2. Run the container image workflow manually on `main` as a dry run.
   Before the first release, run it once more with `push-image` checked:
   it pushes and signs the `git describe` tag of `main`, which tests the
   quay login, push, and cosign steps before the release tag exists.
3. Update every version reference in the README Install, Quick start, DNS
   provider, and Uninstall sections: the release and sample URLs, the
   install line, and the image name. Commit, and tag that commit with
   `git tag -a v0.1.0-alpha -m v0.1.0-alpha`.
4. Push both at once with `git push --atomic origin main v0.1.0-alpha`. The
   release workflow publishes and signs the image, then creates the
   release with `install.yaml`.

For v0.1.0-alpha, step 1 pushes everything on `main` except the README
version bump and this plan. Step 3 commits the README and then this plan,
and the tag goes on the last of those commits.

If a release run fails, re-run only the failed jobs: they reuse the pushed
image and the bundle artifact. Image builds are not reproducible, so
re-running the `image` job, re-running all jobs, or a manual run of the
container image workflow on the tag with `push-image` checked pushes a new
digest under the same tag. Do that only when the `image` job itself
failed. A manual container image run does not create the release.

## Acceptance checks

- The tag run pushes a signed multi-arch image to quay and creates a
  prerelease with `install.yaml`.
- `install.yaml` references `quay.io/ddflare/ddkube:0.1.0-alpha` and no
  other image.
- `kubectl apply -f` on the release URL, on a fresh Kind cluster with no
  image loaded, pulls the published image, and the ConfigMap sample becomes
  `Ready=True`.
- Every README command in the Install, Quick start, DNS provider, and
  Uninstall sections runs as written, from the release install path.

## Commits

1. Derive the image tag from git.
2. Skip cert-manager in the e2e suite by default.
3. Publish the image and the install bundle from release workflows.
4. Document installing a release.

## Risks

- Nothing makes the release wait for the test, lint, and e2e workflows on
  the tagged commit. Check that they passed on `main` before tagging.
- On the tagged commit, `make docker-push` or `make docker-buildx` while
  logged in to quay would overwrite the release image with an unsigned one.
  Push release images only from the workflow. The container image workflow
  refuses to publish from a branch whose `HEAD` is tagged.
- quay.io shows the buildx attestation entry of the image index as an
  extra `unknown/unknown` platform. It is cosmetic: Kubernetes selects the
  image by platform.
- The arm64 image builds under emulation, which is slower than
  cross-compiling. It keeps the `Dockerfile` unchanged.

## Answers to the earlier open questions

- **Registry.** `quay.io/ddflare/ddkube`. Image tags drop the leading `v`
  of the git tag.
- **Release workflow.** Added now; images are published on tags, not
  pushed by hand. Split like ddflare's: a reusable container image
  workflow, called by a release workflow that runs only on tags.
- **Install bundle.** A GitHub release asset generated by the workflow,
  not a committed `dist/install.yaml`. A committed bundle would have to
  name the image before its tag exists.
- **Platforms.** `linux/amd64` and `linux/arm64`. No `linux/arm/v7`.
- **cert-manager in e2e.** Skipped by default, code kept. ddkube has no
  webhooks and its metrics endpoint does not use cert-manager certificates,
  so nothing needs it today, but a later webhook or metrics certificate
  would. The Makefile sets `CERT_MANAGER_INSTALL_SKIP ?= true` and passes
  it to the suite; `make test-e2e CERT_MANAGER_INSTALL_SKIP=false`
  installs it.
- **Helm chart.** Not for the first release. The bundle is enough.
- **ddflare.** v0.1.0-alpha keeps the untagged ddflare pseudo-version
  `v0.8.1-0.20261030193607-d55073279b18`. Upgrading ddflare is tracked in
  [Post-MVP](../ROADMAP.md#post-mvp).

## Verification

On 2026-12-10, in a throwaway clone, the Makefile gave
`quay.io/ddflare/ddkube:0.1.0-alpha` on a commit tagged `v0.1.0-alpha` and
`quay.io/ddflare/ddkube:0.1.0-alpha-1-g126e61a` one commit later. In the
working tree it gave `64a12d1-dirty`, and an explicit `IMG` still wins.

`make build-installer IMG=quay.io/ddflare/ddkube:0.1.0-alpha` generated a
bundle with only that image, using the kustomize and controller-gen already
in `bin/`. On a fresh Kind cluster with that image built locally and
loaded, `kubectl apply -f dist/install.yaml` rolled out the controller with
`imagePullPolicy: IfNotPresent`. The ConfigMap sample became `Ready=True`
with reason `AddressMatches` after 61 seconds. Deleting the registrations
and then `kubectl delete -f dist/install.yaml` removed the registration,
the CRD, and the `ddkube-system` namespace.

Both workflows parse as YAML. `actionlint` was not available, so it was
not run.

quay.io supports every artifact the workflow pushes. On 2026-12-10,
anonymous reads of the public repository `quay.io/nebari/provenance-collector`
showed:

- An OCI image index with a buildx `attestation-manifest` entry
  (`unknown/unknown`), which is how buildx stores the SBOM and provenance.
- `GET /v2/<name>/referrers/<digest>` returning a cosign v3 referrer of
  type `application/vnd.dev.sigstore.bundle.v0.3+json`. quay.io implements
  the OCI 1.1 referrers API, so cosign v3 does not need its fallback tag.

Pending until the tag: the tag run and its release, and the README path
from the release URL with no image loaded: install, the Quick start and the
Cloudflare sample download from the raw URLs, and uninstall.
