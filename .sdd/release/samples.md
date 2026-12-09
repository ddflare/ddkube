# Make the samples apply cleanly

Status: proposed. Detail and review before implementing.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`config/samples/kustomization.yaml`](../../config/samples/kustomization.yaml)
applies the ConfigMap, Cloudflare, and NoIP samples. The DDNS samples
reference Secrets that do not exist, so `kubectl apply -k config/samples`
leaves two registrations with `Ready=False` and reason
`ProviderConfigurationError`.

## Proposed change

- Apply only the ConfigMap sample from the kustomization. It needs no
  credentials and becomes Ready on any cluster.
- Keep the Cloudflare and NoIP samples as standalone files. Add a
  commented example Secret to each, using the `token` formats in
  [the provider docs](../../docs/providers.md).

## Acceptance checks

- `kubectl apply -k config/samples` on Kind creates one registration that
  becomes `Ready=True`.
- The DDNS sample files show the matching Secret format.

## Commits

1. Apply only the ConfigMap sample by default.

## Open questions

- Should the samples set a namespace, or keep using the current context's
  namespace?
