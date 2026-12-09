# Reconcile registrations concurrently

Status: proposed. Detail and review before implementing.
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

## Acceptance checks

- A test with a manager whose `Update` blocks shows that a second
  registration still becomes Ready.
- The flag rejects values below `1`.

## Commits

1. Reconcile DNS registrations concurrently.

## Open questions

- Default value: `4` or another number?
- Is a flag needed, or is a fixed value enough until ddflare supports
  deadlines?
