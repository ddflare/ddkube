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
  updateCooldown: 5m
```

- The required `fqdn` identifies the hostname. For a DDNS provider, it
  identifies one existing A record. Use one registration per provider record.
  For Cloudflare, use a single DNS-only A record. The MVP relies on that
  configuration. [Known issues](../docs/providers.md#known-issues)
- `address` sets a static IPv4. Omit it to discover the controller's current
  public IPv4 through `https://api.ipify.org`. The result reflects the
  controller's network egress. The lookup uses the reconcile context and
  has a `2s` timeout that includes reading the response.
- The supported `provider.type` values are `ConfigMap`, `Cloudflare`, `Dyn`,
  and `NoIP`. DDNS providers require `provider.credentialsSecretRef.name`,
  which refers to a Secret in the registration's namespace. Admission
  validates the name as a DNS subdomain. ConfigMap registrations can omit
  the Secret reference.
- DDNS providers use their built-in endpoints. The endpoint field remains
  immutable in the API. For DDNS registrations, leave it unset. The
  controller rejects a supplied value before reading the credentials Secret.
  ConfigMap ignores the field. ddflare owns credential validation and
  record requirements such as DNS-only mode for Cloudflare.
- The FQDN and provider type are immutable. Use a new registration for a
  different target. The address, poll interval, update cooldown, and
  credential reference can change.
- `pollInterval` sets regular checks and has a minimum of `1m`. Dynamic
  registrations default to `5m`. Static registrations opt into regular
  polling by setting it. With the field omitted, a healthy static
  registration observes external changes only when another event triggers
  reconciliation.
- `updateCooldown` sets the minimum time between write reservations. It
  defaults to `5m` and accepts longer durations. See the
  [write cooldown and retries spec](controller/update-cooldown.md).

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
the provider name and credentials to ddflare. ddflare selects and initializes
the provider with its built-in endpoint. A Secret edit takes effect on the next
scheduled poll or when a registration edit triggers reconciliation. For a
registration without scheduled polling, edit a label or annotation to trigger
a check. The registration's status carries verification state across
reconciles and restarts.

The ConfigMap manager receives the Kubernetes client and registration it
will serve. It reads the record directly from the API server and writes
through the client, so the controller never caches ConfigMaps
cluster-wide. It operates on a ConfigMap with the same name and namespace as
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
  a reserved write and an `errorMessage` if the provider call returned an
  error. ddkube saves the reservation before calling `Update`.
- `status.updateCooldownUntil` records the earliest time another write can
  be reserved. The deadline stays in effect when `pendingUpdate` clears.
- The `Ready` condition includes `observedGeneration`. `Ready=True`
  requires a successful `Resolve` that confirms the current desired IPv4.
  Other DNS clients may still have older cached answers. A transient lookup
  failure sets `Ready=Unknown`.
- A successful lookup showing a mismatch sets `Ready=False`. A lookup that
  matches the desired address also sets `Ready=False` while a write to a
  different address still needs verification.

## Update and verification

The controller uses a fresh lookup to decide whether it needs to write, saves
a reservation before calling the provider, and verifies the result on later
lookups. The [write cooldown and retries spec](controller/update-cooldown.md)
defines when writes are allowed, what happens when they fail, and how
verification resumes after a restart.

### Lookup and configuration errors

Retry transient DNS lookup failures outside verification using
`spec.pollInterval` or `5m` if omitted. If public IPv4 discovery fails,
report `Ready=Unknown` with reason `AddressDiscoveryFailed` and retry at
the dynamic poll interval. Preserve the cooldown and clear a pending
write once DNS confirms its address. A write requires successful discovery
when `address` is omitted.

Report configuration errors found during provider setup with `Ready=False`
and an actionable message. Continue polling at the applicable interval
when polling is scheduled. Provider write errors follow the verification
flow. Differentiating and blocking definitive provider rejections is
[post-MVP work](controller/provider-write-block.md).

## Acceptance scenarios

- Cloudflare, Dyn, and No-IP follow the same reconciliation and status rules
  with their respective provider configurations.
- A DDNS registration reads the referenced Secret from its own namespace
  on each reconcile.
- The ConfigMap manager creates the owned ConfigMap after a write reservation.
  A scheduled DNS lookup detects manual edits and deletion. A healthy static
  registration with no `pollInterval` waits for a registration event before
  checking DNS again.
- An already-matching record becomes Ready without a write.
- See the [write and verification acceptance scenarios](controller/update-cooldown.md#acceptance-scenarios).
- Missing credentials are reported. Correcting the Secret allows recovery
  on the next scheduled poll or after a registration edit triggers a check.
- A dynamic registration with no `pollInterval` polls every `5m`.
- A static registration with no `pollInterval` retries after `5m` when its
  first lookup fails transiently.
- Static registrations use timed checks during verification and opt into
  regular polling through `spec.pollInterval`.
