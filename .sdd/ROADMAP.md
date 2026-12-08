# Rebuild roadmap

Start with the [functional spec](functional-spec.md). Before implementing
each slice, detail and review its behavior, edge cases, acceptance checks,
and commit boundaries. Review and verify each change before committing it.

1. Review the functional spec.
2. Scaffold the project.
3. Define the registration API and validation.
4. [Add the shared manager and ConfigMap backend](controller/implementation.md#shared-manager-and-configmap-backend).
5. [Reserve and verify one write](controller/implementation.md#one-write-and-verification).
6. [Enforce the write cooldown and add recovery](controller/implementation.md#retries-and-recovery).
7. [Wire ddflare providers](controller/implementation.md#ddflare-providers).

Write user-facing documentation in `docs/` alongside the MVP.

## Post-MVP

- **Discover public IPv4 asynchronously.** Use a shared background lookup
  so reconciliation can read a cached address while the lookup is in flight.
  Enqueue dynamic registrations when the address or its availability changes.
  Define cache freshness and write behavior during discovery failures. Skip
  public IPv4 lookups when only static registrations exist.
- Review provider-specific retry delays, verification schedules, and whether
  Secret edits should trigger reconciliation.
- **P2 — Preserve provider write errors across status conflicts.** A
  registration edit during a provider write can make the status update that
  records a failure conflict. The reservation survives with an empty
  `pendingUpdate.errorMessage`. After a fresh read, retry only the status
  update while the same reservation is pending and preserve any newer `Ready`
  condition. Reproduce with an annotation edit during a provider call that
  returns a timeout, then verify the error is saved after exactly one provider
  call.
