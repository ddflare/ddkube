# Reconcile registrations concurrently

Status: skipped. See the [decision](#decision).
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

The current ddflare release can wait indefinitely for a provider response.
[ddflare issue #137](https://github.com/ddflare/ddflare/issues/137) The
controller uses controller-runtime's default of one concurrent reconcile.
One stalled provider call blocks the only worker and stops checks for
every registration. [Known issue](../../docs/providers.md#provider-update-deadlines)

## Proposed change

- Set `MaxConcurrentReconciles` in `SetupWithManager` in
  [the controller](../../internal/controller/dnsregistration_controller.go).
- Expose it as `--max-concurrent-reconciles` in
  [`cmd/main.go`](../../cmd/main.go), default `4`.
- Update the known issue in `docs/providers.md`: a stalled update holds one
  worker, and other registrations continue until every worker is stalled.

controller-runtime never reconciles the same key concurrently, so the
reservation and cooldown flow is unchanged.

## Decision

Skipped for the first release. More workers would only delay the outage
until every worker is stalled, and the fix belongs in ddflare: cancellation
and a deadline for the entire provider update. The first release is labeled
v0.1.0-alpha and is not ready for production. The
[known issue](../../docs/providers.md#provider-update-deadlines) stays as it
is, and the post-MVP ddflare upgrade gates leaving alpha.
[Roadmap](../ROADMAP.md#post-mvp)
