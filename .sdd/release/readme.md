# Write the README

Status: proposed. Detail and review before implementing.
[Roadmap](../ROADMAP.md#release-readiness)

## Problem

[`README.md`](../../README.md) is the kubebuilder template. The overview,
description, and contributing sections still contain `TODO(user)`, and it
does not explain what ddkube does or how to read its status.

## Proposed change

Rewrite the README for users who install the operator:

- Overview: ddkube keeps an A record pointed at a static or discovered
  IPv4 through Cloudflare, Dyn, or No-IP. Include the Gateway API use case
  from the [functional spec](../functional-spec.md).
- Install: the release bundle from [distribution](distribution.md), then
  the source build and deploy steps.
- Quick start with the ConfigMap provider and `kubectl get
  dnsregistrations`.
- DDNS setup: a short example with a link to
  [the provider docs](../../docs/providers.md).
- Status: `Ready` reasons, `pendingUpdate`, and `updateCooldownUntil`.
- Known limitations: link to the provider known issues.
- Uninstall, contributing, and license.

## Acceptance checks

- No `TODO(user)` remains.
- A new user can follow the quick start on Kind to a Ready registration.

## Commits

1. Write the ddkube README.

## Open questions

- Audience and depth: a short README with details in `docs/`, or a single
  complete README?
