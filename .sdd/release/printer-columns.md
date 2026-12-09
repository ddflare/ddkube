# Add printer columns

Status: implemented.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

`kubectl get dnsregistrations` shows only `NAME` and `AGE`. Users must
read the full YAML to see whether a record is Ready.

## Proposed change

Add `+kubebuilder:printcolumn` markers to `DNSRegistration` in
[the API types](../../api/v1alpha1/dnsregistration_types.go):

| Column | JSONPath | Priority |
| --- | --- | --- |
| FQDN | `.spec.fqdn` | 0 |
| Provider | `.spec.provider.type` | 1 |
| Desired | `.spec.address` | 0 |
| Resolved | `.status.lastResolvedAddress` | 0 |
| Ready | `.status.conditions[?(@.type=="Ready")].status` | 0 |
| Reason | `.status.conditions[?(@.type=="Ready")].reason` | 1 |
| Age | `.metadata.creationTimestamp` | 0 |

`Desired` is empty for dynamic registrations. Printer columns show a
JSONPath value and cannot fall back to a default, so the cell stays blank.
The [README](readme.md) explains that a blank `Desired` means the
controller's discovered public IPv4. A status field for the desired address
would fill the cell, but it adds API surface and status writes for little
gain.

## Acceptance checks

- The generated CRD has the columns.
- `kubectl get dnsregistrations` on Kind shows them, and `-o wide` adds
  Provider and Reason.

## Commits

1. Add DNSRegistration printer columns.
2. Generate the CRD printer columns.
