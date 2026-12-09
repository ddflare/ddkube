# Write the README

Status: implemented.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`README.md`](../../README.md) is the kubebuilder template. The overview,
description, and contributing sections still contain `TODO(user)`, and it
does not explain what ddkube does or how to read its status. Some template
claims are wrong for this project: it lists Go v1.24.6+ while
[`go.mod`](../../go.mod) requires Go 1.26.0, and its license section
refers to an Apache 2.0 license with no `LICENSE` file in the repository.

## Proposed change

Rewrite the README for users who install the operator. Keep the README
self-contained for install, quick start, and status. Leave provider
credentials and known issues in [the provider docs](../../docs/providers.md)
and link to them. Sections, in order:

1. **Overview.** ddkube keeps one existing A record pointed at a static
   IPv4, or at the controller's discovered public IPv4, through
   Cloudflare, Dyn, or No-IP. A `ConfigMap` provider simulates a record in
   Kubernetes for trying it out. Include the Gateway API use case from the
   [functional spec](../functional-spec.md). Put a short alpha notice right
   below the overview that links to the known limitations section.
2. **How it works.** The Cloudflare example from the functional spec and
   one line per field: `fqdn` (immutable, one existing record),
   `address` (omit to discover the public IPv4 through
   `https://api.ipify.org` from the controller's egress),
   `provider.type` (immutable) and `credentialsSecretRef`, `pollInterval`
   (minimum `1m`, `5m` default for dynamic registrations, opt-in for
   static ones), and `updateCooldown` (minimum time between writes,
   default `5m`). Deleting a registration leaves the external record in
   place; the ConfigMap provider's record is garbage-collected.
3. **Prerequisites.** A Kubernetes cluster and `kubectl`. To build from
   source: Go 1.26, Docker (or another tool through `CONTAINER_TOOL`), and
   `make`. State the Kubernetes version that the e2e run used, read from
   the Kind node image, instead of the template's untested "v1.32+".
4. **Install.** From source until the [distribution](distribution.md)
   slice adds the release bundle and its `kubectl apply -f` URL. Kind
   steps:

   ```sh
   make docker-build IMG=ddkube:dev
   kind load docker-image ddkube:dev --name <cluster>
   make deploy IMG=ddkube:dev
   ```

   Use a tag other than `latest`: the manager sets no `imagePullPolicy`,
   so `latest` defaults to `Always` and Kind cannot use the loaded image.
   For other clusters, push to a registry with `make docker-push`.
   `make deploy` installs the CRD, RBAC, and manager into
   `ddkube-system`, so `make install` is not needed. Note that `make`
   fetches kustomize and controller-gen into `bin/` on first use and that
   `make deploy` rewrites the image in `config/manager/kustomization.yaml`.
5. **Quick start.** `kubectl apply -k config/samples`, then
   `kubectl get dnsregistrations -w`. Show the expected output: `Ready`
   goes from `False` to `True` after the one-minute verification delay.
   Show the resulting ConfigMap with `kubectl get configmap
   dnsregistration-sample -o yaml`. Clean up with
   `kubectl delete -k config/samples`.
6. **Use a DNS provider.** Create the credentials Secret and apply
   [the Cloudflare sample](../../config/samples/ddkube_v1alpha1_dnsregistration_cloudflare.yaml)
   with `kubectl apply -f`. Mention the NoIP sample, the `token` formats
   table, and the Secret access note in
   [the provider docs](../../docs/providers.md).
7. **Status.**
   - The `kubectl get` columns (`FQDN`, `Desired`, `Resolved`, `Ready`,
     `Age`), and `-o wide` for `Provider` and `Reason`. A blank `Desired`
     means the controller's discovered public IPv4.
   - The `Ready` reasons:

     | Reason | Status | Meaning |
     | --- | --- | --- |
     | `AddressMatches` | `True` | DNS returns the desired IPv4 |
     | `AddressMismatch` | `False` | DNS returns another address; a write follows unless the cooldown is active |
     | `UpdatePending` | `False` | A write was made and awaits confirmation by a lookup |
     | `UpdateFailed` | `False` | The provider returned an error; the message is credential-safe and details are in the controller log |
     | `ProviderConfigurationError` | `False` | Fix the Secret or the spec |
     | `LookupFailed` | `Unknown` | The DNS lookup failed; retried at the poll interval |
     | `AddressDiscoveryFailed` | `Unknown` | Public IPv4 discovery failed |

   - `status.lastResolvedAddress`, `status.pendingUpdate` (the reserved
     write, its time, and any error), and `status.updateCooldownUntil`
     (earliest next write, also after the pending write clears).
     `Ready=True` means ddkube's lookup confirmed the address; other
     resolvers may still cache the old answer.
   - To pick up a corrected Secret on a registration without
     `pollInterval`, edit an annotation.
8. **Known limitations.** The release is an alpha and not ready for
   production. A stalled provider update blocks reconciliation for every
   registration; link to
   [provider update deadlines](../../docs/providers.md#provider-update-deadlines).
   Link to the Cloudflare record validation and zone lookup issues. IPv4
   A records only.
9. **Uninstall.** Delete registrations first (`kubectl delete
   dnsregistrations --all -A`), then `make undeploy`. External records
   stay in place.
10. **Contributing.** `make test`, `make lint`, and `make test-e2e` on a
    dedicated Kind cluster, with a note that they download tools into
    `bin/`. Point to `make help` and to the design docs in
    [`.sdd/`](../functional-spec.md). Ask contributors to sign off
    commits for the DCO.
11. **License.** Apache 2.0, linking to `LICENSE`.

Drop the template's "Project Distribution" section. It is maintainer
guidance; the distribution slice owns the bundle, and no Helm chart is
planned.

## Acceptance checks

- No `TODO(user)` remains.
- Every command in the install, quick start, DDNS, and uninstall sections
  runs as written, except provider credentials.
- A new user can follow the install and quick start on a fresh Kind
  cluster to a `Ready=True` registration.
- The reasons table matches the reasons the controller sets.
- Every relative link resolves.

## Commits

1. Add the Apache 2.0 license.
2. Write the ddkube README.

## Answers to the earlier open questions

- **Depth.** One README for install, quick start, and status. Provider
  details stay in `docs/providers.md`.
- **License.** Add the standard Apache 2.0 text as `LICENSE`, unchanged.
  The README names Francesco Giudici as the copyright holder. The Go file
  headers and `hack/boilerplate.go.txt` still read `Copyright 2026.`
  without a holder.
- **Contributor sign-off.** The contributing section is rewritten anyway,
  so it asks contributors to sign off commits for the DCO.
- **Quick start verification.** Run once on Kind before committing.

## Verification

On 2026-12-10, on a fresh Kind v0.33.0 cluster running Kubernetes
v1.37.0, the README steps ran as written, from `make docker-build` through
`make undeploy`. The tools were already in `bin/`, so nothing was fetched
besides cached images. The sample became `Ready=True` with reason
`AddressMatches` 60 seconds after creation. The quick start output and
ConfigMap in the README come from that run. The Cloudflare sample, with a
placeholder token, reported `Ready=Unknown` with `LookupFailed` because
`home.example.com` does not resolve. `kubectl delete -k config/samples`
removed the ConfigMap within a second. The run reverted the image pin in
`config/manager/kustomization.yaml` afterwards.

An independent review then corrected the descriptions of `AddressMismatch`,
`UpdatePending`, `UpdateFailed`, and `LookupFailed`, and of the `Resolved`
column and `make test-e2e`. It also added the Cloudflare DNS-only
requirement, the current-namespace note, and the missing prerequisites.
