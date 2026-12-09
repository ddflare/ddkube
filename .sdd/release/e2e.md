# Add a DNSRegistration e2e scenario

Status: proposed. Detail and review before implementing.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`test/e2e/e2e_test.go`](../../test/e2e/e2e_test.go) is the kubebuilder
scaffold. It checks that the manager runs and serves metrics. No test runs
a `DNSRegistration` against a real API server with the deployed CRD, RBAC,
and manager.

## Proposed change

Add a scenario to the e2e suite, run on a dedicated Kind cluster:

1. Apply the ConfigMap sample.
2. Wait for `Ready=True` with reason `AddressMatches`. The first write
   needs the `1m` verification delay, so allow about two minutes.
3. Check that the ConfigMap with the registration's name holds
   `address: 192.0.2.10` and a controller owner reference to the
   registration.
4. Delete the registration and check that the ConfigMap is
   garbage-collected.

This scenario also exercises the generated RBAC, including the ConfigMap
permissions from [configmap-reads](configmap-reads.md).

## Acceptance checks

- `make test-e2e` passes on a fresh Kind cluster.
- The existing GitHub e2e workflow runs the scenario.

## Commits

1. Test a ConfigMap DNSRegistration end to end.

## Open questions

- Are `kind` and podman available locally? Can the Makefile run Kind with
  podman (`KIND_EXPERIMENTAL_PROVIDER=podman`)?
- Is the two-minute run time acceptable in CI?
