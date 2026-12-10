# DNS providers

Set `spec.provider.type` to `Cloudflare`, `Dyn`, or `NoIP` to maintain an
existing A record. Set `spec.provider.credentialsSecretRef.name` to a Secret
in the same namespace as the `DNSRegistration`. Use the Secret's
`metadata.name`, such as `ddns-credentials`. The Secret must have a non-empty
`token` key.

DDNS providers use their built-in API endpoints. Leave
`spec.provider.endpoint` unset.

| Provider | `token` value |
| --- | --- |
| `Cloudflare` | Cloudflare API token with zone read and DNS edit permissions for the target zone |
| `Dyn` | Dyn credentials in `username:password` form |
| `NoIP` | No-IP update credentials in `username:password` form |

The controller reads credentials on each reconcile. To pick up a corrected
Secret, wait for the next scheduled poll or edit a registration annotation
to trigger a check.

Permission to create or update a `DNSRegistration` lets users request DNS
changes using provider credentials stored in Secrets in the same namespace.
The controller reads the referenced Secret with its own service account, so
users can request changes within the credential's permissions even without
direct Secret read access.

The `ConfigMap` provider simulates a DNS record in Kubernetes and requires no
Secret.

## Known issues

### Provider update deadlines

The current ddflare library can wait indefinitely for a provider response.
A stalled update blocks the controller's reconciliation worker and delays
checks for all registrations. Upgrade ddflare once a release supports
cancellation and a deadline for the entire update.
[ddflare issue #137](https://github.com/ddflare/ddflare/issues/137)

### Rejected updates

ddkube retries a failed provider update after every cooldown while the
record still differs, whatever the provider answered. Some answers stay
final until the configuration changes: a wrong token, a hostname the
account does not own, or a hostname blocked for update abuse. Dyn and No-IP
ask clients to stop sending updates after these responses until the problem
is fixed. If a registration stays `UpdateFailed`, fix its credentials or
hostname, or delete it. The post-MVP roadmap tracks stopping updates after
such rejections.
[Dyn return codes](https://help.dyn.com/return-codes.html) ·
[No-IP update responses](https://www.noip.com/integrate/response)

### Cloudflare record validation

Use a hostname with exactly one existing A record in DNS-only mode. The
current ddflare library checks the number of matching records and leaves
type and proxy validation to the operator. The post-MVP roadmap tracks
upgrading ddflare once the library validates the target before writing.
[ddflare issue #136](https://github.com/ddflare/ddflare/issues/136)

ddkube verifies updates through the manager's `Resolve` method. In the
current ddflare version, Cloudflare's implementation uses the system DNS
resolver. A proxied record resolves to Cloudflare's addresses, so this lookup
cannot confirm the configured IPv4. If ddflare adds a Cloudflare API lookup
to `Resolve`, ddkube will use it through the same interface.

### Cloudflare zone lookup

ddflare derives the Cloudflare zone from the final two labels of the hostname.
This can prevent updates for zones such as `example.co.uk` and delegated
subzones such as `team.example.com`. Hostnames with a trailing dot are also
rejected. [ddflare issue #138](https://github.com/ddflare/ddflare/issues/138)
