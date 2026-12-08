# Write cooldown and retries

Each `DNSRegistration` enforces a minimum interval between provider write
reservations. `spec.updateCooldown` defaults to `5m` and must be at least
`5m`. The interval applies after every write reservation, including writes
that succeed, return an error, or are interrupted.

## Reserving a write

A successful lookup showing a missing record or a different IPv4 allows a
write once the cooldown has expired. In a single status update, save
`pendingUpdate.address`, `pendingUpdate.attemptedAt`, and
`updateCooldownUntil`. Compute the deadline by adding the effective cooldown
to `attemptedAt`. The new reservation replaces any earlier pending update.

Use the registration's `metadata.resourceVersion` to check for concurrent
changes. Only the reconcile whose status update succeeds can call `Update`.
A conflict or other status-write error ends that reconcile before it calls
the provider. The next reconcile reads the registration and resumes from the
saved status. [Kubernetes API update semantics](https://kubernetes.io/docs/reference/using-api/api-concepts/#updates-to-existing-resources)

The saved deadline survives confirmation, registration edits, and controller
restarts. Changes to `spec.updateCooldown` apply to the next reservation.
If an existing pending update predates the deadline field, use its
`attemptedAt + 5m` and carry that deadline forward when clearing the pending
update.

## Verifying a write

Schedule the first verification at `attemptedAt + 1m`, including after a
provider error or an interrupted reconcile. A reconcile before that time
waits until verification is due. Later checks follow `spec.pollInterval` or
the applicable default. A static registration that omits `pollInterval`
checks every minute while a write is pending. Spec, annotation, and label
changes can also trigger reconciles. Status-only changes do not.

On a provider write error, log the failure and set `Ready=False` with reason
`UpdateFailed`. Save a credential-safe description in both `Ready.message`
and `pendingUpdate.errorMessage` in that same status update. Keep verifying
because an error such as a timeout can mean the provider applied the write
and the response was lost. Later lookups can change `Ready` while retaining
the message on the reservation until it is cleared or replaced. After a
successful provider call, schedule verification using the saved reservation.

On a failed lookup, set `Ready=Unknown` and preserve the last successful
observation, the pending update, and the deadline.

On a successful lookup, keep an unconfirmed pending update while the cooldown
is active and set `Ready=False`, even if DNS matches a newly selected desired
address. With no pending update, with a confirmed attempt, or once the
cooldown expires, compare that lookup with the current desired address.

- If DNS matches, clear any pending update and set `Ready=True`.
- If DNS differs or the record is missing and the cooldown is active, clear
  the confirmed update if present, set `Ready=False`, and use scheduled polls
  to check again. For a static registration with no regular polling, schedule
  a one-time check at the deadline.
- If DNS differs or the record is missing at or after the deadline, reserve
  a new write, atomically replacing any pending update before calling
  `Update`.

Every write requires a fresh successful lookup. Retry caps and increasing
backoff are post-MVP work.

## Provider error policy

The DDNS provider work will distinguish explicit configuration rejections
from transient failures. Configuration rejections pause writes until the
problem is corrected. Scheduled polls or a registration edit can pick up
corrected settings or credentials. Transient write errors keep the pending
reservation for verification and eventual retry. Both paths honor the saved
cooldown deadline. Provider rules can require additional waiting or user
intervention.
[Dyn update policies](https://help.dyn.com/policies.html)

## Acceptance scenarios

- A successful write with delayed visibility, a returned error, and an
  interrupted attempt all get their first verification at `attemptedAt + 1m`.
  A restart uses the saved reservation and deadline.
- A status conflict or timeout prevents that reconcile from calling the
  provider. When two reconciles try to reserve a retry using the same object
  version, only the successful one calls the provider.
- A write at 12:00 is confirmed at 12:01. The desired IP changes at 12:02.
  The earliest new reservation is 12:05, after a fresh lookup shows the
  record still differs. With static IP and no regular poll, a one-time check
  at the deadline can make that reservation.
- Shortening the configured duration leaves a saved deadline in effect.
  The next reservation uses the new duration. A pending update created
  before this field was added uses its reservation time plus five minutes.
- An update to `B` remains unconfirmed while the desired address changes back
  to `A`. A lookup showing `A` before the deadline leaves the update pending.
  A lookup showing `A` at or after the deadline clears it and sets
  `Ready=True` without a second write.
- A failed verification lookup preserves the last successful IPv4 and the
  reservation and reports `Ready=Unknown`. A later successful mismatch at or
  after the deadline can reserve a retry.
- A recorded provider write error survives subsequent lookups while the
  reservation is pending. Confirmation or a replacement reservation removes
  the old error message.
