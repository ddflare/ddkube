# Publish an installable release

Status: proposed. Detail and review before implementing.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

- The [`Makefile`](../../Makefile) defaults to `IMG ?= controller:latest`.
  No image is published.
- There is no `dist/install.yaml`, so users must build from source.
- [`go.mod`](../../go.mod) pins ddflare to the untagged pseudo-version
  `v0.8.1-0.20261030193607-d55073279b18`.

## Proposed change

- Set the default image to the project registry.
- Generate `dist/install.yaml` with `make build-installer` for each release
  and commit it at the release tag.
- Document installing from the bundle URL in the README.
- Before tagging ddkube `v0.1.0-alpha`, tag a ddflare release with the required
  changes and depend on that tag.
- Optionally, add a GitHub workflow that builds and pushes a multi-arch
  image on tags.

## Acceptance checks

- `kubectl apply -f dist/install.yaml` on Kind installs a working
  controller that pulls the published image.
- `go.mod` references a tagged ddflare version.

## Commits

1. Depend on the tagged ddflare release.
2. Set the default image and generate the install bundle.
3. Optionally, publish images from a release workflow.

## Open questions

- Registry: `ghcr.io/ddflare/ddkube`?
- Add the release workflow now, or push images manually for v0.1.0-alpha?
- Is a Helm chart needed for the first release?
