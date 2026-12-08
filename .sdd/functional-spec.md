# DNSRegistration functional spec

A namespaced `DNSRegistration` maintains a desired IPv4 address through a
selected provider. DDNS providers update existing A records through ddflare.
The ConfigMap provider stores a simulated record in Kubernetes. All providers
use the same reconciliation flow. Deleting a registration leaves external
records in place and lets Kubernetes garbage-collect its owned ConfigMap.

In a Gateway API deployment, ddkube can maintain the hostname's A record
while a Gateway and its attached route handle traffic routing. The application
team or the platform team can manage the registration and its credentials in
its own namespace.

## Spec

This example uses Cloudflare.

```yaml
apiVersion: ddkube.ddflare.org/v1alpha1
kind: DNSRegistration
metadata:
  name: home
  namespace: apps
spec:
  fqdn: home.example.com
  address: 192.0.2.10
  provider:
    type: Cloudflare
    credentialsSecretRef:
      name: cloudflare-credentials
  pollInterval: 5m
```

- The required `fqdn` identifies the hostname. For a DDNS provider, it
  identifies one existing A record. Use one registration per provider record.
- `address` sets a static IPv4. Omit it to use the controller's current
  public IPv4.
- The supported `provider.type` values are `ConfigMap`, `Cloudflare`, `Dyn`,
  and `NoIP`. DDNS providers require `provider.credentialsSecretRef.name`,
  which refers to a Secret in the registration's namespace. ConfigMap
  registrations can omit the Secret reference.
- ConfigMap ignores `provider.endpoint` whether present or omitted. DDNS
  providers use their built-in endpoint when the field is omitted. Custom
  endpoints are disabled by default and require explicit operator approval
  through controller configuration. Define this guard when wiring ddflare
  providers and check it before reading the credentials Secret or initializing
  the provider. ddflare owns credential validation, provider-specific endpoint
  rules, and record requirements such as DNS-only mode for Cloudflare.
- The FQDN and provider type are immutable. The endpoint is also immutable for
  DDNS providers. Use a new registration for a different target. The address,
  poll interval, and credential reference can change.
- `pollInterval` sets regular checks and has a minimum of `1m`. Dynamic
  registrations default to `15m`. Static registrations opt into regular
  polling by setting it. With the field omitted, a healthy static
  registration observes external changes only when another event triggers
  reconciliation.

## Controller architecture

The reconciler uses the two-method interface in `internal/dnsmanager` for
ddflare managers, the ConfigMap manager, and test fakes.

```go
type Manager interface {
    Resolve(fqdn string) (string, error)
    Update(fqdn, address string) error
}
```

`Reconcile` calls a helper to initialize the manager for the registration's
provider type.
For DDNS providers, each reconcile reads the referenced Secret and passes
the provider name, credentials, and optional endpoint to ddflare. ddflare
selects and initializes the provider. A Secret edit takes effect on the next
scheduled poll or when a registration edit triggers reconciliation. For a
registration without scheduled polling, edit a label or annotation to trigger
a check. The registration's status carries verification state across
reconciles and restarts.

The ConfigMap manager receives the Kubernetes client and registration it
will serve. It operates on a ConfigMap with the same name and namespace as
the registration. `Resolve` reads `data.address`. A missing ConfigMap yields
an empty address and a successful lookup so the controller can reserve the
first write. `Update` creates or updates the owned ConfigMap. The backend
stores the address and can include `data.fqdn`. An existing ConfigMap must
belong to the registration before the backend can use it. Like a change at
an external DNS provider, a manual ConfigMap edit or deletion becomes visible
to the controller on its next DNS lookup.

Controller tests exercise provider selection and status updates through the
ConfigMap backend with a fake Kubernetes client.

## Status and provider boundary

ddkube uses the selected manager's `Resolve()` for hostname checks and
`Update()` for writes. For DDNS providers, ddflare chooses how to observe
the record. Successful observations should remain consistent across fresh
manager instances and reflect genuine record changes.

- `status.lastResolvedAddress` holds the most recent IPv4 returned by
  `Resolve`. A failed lookup preserves that observation.
- `status.pendingUpdate` holds the `address` and `attemptedAt` timestamp of
  a reserved write. ddkube saves it before calling `Update` and keeps it
  until a lookup confirms the attempted address or a retry replaces it.
- The `Ready` condition includes `observedGeneration`. `Ready=True`
  requires a successful `Resolve` that confirms the current desired IPv4.
  Other DNS clients may still have older cached answers. A transient lookup
  failure sets `Ready=Unknown`.
- A successful lookup showing a mismatch sets `Ready=False`. A lookup that
  matches the desired address also sets `Ready=False` while a write to a
  different address still needs verification.

## Update and verification

1. Compare the current desired IPv4 with `Resolve`. A successful lookup
   showing a missing record or a different address allows an initial write.
   Save the reservation in status before sending it.
2. Schedule the first verification at `attemptedAt + 1m`, including after
   an `Update` error or an interrupted reconcile. Log a returned write error,
   report it in `Ready`, and continue verifying. Later lookups update `Ready`
   with their result. Before the first check is due, reconciliation waits
   for the remaining time. Spec, annotation, and label changes trigger
   reconciliation. Status-only updates are filtered out.
3. When `Resolve` confirms the attempted address, clear the pending update
   if it is still desired. If the desired address changed, the same
   observation allows a fresh reservation for the new address. If the
   lookup fails or the attempted address is still unconfirmed, keep the
   pending update and continue checking at the regular polling interval.
   Static registrations without `pollInterval` check every minute while an
   update is pending.

### Write retries

The retry step will add `spec.updateCooldown`, defaulting to **5m** from
`attemptedAt`. On the first poll at or after the cooldown that successfully
resolves a mismatch, atomically replace the pending update before sending a
retry. A failed lookup preserves the pending update and the last successful
observation. If the desired address changed and the lookup matches it when
the cooldown has elapsed, clear the reservation and report `Ready=True`.
Retry limits and increasing backoff are post-MVP work.

The lookup retry step will also schedule transient lookup failures outside
verification using `spec.pollInterval` or `15m` if omitted. Report
configuration errors in status and continue polling at the applicable interval
when polling is scheduled.

### Reserving a provider write

Save a new `status.pendingUpdate` with an optimistic concurrency check on
the registration's `metadata.resourceVersion`. Use `Status().Update()` with
the version read by the reconcile, or use an optimistic-lock status patch.
Only the reconcile whose reservation succeeds can call the manager's
`Update()`. A conflict or any other status-write error, including a timeout,
ends that reconcile before the provider call. Re-read the object on the next
reconcile and resume verification if the reservation exists.

This limits ddkube to at most one manager `Update()` call per reservation even
when the informer cache is stale. A crash after the reservation can leave the
call unsent, and a lost response can leave its outcome uncertain. In both
cases, verify with `Resolve` before the retry schedule permits a new attempt.
[Kubernetes API update semantics](https://kubernetes.io/docs/reference/using-api/api-concepts/#updates-to-existing-resources)

## Acceptance scenarios

- Cloudflare, Dyn, and No-IP follow the same reconciliation and status rules
  with their respective provider configurations.
- A DDNS registration reads the referenced Secret from its own namespace
  on each reconcile.
- The ConfigMap manager creates the owned ConfigMap after a write reservation.
  A scheduled DNS lookup detects manual edits and deletion. Once verified,
  a static registration with no `pollInterval` waits for a registration event
  before checking DNS again.
- An already-matching record becomes Ready without a write.
- When two reconciles try to reserve a write using the same object version,
  only the successful reconcile calls the manager's `Update()`. A failed or
  timed-out reservation causes zero calls from that reconcile.
- A successful write with delayed visibility, a returned write error, and a
  lost write response each get a first verification at `attemptedAt + 1m`.
- A restart continues verification from the saved reservation.
- After a write to `B` is reserved, the desired address changes back to `A`.
  A lookup still showing `A` before the cooldown elapses leaves
  `Ready=False` while the earlier attempt is still pending.
- A failed verification lookup preserves the last successful IPv4 and the
  pending update. Readiness is `Unknown` until a later observation.
- A poll before the cooldown elapses cannot retry an unresolved write.
  After the cooldown, a successful mismatch can reserve a retry.
- Invalid credentials are reported. Correcting the Secret allows recovery
  on the next scheduled poll or after a registration edit triggers a check.
- A static registration with no `pollInterval` retries after a transient
  failure on its first lookup.
- Static registrations use timed checks during verification and opt into
  regular polling through `spec.pollInterval` once verified.
