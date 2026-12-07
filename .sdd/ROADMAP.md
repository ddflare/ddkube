# Rebuild roadmap

Start with the [functional spec](functional-spec.md). Before implementing
each slice, detail and review its behavior, edge cases, acceptance checks,
and commit boundaries. Review and verify each change before committing it.

1. Review the functional spec.
2. Scaffold the project.
3. Define the registration API and validation.
4. Add the shared manager and ConfigMap backend.
5. Reserve and verify one write.
6. Add retries and recovery.
7. Wire ddflare providers and the Secret watch.

Write user-facing documentation in `docs/` alongside the MVP.

Review provider-specific update errors and verification timing after the MVP.
