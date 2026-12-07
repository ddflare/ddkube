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

The reconciler receives a constructor function and creates an initialized
manager on each reconcile. For DDNS providers, it reads the referenced Secret
and passes the provider name, credentials, and optional endpoint to ddflare.
ddflare selects and initializes the provider. Changes to the referenced Secret
trigger reconciliation, so rotation supplies fresh credentials while the
registration's status carries verification state across reconciles and restarts.

The ConfigMap manager receives the Kubernetes client and registration it
will serve. It operates on a ConfigMap with the same name and namespace as
the registration. `Resolve` reads `data.address`. A missing ConfigMap yields
an empty address and a successful lookup so the controller can reserve the
first write. `Update` creates or updates the owned ConfigMap. The backend
stores the address and can include `data.fqdn`. An existing ConfigMap must
belong to the registration before the backend can use it. Like a change at
an external DNS provider, a manual ConfigMap edit or deletion becomes visible
to the controller on its next DNS lookup.

Tests supply a constructor that returns a fake manager. The fake can
return successive lookup results and record update calls. Tests can also
inspect the configuration passed to the constructor.

## Status and provider boundary

ddkube uses the selected manager's `Resolve()` for hostname checks and
`Update()` for writes. For DDNS providers, ddflare chooses how to observe
the record. Successful observations should remain consistent across fresh
manager instances and reflect genuine record changes.

- `status.lastResolvedAddress` holds the most recent IPv4 returned by
  `Resolve`. A failed lookup preserves that observation.
- `status.pendingUpdate` holds the attempted `address`, `attemptedAt`
  timestamp, and `attempts` count. ddkube saves them before calling `Update`
  and retains the attempt history while the update remains unresolved.
- The `Ready` condition includes `observedGeneration`. `Ready=True`
  requires a successful `Resolve` that confirms the current desired IPv4.
  Other DNS clients may still have older cached answers. A transient lookup
  failure sets `Ready=Unknown`.
- A successful lookup showing a mismatch sets `Ready=False`. A lookup that
  matches the desired address also sets `Ready=False` while a write to a
  different address is still within its verification window.

## Update and verification

1. Compare the current desired IPv4 with `Resolve`. A confirmed mismatch
   allows a write when the retry schedule permits. Save the reservation in
   status before sending it.
2. Verify at **10s, 30s, 1m, 2m, 5m, 10m, and 15m**. All offsets are
   relative to `attemptedAt`. A late reconcile checks once and schedules the
   next future checkpoint if the window is still open. The same 15-minute
   window applies after an `Update` success, an error, or a lost response.
   Report any returned write error in status and continue verifying.
3. When `Resolve` confirms the attempted address, clear the pending update
   and compare the observation with the latest desired IPv4. If the desired
   address changes while a write is pending, wait for confirmation or the
   deadline before starting a new attempt. At that point, a successful lookup
   matching the latest desired address clears any unresolved attempt and sets
   `Ready=True`. A mismatch for a changed desired IPv4 gets a fresh write
   budget.
4. If verification times out, report the timeout and wait **5m, 1h, 6h,
   1d, or 2d** before the next eligible write for the same desired address.
   Backoff starts at the 15-minute deadline, even if the deadline lookup
   fails. A failed lookup preserves the last successful observation and the
   attempt history. Each retry requires a fresh successful lookup that still
   shows a mismatch. Allow **one initial write and up to five retries** per
   unresolved cycle.
5. During backoff and after retry exhaustion, continue read-only checks
   using `spec.pollInterval` or `15m` if omitted. Check sooner if the next
   write becomes eligible first. This applies to static registrations while
   an update is unresolved. A late match for the desired address restores
   readiness.
6. Transient lookup failures keep the current verification or retry schedule
   active. Outside those schedules, retry the lookup using `spec.pollInterval`
   or `15m` if omitted, including for static registrations. Report
   configuration errors in status and wait for a corrective registration or
   Secret event.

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
- A DDNS registration uses only a Secret from its own namespace. A shared
  credential Secret update reconciles each registration that references it.
- The ConfigMap manager creates the owned ConfigMap after a write reservation.
  A scheduled DNS lookup detects manual edits and deletion. Once verified,
  a static registration with no `pollInterval` waits for a registration event
  before checking DNS again.
- An already-matching record becomes Ready without a write.
- When two reconciles try to reserve a write using the same object version,
  only the successful reconcile calls the manager's `Update()`. A failed or
  timed-out reservation causes zero calls from that reconcile.
- A successful write with delayed visibility, a returned write error, and a
  lost write response each use the same attempt-relative verification window.
- Restarts preserve the attempt-relative verification and retry schedule.
- After a write to `B` is reserved, the desired address changes back to `A`.
  A lookup still showing `A` leaves `Ready=False` while the earlier attempt
  is in its verification window.
- A desired-IP change waits for verification or the previous deadline,
  then starts a fresh cycle if the current address still differs.
- A failed deadline lookup preserves the last successful IPv4 and the
  pending attempt. Backoff still starts at the deadline, and readiness is
  `Unknown` until a later observation.
- Retry exhaustion pauses writes while timed checks can detect late recovery.
- Invalid credentials are reported, and correcting the Secret resumes
  reconciliation.
- A static registration with no `pollInterval` retries after a transient
  failure on its first lookup.
- Static registrations use timed checks during verification and opt into
  regular polling through `spec.pollInterval` once verified.
