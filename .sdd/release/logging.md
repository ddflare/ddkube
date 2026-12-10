# Log reconcile outcomes

Status: implemented.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

A Kind run of the release bundle works, but the controller logs almost
nothing after startup. [The controller](../../internal/controller/dnsregistration_controller.go)
logs in two places, both errors:

- "Could not discover public IPv4 address", when public IPv4 discovery
  fails.
- "Could not update DNS record", when the provider rejects a write. It
  logs only the error type, because provider error text can contain
  credentials.

Every other outcome goes only to the `Ready` condition. A record that
drifts, gets rewritten, and is confirmed leaves no trace in the log, so
an operator cannot tell from the log when ddkube wrote to a provider or
why.

[`cmd/main.go`](../../cmd/main.go) also keeps the scaffold's
`zap.Options{Development: true}`, and the bundle passes no `--zap-*` flags.
The release image therefore logs in development mode: console format,
debug level, and stack traces from warnings up.

## Proposed change

### Log lines

Follow the Kubernetes message style in [AGENTS.md](../../AGENTS.md#logging).
controller-runtime's context logger already adds `controller`,
`namespace`, `name`, and `reconcileID`, so each line names its
registration.

| When | Level | Message | Keys |
| --- | --- | --- | --- |
| The `Ready` condition changes | Info | `Changed DNSRegistration readiness` | `status`, `reason`, `message` |
| Before the provider call, after the reservation is saved | Info | `Updating DNS record` | `fqdn`, `address`, `provider` |
| The provider call returns no error | Info | `DNS record updated successfully` | `fqdn`, `address` |
| The provider call fails | Error | `Could not update DNS record` (unchanged) | `fqdn`, `address`, `errorType` |
| Public IPv4 discovery fails | Error | `Could not discover public IPv4 address` (unchanged) | |

The lines sit where the reconciler already writes status or calls the
provider, so the reconcile flow does not change.

- **Readiness.** In `saveStatus`, keep the result of
  `meta.SetStatusCondition`, which is true when the condition's status,
  reason, message, or `observedGeneration` changes, and log once the
  status update succeeds. Changes to the other status fields, such as the
  reservation or `lastResolvedAddress`, do not log. A conflicted update
  logs nothing; the retry logs the change once. The previous values are in
  the earlier readiness line. A typical write then reads:
  `AddressMismatch`, `Updating DNS record`, `DNS record updated
  successfully`, and later `AddressMatches`.
- **Updates.** `reserveAndUpdate` builds one logger with `fqdn` and
  `address` for the three provider lines. "DNS record updated
  successfully" means the provider accepted the write. The verification
  that follows shows up as
  the readiness change to `AddressMatches`, or `UpdatePending` while the
  record has not caught up. "Updating DNS record" before the call shows
  which registration a stalled provider update is holding.
- **No per-reconcile line.** Checks that change nothing log nothing. The
  status already shows the last lookup and the pending update, and a
  per-reconcile line would need a wrapper around `Reconcile` only to log.

Logs carry no text the registration does not already show:
`message` is the condition message users read with `kubectl`, and nothing
logs Secret data or provider error text.

### Production logging by default

Construct the logger with `zap.Options{}` instead of
`zap.Options{Development: true}`. With controller-runtime v0.25.0 the
defaults become:

- JSON encoding.
- Info level.
- Stack traces from error level, not warnings.
- RFC 3339 timestamps. The `--zap-time-encoding` help text still says
  epoch; the code defaults to RFC 3339.
- Sampling of repeated lines: after 100 lines with the same level and
  message in a second, one in 100.

The `--zap-*` flags still apply, and `--zap-devel` restores the previous
output. `make run` gets JSON too; run `go run ./cmd/main.go --zap-devel`
for console output.

No README section: the messages explain themselves, and the README
already covers the `Ready` reasons they report.

## Acceptance checks

No new tests: the change adds log calls and does not alter reconcile
results or status writes.

- `make test` and `make lint` pass.
- On Kind, with the bundle built from this change, the manager logs JSON
  lines with RFC 3339 timestamps. Library messages written through Go's
  default `slog` logger or klog, such as the Dyn and No-IP clients'
  warnings, stay plain text.
- Applying the ConfigMap sample logs the readiness change to
  `AddressMismatch`, "Updating DNS record", and "DNS record updated
  successfully" with the FQDN and address, and later the change to
  `AddressMatches`.
- Polls that do not change the `Ready` condition log no info line.

## Commits

1. Log DNS record updates and readiness changes.
2. Log in production mode by default.
3. SDD: implement logging.

A separate commit before these documents the provider update reservation
in `Reconcile`.

## Decision

Production defaults in the binary, rather than development defaults in
the binary with `--zap-devel=false` in
[`manager.yaml`](../../config/manager/manager.yaml). The image is the
artifact users run, so its own defaults should suit a cluster. Anyone
running the image without the bundle's arguments gets the same output.
Local runs need `--zap-devel` for console output, which only developers
see.

## Verification

- The unit tests pass against the envtest binaries in `bin/`, run with
  `go test` and `GOPROXY=off` so nothing was downloaded.
- `bin/golangci-lint run` reports no issues, including the logcheck
  plugin.
- The controller tests' output shows the new lines, for example
  `Updating DNS record` followed by `DNS record updated successfully` with
  the FQDN and address, and the readiness changes.
- The Kind checks in the acceptance checks were not run with an image
  built from this change. The earlier Kind run of the release bundle
  predates it, and the controller tests' output covers the new lines.
