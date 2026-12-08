# Rebuild roadmap

Start with the [functional spec](functional-spec.md). Before implementing
each slice, detail and review its behavior, edge cases, acceptance checks,
and commit boundaries. Review and verify each change before committing it.

1. Review the functional spec.
2. Scaffold the project.
3. [Define the registration API and validation](#registration-api-validation).
4. [Add the shared manager and ConfigMap backend](controller/implementation.md#shared-manager-and-configmap-backend).
5. [Reserve and verify one write](controller/implementation.md#one-write-and-verification).
6. [Enforce the write cooldown and add recovery](controller/implementation.md#retries-and-recovery).
7. [Wire ddflare providers](controller/implementation.md#ddflare-providers).

Write user-facing documentation in `docs/` alongside the MVP.

## Registration API validation

The CRD admits ConfigMap registrations with or without `provider.endpoint`
and enforces endpoint immutability on updates for every provider. The
functional spec specifies endpoint immutability for DDNS providers and says
the ConfigMap backend ignores the field. Review whether ConfigMap endpoint
edits should be admitted before changing the rule. [Functional spec](functional-spec.md#spec)

Kubernetes 1.37 envtest rejected `self.?endpoint == oldSelf.?endpoint` when
installing the CRD. CEL's static cost estimator lost the string size bound
through optional selection and estimated about `1.84e18` units against a
per-rule limit of `10,000,000`. Adding `maxLength: 2048` gave the same estimate.
The current rule checks presence with `has()` and compares the strings
directly when present. It distinguishes omission from an empty string, had
an estimated cost of `314,582`, and passed CRD installation in envtest.
[Validation rule](../api/v1alpha1/dnsregistration_types.go)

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
