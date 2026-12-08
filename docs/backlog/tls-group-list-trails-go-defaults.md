---
worth: maybe
where: app/proxy/ssl.go:makeTLSConfig
added: 2026-12-08
---
# hardcoded TLS group list trails Go's defaults

`makeTLSConfig` sets an explicit `CurvePreferences` list, there since 96e5cd2 (2021) with no stated
reason. An explicit list does not pick up groups a Go release turns on by default, so each one needs a
manual edit, and until it lands a TLS 1.3 client offering only the new group fails the handshake. It
lagged twice in four days: PR #274 added `X25519MLKEM768`, PR #278 the two secp hybrids from Go 1.26.

Since Go 1.24 the list's order is ignored (Go applies its own preference order), so listing P-256 first
does nothing. The list now equals Go's default set minus `CurveP521`. Because it is explicit,
`GODEBUG=tlsmlkem=0` and `GODEBUG=tlssecpmlkem=0` have no effect, so an operator with a hybrid interop
problem has no runtime switch.

Dropping the list is a runtime behavior change for every deployment: P-521 becomes accepted, the GODEBUG
switches work again, and new default groups arrive with the toolchain. `TestSSL_KeyExchange` would need
its cases checked against the defaults. Undecided whether that is wanted over keeping the list in sync.
