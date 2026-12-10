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
controller uses built-in DDNS endpoints. The provider plan defers removing
the API field and configuring custom endpoints at manager startup.
[Provider plan](controller/implementation.md#ddflare-providers)

Kubernetes 1.37 envtest rejected `self.?endpoint == oldSelf.?endpoint` when
installing the CRD. CEL's static cost estimator lost the string size bound
through optional selection and estimated about `1.84e18` units against a
per-rule limit of `10,000,000`. Adding `maxLength: 2048` gave the same estimate.
The current rule checks presence with `has()` and compares the strings
directly when present. It distinguishes omission from an empty string, had
an estimated cost of `314,582`, and passed CRD installation in envtest.
[Validation rule](../api/v1alpha1/dnsregistration_types.go)

## Release readiness

The MVP behavior is complete. These slices make the first release
(v0.1.0-alpha) installable and usable by others. As with the MVP, detail and
review each slice in its own file before implementing it.

The first release is an alpha and is not ready for production. A stalled
provider update blocks reconciliation for every registration until ddflare
supports provider deadlines.
[ddflare issue #137](https://github.com/ddflare/ddflare/issues/137)

The build and tests have not been verified locally since the MVP slices
landed. `make test` and `make lint` download setup-envtest, the envtest
binaries, and golangci-lint into `bin/`. Ask before running them the first
time.

1. [Read ConfigMaps without a cluster-wide cache](release/configmap-reads.md)
2. ~~Reconcile registrations concurrently~~: skipped, see the
   [decision](release/concurrent-reconciles.md#decision).
3. [Add printer columns](release/printer-columns.md)
4. [Make the samples apply cleanly](release/samples.md)
5. [Add a DNSRegistration e2e scenario](release/e2e.md)
6. [Write the README](release/readme.md)
7. [Log reconcile outcomes](release/logging.md)
8. [Publish an installable release](release/distribution.md)

## Post-MVP

- [Handle definitive provider write rejections](controller/provider-write-block.md).
  First expose a shared rejection error in ddflare. Then use it to block
  writes in ddkube and allow manual recovery while retaining the cooldown.
- Upgrade ddflare once a release supports cancellation and end-to-end
  deadlines for provider updates. Set a deadline for each provider write.
  This gates the first release that is not an alpha.
  [ddflare issue #137](https://github.com/ddflare/ddflare/issues/137)
- Upgrade ddflare when its Cloudflare backend enforces the single DNS-only
  A record requirement before writing. The MVP relies on users to select a
  matching record. [ddflare issue #136](https://github.com/ddflare/ddflare/issues/136)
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
