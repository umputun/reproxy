# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Reproxy is a simple edge HTTP(s) reverse proxy supporting multiple providers (docker, static, file, consul catalog). It handles automatic SSL termination with Let's Encrypt, load balancing, health checks, and optional plugin support via RPC.

## Build and Test Commands

```bash
# run all tests
cd app && go test ./...

# run tests with race detection
cd app && go test -race -timeout=60s -count 1 ./...

# run specific test
cd app && go test -run TestName ./...

# run tests with coverage
cd app && go test -cover ./...

# build binary (from repo root)
make build

# build docker image
make docker

# run linter (from repo root)
golangci-lint run
```

## Architecture

### Core Components

- **app/main.go** - CLI entry point with all configuration options (flags, environment variables). Wires together providers, proxy server, and management services.

- **app/discovery/** - Service discovery layer
  - `discovery.go` - `Service` aggregates multiple providers, merges URL mappers, handles health checks
  - `provider/` - Provider implementations (docker, file, static, consul-catalog)
  - `URLMapper` - Core routing rule struct containing server, source regex, destination, health ping URL, match type, and per-route overrides (auth, IP allowlist, timeout, throttle)

- **app/proxy/** - HTTP/HTTPS proxy server
  - `proxy.go` - `Http` struct is the main proxy server, handles both http and https modes
  - `handlers.go` - Middleware handlers (throttling, auth, logging, headers)
  - `ssl.go` - SSL/TLS configuration and ACME (Let's Encrypt) autocert management
  - `health.go` - Health check endpoint handlers
  - `lb_selector.go` - Load balancer strategies (random, failover, roundrobin)
  - `only_from.go` - IP-based access control middleware

- **app/mgmt/** - Management API
  - `server.go` - Exposes `/routes` and `/metrics` endpoints
  - `metrics.go` - Prometheus metrics middleware

- **app/plugin/** - Plugin system
  - `conductor.go` - RPC server for plugin registration and middleware chain

- **lib/** - Plugin development library
  - Used by external plugins to implement custom middleware via RPC

### Request Flow

1. Request hits `proxy.Http.Run()` which sets up middleware chain
2. `matchHandler` middleware matches request to `URLMapper` via `discovery.Service.Match()`
3. Match result stored in request context
4. `proxyHandler` routes to either:
   - `httputil.ReverseProxy` for proxy matches (MTProxy)
   - File server for static matches (MTStatic)
   - Assets handler for default static files

### Provider Priority

Providers are processed in order: static → file → docker → consul-catalog. Earlier providers take precedence for conflicting rules.

### SSL Modes

- `SSLNone` - HTTP only
- `SSLStatic` - User-provided certificates
- `SSLAuto` - ACME/Let's Encrypt automatic certificates with DNS-01 challenges, or HTTP-01 and TLS-ALPN-01 when no DNS provider is set

## Testing Patterns

- **Port allocation**: Use `net.Listen("tcp", "127.0.0.1:0")` to get OS-allocated ports instead of random range - avoids port collisions when previous test's port is in TIME_WAIT state
- **httptest cleanup**: Always close `httptest.Server` with `defer ds.Close()` to prevent goroutine leaks between tests ("Fail in goroutine after TestX has completed" errors)
- **Context timeouts**: Context timeouts must be longer than `waitForServer` timeouts to allow proper server startup and cleanup
- **Connection bursts**: Bursts of new connections can overflow the macOS listen queue and cause "connection reset by peer", especially under `-race`. Give each such test its own `http.Transport` with `MaxConnsPerHost` to cap simultaneous connections
- **Plugins in tests**: `lib.Plugin.Do` registers the name on the process-wide `net/rpc` server for the life of the process. Give each test invocation a unique name (a package-level counter) so `go test -count` can repeat it. Cancel the plugin context and wait for `Do` to return before stopping reproxy
- **Certificate domains**: certmagic tracks pending certificate requests by domain for the whole process. Give each new test that obtains a certificate its own domain, or a failing test can break another one that uses the same name

## Key Patterns

- Configuration via `github.com/umputun/go-flags` with struct tags for CLI/env options
- Logging via `github.com/go-pkgz/lgr`
- Middleware chain built with `github.com/go-pkgz/rest.Wrap()`
- Mocks generated with moq, stored in same package with `_mock.go` suffix
- Tests use testify assertions
- Response writers inside the access-log middleware (e.g. gzip's `compressWriter`) must route body bytes through `Write` and must not implement `io.ReaderFrom`: gorilla's combined logger counts bytes only in its `Write` hook, so a `ReadFrom` path logs size 0
- `matchHandler` checks a request twice: `unsafePath` looks at the path the client sent, and the checks after `Match` look at the destination built from it (`HostChanged`, dot segments). Auth and address lists see only the client's path, so code that builds a destination from request text has to keep both. Test it with routes like `^/docs/?(.*)` and `^/api` -> `http://backend`, since the documented patterns never trigger these checks
- Client address: take it only from `TrustedProxies.clientIP(r)`. go-pkgz/rest's own lookup (`realip.Get`, used by its `logger` unless `IPfn` is set) trusts `X-Real-IP`, `CF-Connecting-IP` and `X-Forwarded-For` from any sender
- Route-ordering sorts (`mergeLists`, provider `List` sorts) must be `sort.SliceStable`: `sort.Slice` reorders equal elements once a slice has 13 or more, and the order of same-source routes decides the failover primary, round-robin rotation and provider precedence. Ordering tests need 13+ mappers and an input `sort.Slice` actually reorders: an already-sorted fixture passes it untouched, so confirm the test fails with `sort.Slice` before the fix. For the Docker and Consul Catalog `List` sorts, with the current Go sort: same-source, same-source, a shorter route, same-source, then nine more routes of that one shorter length reverses the same-source group
- Docker provider `parseContainerInfo` sits at the gocyclo limit of 30: parse a new label's value in a `get<Label>Value` helper beside `getKeepHostValue`, `getForwardHealthChecksValue` and `getSPAValue`, not inline in the loop

## Environment Detection

Reproxy auto-detects docker environment via `REPROXY_IN_DOCKER` env var and adjusts default ports:
- Docker: `0.0.0.0:8080` (http) / `0.0.0.0:8443` (https)
- Non-docker: `127.0.0.1:80` (http) / `127.0.0.1:443` (https)

## Adding DNS-01 Challenge Providers

DNS providers for ACME DNS-01 challenges use the libdns ecosystem (github.com/libdns). To add a new provider:

1. **Import** the libdns provider package in `app/main.go`
2. **Add choice** to `DNS.Type` field tag: `choice:"newprovider"`
3. **Add config struct** inside `DNS struct` with provider-specific fields (usually just `APIToken`)
4. **Add switch case** in `makeSSLConfig()` creating the provider instance
5. **Add test** in `main_test.go` following existing pattern (set opts, call makeSSLConfig, assert NotNil)
6. **Update README** DNS provider section

**Important considerations:**
- libdns providers themselves are tiny (~20-70KB), but some pull in large cloud SDKs (AWS ~5MB, Azure/Google similar)
- "Lightweight" providers (DigitalOcean, Hetzner, Linode) use HTTP APIs with minimal deps
- Check libdns version compatibility - some providers lag behind API changes (e.g., vultr v1.0.0 incompatible with libdns v1.1.x)
