# ddkube

ddkube is a Kubernetes operator that keeps a DNS A record pointed at an IPv4
address. You describe the record in a `DNSRegistration`. ddkube checks it,
updates it through [ddflare](https://github.com/ddflare/ddflare) when it
drifts, and reports whether DNS returns the address you want. The address
is either a static IPv4 or the controller's current public IPv4, so ddkube
also works as a dynamic DNS client for clusters on a home or office
connection.

Supported providers are Cloudflare, Dyn, and No-IP. A `ConfigMap` provider
stores a simulated record in Kubernetes, so you can try ddkube without a DNS
account.

In a Gateway API deployment, ddkube can maintain the hostname's A record
while a Gateway and its attached routes handle traffic. The application team
or the platform team can manage the registration and its credentials in its
own namespace.

> [!WARNING]
> ddkube is an alpha and is not ready for production. See
> [Known limitations](#known-limitations).

## How it works

A `DNSRegistration` is namespaced. This example keeps a Cloudflare record at
a static address:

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

- `fqdn` is the hostname. For a DNS provider it must identify one existing A
  record; ddkube updates records but does not create them. Use one
  registration per record. The field is immutable.
- `address` is the desired IPv4. Omit it to use the controller's public IPv4,
  discovered through `https://api.ipify.org`. The result reflects the
  controller's network egress.
- `provider.type` is `ConfigMap`, `Cloudflare`, `Dyn`, or `NoIP`, and is
  immutable. DNS providers need `provider.credentialsSecretRef.name`, a
  Secret in the registration's namespace. Leave `provider.endpoint` unset.
- `pollInterval` sets regular checks, with a minimum of `1m`. Registrations
  without `address` default to `5m`. Registrations with `address` are checked
  regularly only when you set it.
- `updateCooldown` is the minimum time between writes. It defaults to `5m`
  and cannot be shorter.

ddkube looks up the record, writes the desired address if it differs, and
confirms the write on later lookups. Deleting a registration leaves the
external record in place. The `ConfigMap` provider's record is owned by the
registration and is garbage-collected with it.

## Prerequisites

- A Kubernetes cluster and `kubectl`, with permission to create CRDs and
  cluster roles. ddkube is tested on Kubernetes v1.37 with
  [Kind](https://kind.sigs.k8s.io/).
- To build from source: Go 1.26 or newer, Docker, `make`, and network access.
  The image build pulls the Go and distroless base images and the Go modules.
- `kind`, to follow the Kind steps or run the end-to-end tests.

## Install

There is no published image yet, so build ddkube from source. On a Kind
cluster, with Docker:

```sh
git clone https://github.com/ddflare/ddkube.git
cd ddkube
make docker-build IMG=ddkube:dev
kind load docker-image ddkube:dev --name <cluster>
make deploy IMG=ddkube:dev
```

Use a tag other than `latest`. The controller sets no `imagePullPolicy`, so
a `latest` image defaults to `Always` and Kind would not use the loaded one.
For other clusters, push the image to a registry the cluster can pull from.
To build with another container tool, set `CONTAINER_TOOL`, for example
`CONTAINER_TOOL=podman`:

```sh
make docker-build docker-push IMG=<registry>/ddkube:<tag>
make deploy IMG=<registry>/ddkube:<tag>
```

`make deploy` installs the CRD, RBAC, and controller into the
`ddkube-system` namespace. On first use, `make` downloads kustomize and
controller-gen into `bin/`. `make deploy` also writes the image into
`config/manager/kustomization.yaml`; restore it with
`git checkout config/manager/kustomization.yaml`.

Check that the controller is running:

```sh
kubectl get deployment -n ddkube-system ddkube-controller-manager
```

## Quick start

Create the `ConfigMap` sample. It keeps a simulated record for
`demo.example.com` at `192.0.2.10` and needs no credentials. The samples set
no namespace, so these commands use the current namespace of your `kubectl`
context; add `-n <namespace>` to use another one.

```sh
kubectl apply -k config/samples
kubectl get dnsregistrations -w
```

ddkube writes the record, then waits one minute before confirming it. Stop
watching with Ctrl-C:

```text
NAME                     FQDN               DESIRED      RESOLVED     READY   AGE
dnsregistration-sample   demo.example.com   192.0.2.10                False   0s
dnsregistration-sample   demo.example.com   192.0.2.10   192.0.2.10   True    60s
```

The record is a ConfigMap with the registration's name:

```sh
kubectl get configmap dnsregistration-sample -o yaml
```

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: dnsregistration-sample
  namespace: default
  ownerReferences:
  - apiVersion: ddkube.ddflare.org/v1alpha1
    blockOwnerDeletion: true
    controller: true
    kind: DNSRegistration
    name: dnsregistration-sample
    uid: 5b17327b-7d4c-4a73-9bb6-762a741786d9
data:
  address: 192.0.2.10
  fqdn: demo.example.com
```

Clean up with `kubectl delete -k config/samples`. Kubernetes deletes the
ConfigMap with the registration.

## Use a DNS provider

Create a Secret with a `token` key in the registration's namespace, then
create the registration. For Cloudflare, the token is an API token with zone
read and DNS edit permissions for the record's zone:

```sh
kubectl create secret generic cloudflare-credentials \
  --from-literal=token='<Cloudflare API token>'
```

The hostname must have exactly one A record, and in Cloudflare that record
must be DNS-only, not proxied. A proxied record resolves to Cloudflare's
addresses, so ddkube can never confirm it.

Edit `fqdn` and `address` in
[the Cloudflare sample](config/samples/ddkube_v1alpha1_dnsregistration_cloudflare.yaml),
then apply it:

```sh
kubectl apply -f config/samples/ddkube_v1alpha1_dnsregistration_cloudflare.yaml
```

[The No-IP sample](config/samples/ddkube_v1alpha1_dnsregistration_noip.yaml)
omits `address`, so it follows the controller's public IPv4.
[DNS providers](docs/providers.md) lists the token format for each provider
and explains who can use the credentials.

## Status

`kubectl get dnsregistrations` shows the desired and resolved addresses and
the `Ready` condition. `-o wide` adds the provider and the condition's
reason.

| Column | Meaning |
| --- | --- |
| `FQDN` | The hostname |
| `Provider` | The provider type (`-o wide`) |
| `Desired` | `spec.address`. Blank means the controller's public IPv4 |
| `Resolved` | The last address a lookup returned |
| `Ready` | `True`, `False`, or `Unknown` |
| `Reason` | Why `Ready` has its status (`-o wide`) |

The `Ready` reasons are:

| Reason | Ready | Meaning |
| --- | --- | --- |
| `AddressMatches` | `True` | DNS returns the desired address |
| `AddressMismatch` | `False` | DNS returns another address. ddkube writes the desired one unless the update cooldown is active. The reason stays until the first check after a write, one minute later |
| `UpdatePending` | `False` | A check after a write has not yet returned the written address. ddkube keeps checking until DNS confirms it or the cooldown ends |
| `UpdateFailed` | `False` | The provider call failed. Provider errors can contain credentials, so the controller logs only the error type. Later checks replace this reason, and `pendingUpdate.errorMessage` keeps the failure |
| `ProviderConfigurationError` | `False` | The Secret or provider settings need fixing. The message says what |
| `LookupFailed` | `Unknown` | The DNS lookup failed. ddkube retries at `pollInterval`, or after `5m` if it is not set |
| `AddressDiscoveryFailed` | `Unknown` | ddkube could not discover the controller's public IPv4 |

`Ready=True` means ddkube's own lookup returned the desired address. Other
resolvers can still return the old one until their cache expires.

`kubectl get dnsregistration <name> -o yaml` shows the rest of the status:

- `lastResolvedAddress`: the last address a lookup returned. A failed
  lookup, or one that finds no record, keeps it.
- `pendingUpdate`: the address ddkube wrote and when, plus an `errorMessage`
  if the provider call failed. It clears once a lookup confirms the address.
- `updateCooldownUntil`: the earliest time of the next write. It stays in
  effect after `pendingUpdate` clears.

ddkube reads the credentials Secret on each check. After fixing a Secret,
wait for the next poll. A registration with `address` and no `pollInterval`
is not polled, so add or change an annotation to trigger a check:

```sh
kubectl annotate dnsregistration <name> ddkube.ddflare.org/recheck="$(date +%s)" --overwrite
```

## Known limitations

- ddkube is an alpha and is not ready for production.
- A provider update that never returns blocks checks for every registration.
  See [provider update deadlines](docs/providers.md#provider-update-deadlines).
- Cloudflare records need care: see
  [record validation](docs/providers.md#cloudflare-record-validation) and
  [zone lookup](docs/providers.md#cloudflare-zone-lookup).
- Only IPv4 A records are supported.

## Uninstall

Delete the registrations first, then the controller and the CRD:

```sh
kubectl delete dnsregistrations --all --all-namespaces
make undeploy
```

Records at DNS providers stay in place.

## Contributing

Contributions are welcome. Open an issue to discuss larger changes first.

- `make test` runs the unit and controller tests.
- `make lint` runs golangci-lint.
- `make test-e2e` builds the image, creates the `ddkube-test-e2e` Kind
  cluster (or reuses one with that name), deploys ddkube, and runs the
  end-to-end tests. It deletes the cluster only if the tests pass, and it
  leaves the image in `config/manager/kustomization.yaml` changed. It does
  not install cert-manager unless you set `CERT_MANAGER_INSTALL_SKIP=false`.
- `make help` lists the other targets.

These targets download their tools, such as setup-envtest and golangci-lint,
into `bin/` on first use.

The behavior of `DNSRegistration` is specified in the
[functional spec](.sdd/functional-spec.md), and the
[roadmap](.sdd/ROADMAP.md) tracks planned work.

Sign off every commit to certify the
[Developer Certificate of Origin](https://developercertificate.org/):

```sh
git commit -s
```

## License

Copyright 2026 Francesco Giudici.

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
