---
worth: later
where: vendor/github.com/go-pkgz/rest/logger/logger.go:Handler
added: 2026-12-26
---
# the stdout log cuts an IPv6 host to a bracket

With `--logger.stdout`, a request with `Host: [::1]:8080` is logged with the host `[`. The logger takes everything
before the first colon with `strings.Split(r.Host, ":")[0]`. Routing is not affected, it uses `discovery.HostName`.

The fix belongs in `github.com/go-pkgz/rest`: split off the port in a way that understands brackets, then update
the dependency here. Found while reviewing PR #295.
