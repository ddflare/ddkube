# Controller implementation plan

Each numbered subtask is a proposed source commit with a focused acceptance
check. Review the subtasks for the active slice before coding. Review and
verify each change before committing it. When a change needs regenerated CRDs,
RBAC, or deep copies, verify them with the source change and commit them in a
separate follow-up. The [functional spec](../functional-spec.md) defines the
controller behavior.

## Shared manager and ConfigMap backend

1. **Implement the ConfigMap manager.** Define the `Manager` interface and
   ConfigMap implementation in `internal/dnsmanager`. Bind the ConfigMap
   manager to the reconcile context, Kubernetes client, and registration.
   Use the registration's name and namespace and require a controller owner
   reference to its UID. `Resolve` returns an empty address for a missing
   ConfigMap or missing `data.address`. `Update` creates the owned ConfigMap
   or changes its simulated record. Check missing and existing records,
   creation with a controller owner reference, updates to owned records, and
   refusal to use a same-name ConfigMap without the registration as owner.
2. **Wire the constructor and observe static addresses.** Give the reconciler
   an injectable constructor that receives the context and registration on
   each reconcile. Wire the ConfigMap constructor in the normal manager startup
   and inject a fake in reconciler tests. Add ConfigMap read permissions for
   the manager's cached client. For static ConfigMap registrations, compare
   `Resolve` with the desired IPv4 and report `Ready` with `observedGeneration`
   and the last successfully resolved IPv4. Check a match, a mismatch, and a
   failed lookup that preserves the previous observation. All three cases make
   zero calls to `Update` at this stage.
3. **Poll static records when configured.** Watch registrations for
   reconciliation and use `pollInterval` to schedule further lookups.
   Discover ConfigMap edits and deletion through `Resolve`. Keep ConfigMap
   ownership for garbage collection. Check the requeue delay both with and
   without an interval after the same observation is recorded again.

## One write and verification

1. **Reserve and send the initial write.** Add `status.pendingUpdate` and
   persist it with an optimistic concurrency check before calling `Update`.
   Add ConfigMap write permissions with this change. Check that a known
   mismatch permits one call only after reservation and that a conflict or
   failed status write permits zero calls. While a reservation exists, another
   reconcile must leave it in place.
2. **Verify the reserved write.** Use `attemptedAt` for the verification
   checkpoints and clear the reservation once `Resolve` confirms the attempted
   address. Use a fake manager and a controllable clock to check delayed
   visibility, returned write errors, and a reconcile resuming an existing
   reservation after restart or a lost response.

## Retries and recovery

1. **Add backoff, retry limits, and late recovery.** Anchor backoff to the
   verification deadline and require a fresh successful mismatch before each
   retry of the same desired address. Check deadline lookup failures,
   exhaustion after five retries, and recovery on a late match during
   read-only checks.
2. **Handle desired IPv4 changes across attempts.** Keep verifying a reserved
   address through confirmation or the deadline. Then reevaluate the current
   desired address with a fresh retry budget when it differs. Check the
   `A` to `B` to `A` case while the write to `B` is still pending.
3. **Add dynamic address discovery and lookup retries.** Select the desired
   IPv4 from the static field or public discovery. Check the dynamic default
   interval and lookup failure requeues even when a static registration
   omits `pollInterval`.

## ddflare providers and the Secret watch

1. **Wire the ddflare constructor and endpoint guard.** Pass provider settings
   and same-namespace credentials through the shared constructor. Check that
   custom endpoints require operator opt-in before any credentials Secret read
   or provider initialization. Cover provider selection and configuration
   errors offline.
2. **Watch referenced Secrets.** Index registrations by their credential
   reference and enqueue them on relevant Secret changes. Check that updating
   a shared Secret reconciles every referencing registration in its namespace
   and that correcting a Secret allows reconciliation to resume.
