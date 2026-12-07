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
2. **Select the manager and observe static addresses.** Use a helper from
   `Reconcile` to initialize the manager for the registration's provider
   type. Test provider selection with a fake Kubernetes client. Add ConfigMap
   read permissions for the manager's cached client. For static ConfigMap
   registrations, compare the address from `Resolve` with the desired IPv4
   and report `Ready` with `observedGeneration` and the last
   successfully resolved IPv4. Check a match, a mismatch, and a failed lookup
   that preserves the previous observation. All three cases make zero calls
   to `Update` at this stage.
3. **Poll static records when configured.** Watch registrations for
   reconciliation and use `pollInterval` to schedule further lookups.
   Discover ConfigMap edits and deletion through `Resolve`. Keep ConfigMap
   ownership for garbage collection. Check the requeue delay both with and
   without an interval after the same observation is recorded again.

## One write and verification

1. **Reserve, send, and verify the initial write.** Add `status.pendingUpdate`
   and ConfigMap write permissions. Persist the reservation with an
   optimistic concurrency check before calling `Update`. Check that a
   missing or mismatched record permits a write after reservation and that a
   status write error permits zero calls. Check once at `attemptedAt + 1m`,
   then at the polling interval while the update is pending. Clear the
   reservation once `Resolve` confirms the attempted address, or reserve the
   new desired address if it changed. Exercise the ConfigMap backend with a
   fake Kubernetes client and preexisting reservations.

## Retries and recovery

1. **Add an update cooldown.** Default to five minutes between unresolved
   writes. At or after the cooldown, require a fresh successful mismatch and
   atomically replace the reservation before retrying. Check failed lookups
   and the `A` to `B` to `A` case while the write to `B` is still pending.
2. **Add dynamic address discovery and lookup retries.** Select the desired
   IPv4 from the static field or public discovery. Check the dynamic default
   interval and lookup failure requeues even when a static registration
   omits `pollInterval`.

## ddflare providers and the Secret watch

1. **Wire the ddflare constructor and endpoint guard.** Pass provider settings
   and same-namespace credentials to the selected provider constructor. Check
   that custom endpoints require operator opt-in before any credentials Secret
   read or provider initialization. Cover provider selection and
   configuration errors offline.
2. **Watch referenced Secrets.** Index registrations by their credential
   reference and enqueue them on relevant Secret changes. Check that updating
   a shared Secret reconciles every referencing registration in its namespace
   and that correcting a Secret allows reconciliation to resume.
