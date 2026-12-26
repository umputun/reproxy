---
worth: maybe
where: vendor/github.com/libdns/scaleway/client.go:convertRecord
added: 2026-12-26
---
# scaleway challenge cleanup sends a wrong TTL

`convertRecord` multiplies the TTL by `time.Second`, but the record it gets already holds a `time.Duration`. The
record is created with the right TTL and returned with a corrupted one. Certmagic keeps the returned record and
passes it to `DeleteRecords`, where `removeDNSEntry` sends that TTL as part of the record identifier.

If Scaleway matches records on TTL too, the `_acme-challenge` TXT record stays in the zone after each issuance.
That part is not confirmed: it needs a live Scaleway account. The defect is in `github.com/libdns/scaleway`, and
v0.3.1, the latest release as of 2026-12-26, still has it. Found while reviewing PR #295.
