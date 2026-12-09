# Make the samples apply cleanly

Status: implemented.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`config/samples/kustomization.yaml`](../../config/samples/kustomization.yaml)
applies the ConfigMap, Cloudflare, and NoIP samples. The DDNS samples
reference Secrets that do not exist, so `kubectl apply -k config/samples`
leaves two registrations with `Ready=False` and reason
`ProviderConfigurationError`.

## Proposed change

- Apply only the ConfigMap sample from the kustomization. It needs no
  credentials and becomes Ready on any cluster. Keep the
  `+kubebuilder:scaffold:manifestskustomizesamples` marker.
- Keep the Cloudflare and NoIP samples as standalone files. Above each
  registration, add a commented example Secret with `type: Opaque` and a
  `stringData.token` key, using the formats in
  [the provider docs](../../docs/providers.md):

  | Sample | Secret name | `token` placeholder |
  | --- | --- | --- |
  | Cloudflare | `cloudflare-credentials` | `<Cloudflare API token>` |
  | NoIP | `noip-credentials` | `<username>:<password>` |

  Comments above the Secret explain how to use the file (create the
  Secret, then run `kubectl apply -f` on the sample) and state the `token`
  format, so users need not open the provider docs.
- Set no namespace in the samples. They use the current context's
  namespace, following the kubebuilder convention. Users can pass `-n`. The
  ConfigMap backend writes its record in the registration's namespace, so
  the default sample works in any namespace.

## Acceptance checks

- `kubectl kustomize config/samples` renders only `dnsregistration-sample`.
- `kubectl apply -k config/samples` on Kind creates one registration that
  becomes `Ready=True`.
- The DDNS sample files show the matching Secret format, and uncommenting
  the Secret gives a valid manifest.

## Commits

1. Apply only the ConfigMap sample by default.
