# Add printer columns

Status: proposed. Detail and review before implementing.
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
| Provider | `.spec.provider.type` | 0 |
| Desired | `.spec.address` | 0 |
| Resolved | `.status.lastResolvedAddress` | 0 |
| Ready | `.status.conditions[?(@.type=="Ready")].status` | 0 |
| Reason | `.status.conditions[?(@.type=="Ready")].reason` | 1 |
| Age | `.metadata.creationTimestamp` | 0 |

## Acceptance checks

- The generated CRD has the columns.
- `kubectl get dnsregistrations` on Kind shows them, and `-o wide` adds
  Reason.

## Commits

1. Add DNSRegistration printer columns.
2. Generate the CRD printer columns.

## Open questions

- `Desired` is empty for dynamic registrations. Printer columns cannot
  show a default value. Accept the empty cell, or add a status field with
  the last desired address?
