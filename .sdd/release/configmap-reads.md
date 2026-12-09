# Read ConfigMaps without a cluster-wide cache

Status: proposed. Detail and review before implementing.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

The ConfigMap manager reads the simulated record through the manager's
cached client. The RBAC marker in
[the controller](../../internal/controller/dnsregistration_controller.go)
grants `get;list;watch` on `configmaps`, and
[`cmd/main.go`](../../cmd/main.go) sets no cache restriction. The first
`Get` in [the ConfigMap manager](../../internal/dnsmanager/configmap.go)
starts an informer over every ConfigMap in the cluster. On a large cluster
this can exceed the `128Mi` memory limit in
[the manager Deployment](../../config/manager/manager.yaml). The same
informer also runs when only ConfigMap registrations exist.

## Proposed change

- Read the owned ConfigMap through the manager's `APIReader`, as the
  controller already does for credentials Secrets. Keep the cached client
  for `Create` and `Update`.
- Rename `DNSRegistrationReconciler.SecretReader` to `APIReader` and pass
  it to `dnsmanager.NewConfigMap`.
- Change the RBAC marker to `configmaps,verbs=get;create;update`.

Polls run at most once per minute per registration, so direct API reads
add little load.

## Acceptance checks

- The ConfigMap manager tests pass with a reader separate from the writer.
- A ConfigMap created or edited outside the controller is visible on the
  next lookup without a cache sync.
- The generated `config/rbac/role.yaml` grants no `list` or `watch` on
  ConfigMaps.
- No ConfigMap informer starts. Check the manager logs or the RBAC: with
  `list` removed, an informer would fail.

## Commits

1. Read ConfigMap records without the manager cache.
2. Generate manifests for uncached ConfigMap reads.

## Open questions

- Uncached reads or a cache restricted by a label selector on owned
  ConfigMaps? A label selector would hide existing ConfigMaps that lack the
  label. `Resolve` would then report a missing record and `Update` would
  fail on create. Uncached reads avoid that migration.
