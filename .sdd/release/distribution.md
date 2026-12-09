# Publish an installable release

Status: detailed.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

- The [`Makefile`](../../Makefile) defaults to `IMG ?= controller:latest`.
  No image is published.
- There is no `dist/install.yaml`, so users must build from source.

## Proposed change

- Set the default image in the `Makefile` to
  `quay.io/ddflare/ddkube:0.1.0-alpha` and bump it for each release. Leave
  the scaffold's `PLATFORMS` and `docker-buildx` unchanged.
- Generate `dist/install.yaml` with `make build-installer` and commit it.
  The target writes the image into `config/manager/kustomization.yaml`;
  restore that file afterwards, as after `make deploy`.
- Add a release workflow, `.github/workflows/release.yml`, adapted from
  ddflare's `container-image.yaml` and `releaser.yaml` in one file:
  - It runs on pushed `v*` tags, and on `workflow_dispatch` with a
    `push-image` input that defaults to `false`. A manual run on `main`
    builds the image without pushing it.
  - Top-level `permissions: {}`. The job gets `contents: read`, and
    `id-token: write` for keyless cosign signing.
  - It logs in to `quay.io` with the repository secrets `QUAY_USERNAME`
    and `QUAY_PASSWORD`, from a quay robot account with write access to
    `ddflare/ddkube`.
  - The image tag is the git tag without the leading `v`: `v0.1.0-alpha`
    publishes `quay.io/ddflare/ddkube:0.1.0-alpha`. A manual run uses
    `dev-<sha>`.
  - On tag runs, it fails before pushing unless `dist/install.yaml`
    references exactly `quay.io/ddflare/ddkube:<tag without v>`. This
    catches a tag cut without regenerating the bundle.
  - It builds the existing `Dockerfile` for `linux/amd64`, `linux/arm64`,
    and `linux/arm/v7` with QEMU, as ddflare does, with an SBOM and
    `provenance: mode=max`. It then signs the digest with cosign and
    verifies the signature against this workflow's identity.
  - Actions are pinned by SHA, at the versions ddflare uses.
- Document installing from the bundle URL in the README:
  `kubectl apply -f https://raw.githubusercontent.com/ddflare/ddkube/v0.1.0-alpha/dist/install.yaml`.
  Install a release first; keep the current steps under "Build from
  source". Uninstall with `kubectl delete -f` on the same URL.

### One-time setup

Done by the maintainer before the first tag:

- Create the public quay repository `ddflare/ddkube`.
- Add a robot account with write access to it, and store its credentials
  as the GitHub repository secrets `QUAY_USERNAME` and `QUAY_PASSWORD`.

### Release procedure

1. Bump `IMG`, run `make build-installer`, restore
   `config/manager/kustomization.yaml`, and update the README URL.
   Commit.
2. Run the release workflow manually on `main` as a dry run.
3. `git tag -s v0.1.0-alpha` and push the tag. The workflow publishes and
   signs the image.

## Acceptance checks

- The tag run pushes a signed multi-arch image to quay.
- `kubectl apply -f dist/install.yaml` on a fresh Kind cluster, with no
  image loaded, pulls the published image, and the ConfigMap sample becomes
  `Ready=True`.
- `dist/install.yaml` references `quay.io/ddflare/ddkube:0.1.0-alpha` and
  no other image.
- Every README command in the install and uninstall sections runs as
  written.

## Commits

1. Set the default image and generate the install bundle.
2. Publish the image from a release workflow.
3. Document installing a release.

## Risks

- quay must accept the buildx attestation manifests and the cosign
  signatures. If it rejects them, drop `sbom` and `provenance` first.
- The arm images build under emulation, which is slower than
  cross-compiling. It keeps the `Dockerfile` unchanged.

## Answers to the earlier open questions

- **Registry.** `quay.io/ddflare/ddkube`. Image tags drop the leading `v`
  of the git tag.
- **Release workflow.** Added now; images are published on tags, not
  pushed by hand.
- **Helm chart.** Not for the first release. The bundle is enough.
- **ddflare.** v0.1.0-alpha keeps the untagged ddflare pseudo-version
  `v0.8.1-0.20261030193607-d55073279b18`. Upgrading ddflare is tracked in
  [Post-MVP](../ROADMAP.md#post-mvp).
