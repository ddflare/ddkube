# Post-MVP provider write rejection handling

## MVP behavior

ddkube uses the public ddflare manager for Cloudflare, Dyn, and No-IP.
Provider setup failures such as a missing Secret or an empty token set
`Ready=False` with reason `ProviderConfigurationError`. A corrected Secret
can be picked up on the next scheduled poll or registration edit.

A failed provider write sets `Ready=False` with reason `UpdateFailed` and
records a credential-safe error on the pending reservation. The controller
verifies the record, since a write may have succeeded before an error reached
the controller. Another write requires a fresh successful lookup showing a
mismatch and an expired cooldown.
[Write verification and cooldown](update-cooldown.md#verifying-a-write)

This policy can retry credentials or hostnames that a provider has already
rejected. Dyn and No-IP require operator intervention for some responses.
Treat the shared rejection handling below as a prerequisite for claiming
full support for those providers.
[Dyn return codes](https://help.dyn.com/return-codes.html) ·
[No-IP update responses](https://www.noip.com/integrate/response)

## Expose a shared rejection error in ddflare

Keep the public `Update(fqdn, ip string) error` signature. Return a shared
error type with a credential-safe message for definitive rejections that
require the operator to correct the configuration. Classify each provider's
responses inside its ddflare backend.

- Preserve the structured DynDNS response codes in the shared Dyn and No-IP
  backend. Verify parsing against the documented codes, including Dyn's
  `notfqdn` response.
- Use Cloudflare SDK errors and explicit record validation failures inside
  the Cloudflare backend. Identify definitive rejections by their specific
  cause. A generic HTTP `400` response requires more information to classify.
- Keep timeouts, temporary provider failures, rate limits, and unknown
  responses on the verification path. Test classifications through
  `Update` with local provider fixtures.

## Use the shared error in ddkube

Set `ProviderWriteBlocked=True` after a definitive rejection. Report the
provider's safe explanation, clear the pending reservation, and preserve the
saved cooldown. Keep the block across restarts and registration edits. If a
status write conflicts, record the block only while the same reservation is
pending.

Allow an operator to resume after fixing the problem. The reviewed annotation
design exposes a `"false"` prompt while blocked, accepts `"true"` as the manual
request, and removes the annotation after saving the unblock. The saved
cooldown and a fresh DNS lookup still govern the next write. Test recovery
across status and metadata updates and require a fresh request for each
subsequent rejection.
