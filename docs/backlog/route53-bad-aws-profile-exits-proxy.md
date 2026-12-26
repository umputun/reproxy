---
worth: later
where: vendor/github.com/libdns/route53/client.go:init
added: 2026-12-26
---
# a bad AWS profile name stops the whole proxy

`Provider.init` calls `log.Fatalf` when `config.LoadDefaultConfig` fails, for example when the profile given in
`--ssl.dns.route53.profile` does not exist. It runs on the first DNS-01 challenge, not at startup, so reproxy
starts, serves traffic, then exits on the first certificate request and takes every route down with it.

The defect is in `github.com/libdns/route53`, and v1.6.3, the latest release as of 2026-12-26, still has it. The
right fix is upstream: return the error from the record operations. Loading the AWS config once in `makeSSLConfig`
would turn it into a startup error on our side. Found while reviewing PR #295, no user report behind it.
