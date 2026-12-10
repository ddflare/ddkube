# Add a DNSRegistration e2e scenario

Status: implemented.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`test/e2e/e2e_test.go`](../../test/e2e/e2e_test.go) is the kubebuilder
scaffold. It checks that the manager runs and serves metrics. No test runs
a `DNSRegistration` against a real API server with the deployed CRD, RBAC,
and manager.

## Proposed change

Add a `DNSRegistration` context to the ordered `Manager` container in
[`e2e_test.go`](../../test/e2e/e2e_test.go), after the metrics check. It
reuses the manager that `BeforeAll` deploys. Put it below the
`+kubebuilder:scaffold:e2e-webhooks-checks` marker and replace the
scaffold's TODO comment. Keep the marker.

The scenario runs in its own namespace, `ddkube-e2e`, so it also checks
that the sample works outside `default`. One `It` runs these steps:

1. Create the `ddkube-e2e` namespace.
2. Run `kubectl apply -k config/samples -n ddkube-e2e`. This applies only
   `dnsregistration-sample` (`demo.ddflare.org`, `192.0.2.10`, ConfigMap
   provider). It also covers the Kind acceptance check from
   [samples](samples.md#acceptance-checks).
3. Wait up to 3 minutes for `Ready=True` with reason `AddressMatches` and
   `status.lastResolvedAddress` `192.0.2.10`. The first write waits for
   the `1m` verification delay before it is checked, so 3 minutes leaves
   margin on slow CI runners.
4. Check that ConfigMap `dnsregistration-sample` in `ddkube-e2e` holds
   `address: 192.0.2.10` and `fqdn: demo.ddflare.org`. Check that it has
   one owner reference with kind `DNSRegistration`, the registration's
   name and UID, and `controller: true`.
5. Run `kubectl delete -k config/samples -n ddkube-e2e`. Wait up to
   1 minute until `kubectl get --ignore-not-found` returns no ConfigMap.
   The controller adds no finalizer, so the garbage collector removes the
   ConfigMap.

`AfterAll` deletes the `ddkube-e2e` namespace before undeploying the
manager, ignoring errors. On failure, `AfterEach` also prints the events
in `ddkube-e2e` and `kubectl get dnsregistrations,configmaps -n ddkube-e2e
-o yaml`, next to the controller logs and events it already prints.

The scenario uses `kubectl` through `utils.Run`, like the scaffold, and
adds no Go dependencies. The steps exercise the generated RBAC, including
the ConfigMap permissions from [configmap-reads](configmap-reads.md).
The sample has a static address, so the scenario needs no public IPv4
lookup and no provider credentials.

## Answers to the earlier open questions

- **Local Kind.** `kind` v0.33.0 is installed from the Fedora package. The
  Docker daemon runs locally and the user can reach it, so the scaffold's
  defaults work without changes: Kind uses its Docker provider and
  `CONTAINER_TOOL` stays `docker`. Podman is not needed.
- **CI run time.** The scenario adds about 1 to 2 minutes to a job that
  already builds the image and creates a Kind cluster. That is acceptable.
  The existing workflow runs `make test-e2e`, so it picks up the scenario
  without changes.

## Running it locally

`make test-e2e` creates the `ddkube-test-e2e` Kind cluster and deletes it
afterwards. It fetches these container images and files:

- the `kindest/node` image for Kind v0.33.0,
- the Dockerfile's `golang` and `gcr.io/distroless/static:nonroot` base
  images, plus the Go modules downloaded during the image build,
- `curlimages/curl:latest`, for the scaffold's metrics check,
- the cert-manager release manifest and its images, unless
  `CERT_MANAGER_INSTALL_SKIP=true` is set,
- kustomize and controller-gen, through `go install` from the Go module
  proxy, when `bin/` lacks them,
- the Go modules for the e2e test binary, when they are not cached.

Ask before the first local run.

`make deploy` pins the test image in
[`config/manager/kustomization.yaml`](../../config/manager/kustomization.yaml).
Revert that file after a run; it is not part of any change.

On 2026-12-09, `CERT_MANAGER_INSTALL_SKIP=true make test-e2e` passed on a
fresh Kind cluster: 3 specs in 173 seconds, 72 of them in the
`DNSRegistration` scenario. That run fetched kustomize v5.8.1 into `bin/`.
After the review fixes, a second run passed in 102 seconds with no Go
downloads. The image build hit Docker's cache, since only test files had
changed.

## Acceptance checks

- `make test-e2e` passes on a fresh Kind cluster locally.
- The GitHub e2e workflow passes with the scenario after the commit is
  pushed. Not yet verified.

## Commits

1. Test a ConfigMap DNSRegistration end to end.

## Open questions

- The suite installs cert-manager by default, but ddkube has no webhooks
  and its metrics endpoint does not use cert-manager certificates. Should
  the suite stop installing it? That would remove a download and speed up
  CI. Answered in the [distribution](distribution.md) slice: the Makefile
  skips it by default and the code stays for a future webhook or metrics
  certificate; `CERT_MANAGER_INSTALL_SKIP=false` installs it.
