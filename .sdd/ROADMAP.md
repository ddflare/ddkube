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

After the MVP, review provider-specific retry delays, verification schedules,
and whether Secret edits should trigger reconciliation.
