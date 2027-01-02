<div align="center">
  <img class="logo" src="https://raw.githubusercontent.com/umputun/reproxy/master/site/logo-bg.svg" width="355px" height="142px" alt="Reproxy | Simple Reverse Proxy"/>
</div>

Reproxy is a simple edge HTTP(s) server / reverse proxy supporting various providers (docker, static, file, consul catalog). One or more providers supply information about the requested server, requested URL, destination URL, and health check URL. It is distributed as a single binary or as a docker container.

- Automatic SSL termination with <a href="https://letsencrypt.org/" rel="nofollow noopener noreferrer" target="_blank">Let's Encrypt</a>
- Support of user-provided SSL certificates
- Simple but flexible proxy rules
- Static, command-line proxy rules provider
- Dynamic, file-based proxy rules provider
- Docker provider with an automatic discovery
- Consul Catalog provider with discovery by service tags
- Support for multiple (virtual) hosts
- Optional traffic compression
- Optional IP-based access control
- Per-route basic authentication
- User-defined size limits and timeouts
- Single binary distribution
- Docker container distribution
- Built-in static assets server with optional "SPA friendly" mode
- Support for redirect rules 
- Optional limiter for the overall activity as well as for user's activity
- Live health check and fail-over/load-balancing  
- Management server with routes info and prometheus metrics
- Plugins support via RPC to implement custom functionality
- Optional logging with both Apache Log Format, and simplified stdout reports.
---
<div align="center">

[![build](https://github.com/umputun/reproxy/actions/workflows/ci.yml/badge.svg)](https://github.com/umputun/reproxy/actions/workflows/ci.yml)&nbsp;[![Coverage Status](https://coveralls.io/repos/github/umputun/reproxy/badge.svg?branch=master)](https://coveralls.io/github/umputun/reproxy?branch=master)&nbsp;[![Go Report Card](https://goreportcard.com/badge/github.com/umputun/reproxy)](https://goreportcard.com/report/github.com/umputun/reproxy)&nbsp;[![Docker Hub](https://img.shields.io/docker/automated/jrottenberg/ffmpeg.svg)](https://hub.docker.com/r/umputun/reproxy)

</div>

Server (host) can be set as FQDN, i.e. `s.example.com`, `*` (catch all) or a regex. Exact match takes priority, so if there are two rules with servers `example.com` and `example\.(com|org)`, request to `example.com/some/url` will match the former. When a host matches several `*.example.com` or regex servers, the longest server string wins, and servers of equal length are compared alphabetically, so with `*.example.com` and `^(admin|ops)\.example\.com$` the request to `admin.example.com` goes to the latter. Length decides precedence among overlapping patterns but does not measure how specific a regex is, so avoid overlaps between rules with different `auth` or `remote` settings. Requested url can be regex, for example `^/api/(.*)` and destination url may have regex matched groups in, i.e. `http://d.example.com:8080/$1`. For the example above `http://s.example.com/api/something?foo=bar` will be proxied to `http://d.example.com:8080/something?foo=bar`.

Exact and `*.example.com` server names match the host case-insensitively and ignore one trailing dot, so `Admin.Example.com` and `admin.example.com.` hit an `admin.example.com` rule. Regex servers match as written, so add `(?i)` when case should not matter. Route regexes match the escaped request path, where a space is `%20` and `ü` is `%C3%BC`, while static asset prefixes can be written as plain text. Route regexes are case-sensitive: when a protected route sits in front of an upstream that treats paths case-insensitively, add `(?i)` to that route.

For convenience, requests with the trailing `/` and without regex groups expanded to `/(.*)`, and destinations in those cases expanded to `/$1`. I.e. `/api/` -> `http://127.0.0.1/service` will be translated to `^/api/(.*)` -> `http://127.0.0.1/service/$1`.

Before route matching, reproxy rejects with 400 a request whose decoded path contains a `.` or `..` segment, repeated slashes (`//`), a `;` or a backslash. A single trailing slash is allowed. A request with an opaque target, i.e. `GET http:some/path`, gets 400 too.

After route matching, reproxy rejects with 400 a request whose path would change the host of the destination or, unless the route is a redirect, add a `.` or `..` segment to its path. This matters for routes without a slash between the prefix and the rest of the path. For example, with `^/api` -> `http://backend:8080` the request to `/api/users` is proxied to `http://backend:8080/users`, and `/api@example.com/users` is rejected. The same applies to a group right after a complete host, as in `^/api(.*)` -> `http://backend:8080$1`: it has to be empty or start with `/`. A group can still select the host if the host text before it is incomplete, which means empty or ending with `.`, `-`, `_` or `:`, i.e. `http://$1.internal/$2` or `http://svc-$1`. Of groups next to each other only the first can do that: in `http://svc-$1$2` the second one has to be empty or start with `/`, even if the first one is empty. If a group or `${host.1}` selected the host, the path can't start before the host text that follows it: with `http://$1$2.internal` a request where the second group starts with `/` is rejected. A group that selects the host picks the server the request goes to, so capture only the expected names, i.e. `(users|orders)` rather than `(.*)`.

The host substitution is supported in the destination URL. For example, `/files/${host}` will be replaced with the matched host name. `$host` (without braces) can also be used.

Groups of a regex server can be used in the destination URL as `${host.1}`, `${host.2}` and so on (braces required). For example, server `^([^.]+)\.example\.com$` with route `^/(.*)$` and destination `https://${host.1}.foo.com/$1` proxies `http://aaaa.example.com/some` to `https://aaaa.foo.com/some`. `$1`, `$2` keep referring to the route groups. A missing group is replaced with an empty string, and so is any `${host.N}` for an exact, `*` or `*.example.com` server, as those have no groups. Host values are inserted as is, without URL escaping, so keep server groups tight: anchor the regex with `^` and `$`, and capture only what a host label may hold, i.e. `([a-z0-9-]+)` rather than `(.*)`, which would also match `..` from a host like `...example.com`. Before route matching, reproxy rejects Host headers containing characters disallowed by HTTP host-header validation or containing `%`, returning 400. When a host token directly follows a route group, write the group with braces, i.e. `${1}${host.1}`, as `$1aaaa` would be read as a group named `1aaaa`.

Both HTTP and HTTPS supported. For HTTPS, static certificate can be used as well as automated ACME (Let's Encrypt) certificates. Optional assets server can be used to serve static files. Starting reproxy requires at least one provider defined. The rest of parameters are strictly optional and have sane default.

Examples:

 - with a static provider: `reproxy --static.enabled --static.rule="*,example.com/api/(.*),https://api.example.com/$1"`
 - with an automatic docker discovery: `reproxy --docker.enabled --docker.auto`
 - as a docker container: `docker up -p 80:8080 umputun/reproxy --docker.enabled --docker.auto`  
 - with automatic SSL: `docker up -p 80:8080 -p 443:8443 umputun/reproxy --docker.enabled --docker.auto --ssl.type=auto --ssl.fqdn=example.com`  

## Install

Reproxy distributed as a small self-contained binary as well as a docker image. Both binary and image support multiple architectures and multiple operating systems, including linux_x86_64, linux_arm64, linux_arm, macos_x86_64, macos_arm64, windows_x86_64 and windows_arm. We also provide both arm64 and x86 deb and rpm packages.

- for a binary distribution download the proper file in the [release section](https://github.com/umputun/reproxy/releases)
- for Homebrew users: `brew install umputun/apps/reproxy`
- docker container available on [Docker Hub](https://hub.docker.com/r/umputun/reproxy) as well as on [Github Container Registry](https://github.com/users/umputun/packages/container/reproxy/versions). I.e. `docker pull umputun/reproxy` or `docker pull ghcr.io/umputun/reproxy`.

Latest stable version has `:vX.Y.Z` docker tag (with `:latest` alias) and the current master has `:master` tag.

## Providers

Proxy rules supplied by various providers. Currently included - `file`, `docker`, `static` and `consul-catalog`. Each provider may define multiple routing rules for both proxied request and static (assets). User can sets multiple providers at the same time.

_See examples of various providers in [examples](https://github.com/umputun/reproxy/tree/master/examples)_

### Static provider

This is the simplest provider defining all mapping rules directly in the command line (or environment). Multiple rules supported. Each rule is 3 to 7 comma-separated elements `server,sourceurl,destination[,ping-url[,forward-health-checks[,timeout[,throttle]]]]`. For example:

- `*,^/api/(.*),https://api.example.com/$1` - proxy all request to any host/server with `/api` prefix to `https://api.example.com`
- `example.com,/foo/bar,https://api.example.com/zzz,https://api.example.com/ping` - proxy all requests to `example.com` and with `/foo/bar` url to `https://api.example.com/zzz` and it sees `https://api.example.com/ping` for the health check.
- `example.com,/foo/bar,https://api.example.com/zzz,https://api.example.com/ping,true` - same as above but also forwards `/ping` and `/health` requests to the backend.
- `example.com,^/upload/(.*),https://api.example.com/$1,,,5m` - per-route request timeout of 5 minutes (4th and 5th fields left empty to skip ping-url and forward-health-checks).
- `example.com,^/login,https://api.example.com/login,,,,2` - per-route throttle of 2 req/sec per user (positional fields before are left empty).

The 4th element defines an optional ping url used for health reporting. The 5th element optionally enables forwarding health check requests to the backend (`true`, `yes`, `1`). See [Health check](#ping-health-checks-and-fail-over) section for more details. The 6th element is an optional per-route request timeout (Go duration, e.g. `5m`, `30s`); `0` or empty inherits the global `--timeout.write` setting. The 7th element is an optional per-route req/sec limit per user; `0` or empty inherits `--throttle.user`. Empty positional fields are allowed (e.g. `,,` for the unused middle fields).

### File provider

This provider uses yaml file with routing rules.

`reproxy --file.enabled --file.name=config.yml`

Example of `config.yml`:

```yaml
default: # the same as * (catch-all) server
  - { route: "^/api/svc1/(.*)", dest: "http://127.0.0.1:8080/blah1/$1" }
  - {
      route: "/api/svc3/xyz",
      dest: "http://127.0.0.3:8080/blah3/xyz",
      ping: "http://127.0.0.3:8080/ping",
      remote: "192.168.1.0/24, 127.0.0.1", # optional, restrict access to the route
      forward-health-checks: true # optional, forward /ping and /health to backend
    }
  - {
      route: "^/admin/(.*)",
      dest: "http://127.0.0.4:8080/$1",
      auth: "admin:$2y$05$..." # optional, per-route basic auth (htpasswd bcrypt format)
    }
  - {
      route: "^/upload/(.*)",
      dest: "http://127.0.0.5:8080/$1",
      timeout: 5m # optional, per-route request timeout (Go duration). 0 or omitted inherits --timeout.write
    }
  - {
      route: "^/login",
      dest: "http://127.0.0.6:8080/login",
      throttle: 2 # optional, per-route req/sec per user. 0 or omitted inherits --throttle.user
    }
srv.example.com:
  - { route: "^/api/svc2/(.*)", dest: "http://127.0.0.2:8080/blah2/$1/abc" }
  - { route: "/web/", dest: "/var/www", "assets": true }
"*.files.example.com":
  - { route: "^/files/(.*)", dest: "http://123.123.200.200:8080/$host/$1" }
```

This is a dynamic provider and file change will be applied automatically.

**Multiple static sites on different domains** can be served by using server names as keys with `assets: true`:

```yaml
site-en.example.com:
  - { route: "/", dest: "/var/www/en", "assets": true }
site-ru.example.com:
  - { route: "/", dest: "/var/www/ru", "assets": true }
```

**Important:** the `route` field for asset rules must be a path prefix (e.g., `/`, `/web/`), not a regex. Regex patterns like `^/(.*)` won't work with `assets: true` because static asset matching uses path prefix comparison, not regex.

### Docker provider

Docker provider supports a fully automatic discovery (with `--docker.auto`) with no extra configuration needed. By default, it redirects all requests like `http://<url>/<container name>/(.*)` to the internal IP of the given container and the exposed port. Only active (running) containers will be detected.

This default can be changed with labels:

- `reproxy.server` - server (hostname) to match. Also can be a list of comma-separated servers.
- `reproxy.route` - source route (location)
- `reproxy.dest` - destination path. Note: this is not full url, but just the path which will be appended to container's ip:port
- `reproxy.port` - destination port for the discovered container
- `reproxy.ping` - ping path for the destination container.
- `reproxy.remote` - restrict access to the route with a list of comma-separated subnets or ips
- `reproxy.auth` - require basic auth for the route with comma-separated `user:bcrypt_hash` pairs (generated by `htpasswd -nbB`)
- `reproxy.assets` - set assets mapping as `web-root:location`, for example `reproxy.assets=/web:/var/www`
- `reproxy.keep-host` - keep host header as is (`yes`, `true`, `1`) or replace with destination host (`no`, `false`, `0`)
- `reproxy.forward-health-checks` - forward `/ping` and `/health` requests to the backend instead of reproxy handling them (`yes`, `true`, `1`). Useful when the backend has its own health check endpoints with application-specific responses.
- `reproxy.timeout` - per-route request timeout as a Go duration (e.g. `5m`, `30s`). `0` or unset inherits the global `--timeout.write`. Invalid values are ignored with a warning.
- `reproxy.throttle` - per-route req/sec limit per user. `0` or unset inherits `--throttle.user`. Invalid or negative values are ignored with a warning.
- `reproxy.enabled` - enable (`yes`, `true`, `1`) or disable (`no`, `false`, `0`) container from reproxy destinations.

Pls note: without `--docker.auto` the destination container has to have at least one of `reproxy.*` labels to be considered as a potential destination.

With `--docker.auto`, all containers with exposed port will be considered as routing destinations. There are 3 ways to restrict it:

- Exclude some containers explicitly with `--docker.exclude`, i.e. `--docker.exclude=c1 --docker.exclude=c2 ...`
- Allow only a particular docker network with `--docker.network`
- Set the label `reproxy.enabled=false` or `reproxy.enabled=no` or `reproxy.enabled=0`

Without `--docker.network`, reproxy uses the first network in name order that has an IPv4 address. If only one network is reachable, set `--docker.network` to its name.

If no `reproxy.route` defined, the default route is `^/<container_name>/(.*)`. In case if all proxied source should have the same prefix pattern, for example `/api/(.*)` user can define the common prefix (in this case `/api`) for all container-based routes. This can be done with `--docker.prefix` parameter.

Docker provider also allows to define multiple set of `reproxy.N.something` labels to match multiple distinct routes on the same container. This is useful as in some cases a single container may expose multiple endpoints, for example, public API and some admin API. All the labels above can be used with "N-index", i.e. `reproxy.1.server`, `reproxy.1.port` and so on. N should be in 0 to 9 range. `reproxy.enabled=false` excludes the whole container, while `reproxy.N.enabled=false` (or `no`, `0`) disables only route N, even when other `reproxy.N.*` labels or `--docker.auto` would enable it.

This is a dynamic provider and any change in container's status will be applied automatically.

### Consul Catalog provider

Use: `reproxy --consul-catalog.enabled`

Consul Catalog provider calls Consul API periodically (every second by default) to obtain services, which has any tag with `reproxy.` prefix. User can redefine check interval with `--consul-catalog.interval` command line flag as well as consul address with `--consul-catalog.address` command line option. The default address is `http://127.0.0.1:8500`. 

For example:
```
reproxy --consul-catalog.enabled --consul-catalog.address=http://192.168.1.100:8500 --consul-catalog.interval=10s  
```

By default, provider sets values for every service:
- enabled `false`
- server `*`
- route `^/(.*)`
- dest `http://<SERVICE_ADDRESS_FROM_CONSUL>/$1`
- ping `http://<SERVICE_ADDRESS_FROM_CONSUL>/ping`

This default can be changed with tags:

- `reproxy.server` - server (hostname) to match. Also, can be a list of comma-separated servers.
- `reproxy.route` - source route (location)
- `reproxy.dest` - destination path. Note: this is not full url, but just the path which will be appended to service's ip:port
- `reproxy.port` - destination and ping port for the discovered service, in place of the registered one. It does not enable the service by itself. Invalid values are ignored with a warning.
- `reproxy.remote` - restrict access to the route with a list of comma-separated subnets or ips
- `reproxy.auth` - require basic auth for the route with comma-separated `user:bcrypt_hash` pairs (generated by `htpasswd -nbB`)
- `reproxy.ping` - ping path for the destination service.
- `reproxy.forward-health-checks` - forward `/ping` and `/health` requests to the backend (`true`, `yes`, `1`).
- `reproxy.timeout` - per-route request timeout as a Go duration (e.g. `5m`, `30s`). `0` or unset inherits the global `--timeout.write`. Invalid values are ignored with a warning.
- `reproxy.throttle` - per-route req/sec limit per user. `0` or unset inherits `--throttle.user`. Invalid or negative values are ignored with a warning.
- `reproxy.enabled` - enable (`yes`, `true`, `1`) or disable (`any different value`) service from reproxy destinations.

### Compose-specific details

In case if rules set as a part of docker compose environment, destination with the regex group will conflict with compose syntax. I.e. attempt to use `https://api.example.com/$1` in compose environment will fail due to a syntax error. The standard solution here is to "escape" `$` sign by replacing it with `$$`, i.e. `https://api.example.com/$$1`. This substitution supported by docker compose and has nothing to do with reproxy itself. Another way is to use `@` instead of `$` which is supported on reproxy level, i.e. `https://api.example.com/@1`_


## SSL support

SSL mode (by default none) can be set to `auto` (ACME/LE certificates), `static` (existing certificate) or `none`. If `auto` turned on SSL certificate will be issued automatically for all discovered server names. User can override it by setting `--ssl.fqdn` value(s). In `auto` and `static` SSL mode, Reproxy will automatically add the `X-Forwarded-Proto` and `X-Forwarded-Port` headers, replacing values sent by a client that is not a [trusted proxy](#client-address-and-forwarded-headers). These headers are useful for services behind the proxy to know the original protocol (http or https) and port number used by the client.

When using ACME with discovery providers (docker, file, consul), SSL certificates are automatically obtained for newly discovered servers without requiring a reproxy restart.

### ACME Challenges

Reproxy supports three types of ACME challenges for SSL certificate validation:

1. **HTTP-01 Challenge** (default): Validates domain ownership by serving a token at a specific HTTP URL. Requires port 80 to be publicly accessible.

2. **TLS-ALPN-01 Challenge** (default): Validates domain ownership with a special TLS handshake on the https port. Requires port 443 to be publicly accessible and TLS to reach reproxy as is, not terminated by a load balancer or CDN in front of it.

3. **DNS-01 Challenge**: Validates domain ownership by creating DNS TXT records. This method:
   - Does not require port 80 or 443 to be accessible
   - Works with wildcard certificates
   - Requires a supported DNS provider configuration

#### Challenge Selection

Reproxy automatically determines which challenge method to use based on your configuration:

- **HTTP-01** and **TLS-ALPN-01** (default): Used when no DNS provider is configured. Reproxy tries one of them, and the other if the certificate authority can't connect, so it is enough to have either port 80 or port 443 publicly accessible. Reproxy still has to be able to listen on both local ports. If it runs without the rights for port 80, set `--ssl.http-port` to a higher one, e.g. `8080`
- **DNS-01**: Used when a DNS provider is configured

You don't need to explicitly select a challenge type - just configure a DNS provider if you want to use DNS-01 challenges.

DNS propagation checks time out after 2 minutes by default. Increase this with `--ssl.dns.propagation-timeout=5m` for zones that publish challenge records slowly. The `--ssl.dns.ttl` option controls the record TTL and does not change the propagation timeout.

#### Currently Supported DNS Providers

Reproxy currently includes support for the following DNS providers:

- **Cloudflare**: `--ssl.dns.type=cloudflare --ssl.dns.cloudflare.api-token=TOKEN`
- **Route53 (AWS)**: `--ssl.dns.type=route53 --ssl.dns.route53.region=REGION --ssl.dns.route53.hosted-zone-id=ID`
- **Gandi**: `--ssl.dns.type=gandi --ssl.dns.gandi.bearer-token=TOKEN`
- **DigitalOcean**: `--ssl.dns.type=digitalocean --ssl.dns.digitalocean.api-token=TOKEN`
- **Hetzner**: `--ssl.dns.type=hetzner --ssl.dns.hetzner.api-token=TOKEN`
- **Linode**: `--ssl.dns.type=linode --ssl.dns.linode.api-token=TOKEN`
- **GoDaddy**: `--ssl.dns.type=godaddy --ssl.dns.godaddy.api-token=TOKEN`
- **Namecheap**: `--ssl.dns.type=namecheap --ssl.dns.namecheap.api-key=KEY --ssl.dns.namecheap.user=USER`
- **Scaleway**: `--ssl.dns.type=scaleway --ssl.dns.scaleway.secret-key=KEY --ssl.dns.scaleway.organization-id=ID`
- **Porkbun**: `--ssl.dns.type=porkbun --ssl.dns.porkbun.api-key=KEY --ssl.dns.porkbun.api-secret-key=SECRET`
- **DNSimple**: `--ssl.dns.type=dnsimple --ssl.dns.dnsimple.api-access-token=TOKEN --ssl.dns.dnsimple.account-id=ID`
- **DuckDNS**: `--ssl.dns.type=duckdns --ssl.dns.duckdns.api-token=TOKEN`

Example with Cloudflare as DNS provider:
```
export SSL_DNS_CLOUDFLARE_API_TOKEN=your_api_token
reproxy --ssl.type=auto --ssl.dns.type=cloudflare --ssl.acme-email=admin@example.com --ssl.fqdn=example.com
```

The DNS-01 challenge is especially useful when:
- Your server has neither port 80 nor port 443 exposed publicly
- You need wildcard certificates (e.g., *.example.com)
- You're behind restrictive firewalls

## Headers 

Reproxy allows to sanitize (remove) incoming headers by passing `--drop-header` parameter (can be repeated). This parameter can be useful to make sure some of the headers, set internally by the services, can't be set/faked by the end user. For example if some of the services, responsible for the auth, sets `X-Auth-User` and `X-Auth-Token` it is likely makes sense to drop those headers from the incoming requests by passing `--drop-header=X-Auth-User --drop-header=X-Auth-Token` parameter or via environment `DROP_HEADERS=X-Auth-User,X-Auth-Token`

### Client address and forwarded headers

Reproxy sets `X-Real-IP` on every proxied request to the client address, overwriting any value sent by the client, and appends the connection's remote address to `X-Forwarded-For`.

By default the client address is the remote address of the connection, and incoming `X-Forwarded-For` is not used for it. Incoming `Forwarded`, `X-Forwarded-Host`, `X-Forwarded-Proto` and `X-Forwarded-Port` are dropped. Reproxy adds `X-Forwarded-Host` with the requested host, and in `auto` and `static` SSL mode it sets `X-Forwarded-Proto: https` and `X-Forwarded-Port: 443`.

When reproxy runs behind another proxy, a CDN or a load balancer, pass its addresses with `--trusted-proxy` (repeatable, IP or CIDR, env `TRUSTED_PROXIES=10.0.0.0/8,192.168.1.5`). For a request whose remote address is in that list, reproxy reads `X-Forwarded-For` from right to left, skips trusted addresses, and uses the first address that is not trusted as the client address. If every address is trusted, it uses the left-most one. If it meets an empty or malformed entry first, it stops and uses the remote address. `Forwarded`, `X-Forwarded-Host`, `X-Forwarded-Proto` and `X-Forwarded-Port` from a trusted proxy are kept, except the ones it lists in `Connection`.

The fronting proxy must append the address it received the request from to `X-Forwarded-For`, for example nginx with `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for`, and must overwrite or remove client-supplied `Forwarded`, `X-Forwarded-Host`, `X-Forwarded-Proto` and `X-Forwarded-Port`, because reproxy passes those through from it as is. An incoming `X-Real-IP` is never used, so a proxy that sets only `X-Real-IP` has to be configured to set `X-Forwarded-For` too. Every host inside a trusted range can report any client address, so keep the list to the actual proxies.

Backends that read `X-Forwarded-For` themselves should do it the same way: from the right, skipping only the addresses of proxies they trust and stopping at the first untrusted one. The left-most entry may be client-supplied and must not be trusted on position alone. `X-Real-IP` can be trusted only on requests that came through reproxy.

Behind Cloudflare, list [Cloudflare's IP ranges](https://www.cloudflare.com/ips/) in `--trusted-proxy`. Without it, backends see Cloudflare's address in `X-Real-IP`, the `X-Forwarded-Proto` and `X-Forwarded-Port` set by Cloudflare are dropped (see [#172](https://github.com/umputun/reproxy/issues/172)), and per-user throttling and the `--logger.stdout` log use the Cloudflare peer address instead of the visitor address.

The opposite function, setting outgoing header(s) supported as well. It can be useful in many cases, for example enforcing some custom CORS rules, security related headers and so on. This can be done with `--header` parameter (can be repeated) or env `HEADER`. For example, this is how it can be done with the docker compose:

```yaml
  environment:
      - HEADER=
          X-Frame-Options:SAMEORIGIN,
          X-XSS-Protection:1; mode=block;,
          Content-Security-Policy:default-src 'self'; style-src 'self' 'unsafe-inline';
```

## Logging

By default no request log generated. This can be turned on by setting `--logger.enabled`. The log (auto-rotated) has [Apache Combined Log Format](http://httpd.apache.org/docs/2.2/logs.html#combined)

User can also turn stdout log on with `--logger.stdout`. It won't affect the file logging above but will output some minimal info about processed requests, something like this:

```
2021/04/16 01:17:25.601 [INFO]  GET - /echo/image.png - xxx.xxx.xxx.xxx - 200 (155400) - 371.661251ms
2021/04/16 01:18:18.959 [INFO]  GET - /api/v1/params - xxx.xxx.xxx.xxx - 200 (74) - 1.217669m
```

The address in the line is the client address resolved with `--trusted-proxy`, see [client address and forwarded headers](#client-address-and-forwarded-headers). If the request, or otherwise the response, has an `X-Request-ID` header, its value is added at the end of the line.

## Assets Server

Users may turn the assets server on (off by default) to serve static files. As long as `--assets.location` set it treats every non-proxied request under `assets.root` as a request for static files. The assets server can be used without any proxy providers; in this mode, reproxy acts as a simple web server for the static content. Assets server also supports "spa mode" with `--assets.spa` where all not-found request forwarded to `index.html`.

In addition to the common assets server, multiple custom assets servers are supported. Each provider has a different way to define such a static rule, and some providers may not support it at all. For example, multiple asset servers make sense in static (command line provider), file provider, and even useful with docker providers, however it makes very little sense with consul catalog provider.

1. static provider - if destination element prefixed by `assets:` or `spa:` it will be treated as file-server. For example `*,/web,assets:/var/www,` will serve all `/web/*` request with a file server on top of `/var/www` directory. Note: the source element must be a path prefix (e.g., `/web`), not a regex pattern.
2. file provider - setting optional fields `assets: true` or `spa: true`. Note: the `route` field must be a path prefix (e.g., `/`, `/web/`), not a regex pattern.
3. docker provider - `reproxy.assets=web-root:location`, i.e. `reproxy.assets=/web:/var/www`. Switching to spa mode done by setting `reproxy.spa` to `yes` or `true`

### Caching

Assets server supports caching control with the `--assets.cache=<duration>` parameter. `0s` duration (default) turns caching control off. A duration is a sequence of decimal numbers, each with optional fraction and a unit suffix, such as "300ms", "1.5h" or "2h45m". Valid time units are "ns", "us" (or "µs"), "ms", "s", "m", "h" and "d". Use "d" only for a whole number of days, such as "7d", without other units.

There are two ways to set cache duration:

1. A single value for all static assets. This is as simple as `--assets.cache=48h`.
2. Custom duration for different mime types. It should include two parts - the default value and the pairs of mime:duration. In command line this looks like multiple `--assets.cache` options, i.e. `--assets.cache=48h --assets.cache=text/html:24h --assets.cache=image/png:2h`. Environment values should be comma-separated, i.e. `ASSETS_CACHE=48h,text/html:24h,image/png:2h`

With `--assets.cache` set, assets are sent with `Cache-Control: public` unless access to them is restricted: with global basic auth, and for static routes with per-route auth or an IP allowlist, the header is `Cache-Control: private`, so a shared cache in front of reproxy doesn't keep them and serve them to other clients. A `Cache-Control` already on the response with `no-store` or a bare `private`, set by a plugin or `--header`, is kept as is.

Custom 404 (not found) page can be set with `--assets.not-found=<path>` parameter. The path should be relative to the assets root. It applies to the common assets server (`--assets.location`) only; custom assets servers defined by providers serve the default 404 page.

## Using reproxy as a base image

Serving purely static content is one of the popular use cases. Usually this used for the separate frontend container providing UI only. With the assets server such a container is almost trivial to make. This is an example from the container serving [reproxy.io](http://reproxy.io)

```docker
FROM node:22-alpine as build

WORKDIR /build
COPY site/ /build
COPY README.md /build/src/index.md

RUN yarn --frozen-lockfile
RUN yarn build
RUN	ls -la /build/public

FROM ghcr.io/umputun/reproxy
COPY --from=build /build/public /srv/site
EXPOSE 8080
USER app
ENTRYPOINT ["/srv/reproxy", "--assets.location=/srv/site"]
```
All it needs is to copy stastic assets to some location and passing this location as `"--assets.location` to reproxy entrypoint.

## SPA-friendly mode

Some SPA applications counts on proxy to handle 404 on static asset in a special way, by redirecting it to "/index.html". This is similar to nginx's `try_files $uri $uri/ …` directive and, apparently, this functionality somewhat important for the modern web apps.

This mode is off by default and can be turned on by setting `--assets.spa` or `ASSETS_SPA=true` env.

## Redirects 

By default reproxy treats destination as a proxy location, i.e. it invokes http call internally and returns response back to the client. However by prefixing destination url with `@code` this behaviour can be changed to a permanent (status code 301) or temporary (status code 302) redirects. I.e. destination set to `@301 https://example.com/something` will cause permanent http redirect to `Location: https://example.com/something`

supported codes:

- `@301`, `@perm` - permanent redirect
- `@302`, `@temp`, `@tmp` - temporary redirect

## More options

- `--gzip`   enables gzip (or deflate) compression for responses. The decision is made per response, from its final headers:
  - media types matching `--gzip-exclude` are sent as is. The value is a comma-separated list of exact types (`image/png`) or prefixes (`audio/*`). The default skips audio, video, compressed images (jpeg, png, gif, webp, avif), woff fonts and common archives. A custom list replaces the default, and an empty value (`--gzip-exclude=`) turns exclusions off.
  - partial responses (`206`, or any response with `Content-Range`) are never compressed, so `Range` requests keep working.
  - reproxy does not recompress responses that already carry `Content-Encoding`. The client's `Accept-Encoding` is forwarded to the upstream, so an upstream that compresses on its own decides for its responses, and the exclude list applies only to compression done by reproxy.
  - a compressed response removes `Accept-Ranges` and the original `Content-Length`, and a strong `ETag` becomes weak (`W/"..."`), because its bytes differ from the original.
- `--max=N`  allows to set the maximum size of request (default 64k). Setting it to `0` disables the size check.
- `--timeout.*` various timeouts for both server and proxy transport. See `timeout` section in [All Application Options](#all-application-options). A zero or negative value means there will be no timeout.
- `--insecure` disables SSL verification on the destination host. This is useful for the self-signed certificates.

## Default ports

In order to eliminate the need to pass custom params/environment, the default `--listen` is dynamic and trying to be reasonable and helpful for the typical cases:

- If anything set by users to `--listen` all the logic below ignored and host:port passed in and used directly.
- If nothing set by users to `--listen` and reproxy runs outside the docker container, the default is `127.0.0.1:80` for http mode (`ssl.type=none`) and `127.0.0.1:443` for ssl mode (`ssl.type=auto` or `ssl.type=static`).
-  If nothing set by users to `--listen` and reproxy runs inside the docker, the default is `0.0.0.0:8080` for http mode, and `0.0.0.0:8443` for ssl mode.

Another default set in the similar dynamic way is `--ssl.http-port`. For run inside of the docker container it set to `8080` and without to `80`. 

On Linux, reproxy listens with plain TCP, not Multipath TCP (MPTCP). Go has enabled MPTCP on Linux listen sockets by default since 1.24, and reproxy turns that default off because the demonstrated exploit for kernel CVE-2026-98432 goes through an MPTCP listener. Clients that request MPTCP fall back to regular TCP. To restore Go's default, set the environment variable `GODEBUG=multipathtcp=2`. Plugins are separate binaries and keep their own default; a plugin can turn MPTCP off the same way, with `godebug multipathtcp=0` in its own `go.mod`.

## Ping, health checks and fail-over

reproxy provides two endpoints for this purpose:

- `/ping` responds with `pong` and indicates what reproxy up and running
- `/health` returns `200 OK` status if all destination servers responded to their ping request with `200` or `417 Expectation Failed` if any of servers responded with non-200 code. It also returns a json body with the number of services and of passed and failed pings. The details of each failure, which name internal servers and ping urls, go to the reproxy log as warnings. One round of pings answers all `/health` requests for 5 seconds, so frequent requests don't multiply the pings sent to destinations.

In addition to the endpoints above, reproxy supports optional live health checks. In this case (if enabled), each destination checked for ping response periodically and excluded failed destination routes. It is possible to return multiple identical destinations from the same or various providers, and the only passed picked. If numerous matches were discovered and passed - the final one picked according to `lb-type` strategy (by default random selection). With `lb-type=failover` it is the first healthy destination among the matching routes. For proxy routes with the same server and source, routes from an earlier provider (static, file, docker, consul-catalog) come first, and static rules and each server's routes in the file provider keep their configured order. Docker and consul-catalog routes keep no configured order.

To turn live health check on, user should set `--health-check.enabled` (or env `HEALTH_CHECK_ENABLED=true`). To customize checking interval `--health-check.interval=` can be used.

A ping follows redirects only within the backend it checks (same scheme, host and port), up to 3 of them. A redirect to any other address fails the ping, so a backend can't point reproxy's health checks at other hosts.

## Management API

Optional, can be turned on with `--mgmt.enabled`. Exposes 2 endpoints on `mgmt.listen` (address:port):

- `GET /routes` - list of all discovered routes
- `GET /metrics` - returns prometheus metrics (`http_requests_total`, `response_status` and `http_response_time_seconds`)

The management API has no authentication and lists every internal destination, so it listens on `127.0.0.1:8081` by default. Under docker (`REPROXY_IN_DOCKER` set, as in the official image) it listens on `0.0.0.0:8081`, so any container on the same docker network can reach it, a published port exposes it on the host, and with `network_mode: host` it listens on every host interface. Set `--mgmt.listen` explicitly when that is wider than you want, and to a private address when scraping metrics from another host without docker.

By default, metrics use route patterns as labels: `http_response_time_seconds` gets the matched route's pattern (e.g., `^/api/users/(.*)`) and the `server` label of `http_requests_total` gets the matched route's server (e.g., `*` or `example.com`), with `[unmatched]` for requests without a route. Paths and Host values sent by clients can't add series beyond those of the configured routes; series of routes removed by a discovery change stay until restart. `--mgmt.raw-labels` switches to raw request paths and hosts as labels; every distinct path and Host then adds a series without limit, so enable it only when clients can't reach reproxy freely. `--mgmt.low-cardinality` is deprecated and ignored, as its behavior is the default.

_see also [examples/metrics](https://github.com/umputun/reproxy/tree/master/examples/metrics)_

## Errors reporting

Reproxy returns 502 (Bad Gateway) error in case if request doesn't match to any provided routes and assets. In case if some unexpected, internal error happened it returns 500. By default reproxy renders the simplest text version of the error - "Server error". Setting `--error.enabled` turns on the default html error message and with `--error.template` user may set any custom html template file for the error rendering. The template has two vars: `{{.ErrCode}}` and `{{.ErrMessage}}`. For example this template `oh my! {{.ErrCode}} - {{.ErrMessage}}` will be rendered to `oh my! 502 - Bad Gateway`

## Throttling 

Reproxy allows to define system level max req/sec value for the overall system activity as well as per user. 0 values (default) treated as unlimited.

The user is identified by the client address, the same one reproxy sends in `X-Real-IP` (see [client address and forwarded headers](#client-address-and-forwarded-headers)), so a client can't escape the limit by changing `X-Forwarded-For` or `X-Real-IP`. Limits are checked before global and per-route basic auth, so requests with wrong credentials count against them too.

User activity limited for both matched and unmatched routes. All unmatched routes considered as a "single destination group" and get a common limiter which is `rate*3`. It means if 10 (req/sec) defined with `--throttle.user=10` the end user will be able to perform up to 30 request pers second for either static assets or unmatched routes. For matched routes this limiter maintained per destination (route), i.e. request proxied to s1.example.com/api will allow 10 r/s and the request proxied to s2.example.com will allow another 10 r/s. The limit state of a client address expires in a minute, so a client staying at the limit gets one extra burst per minute. Expired entries are replaced as new clients arrive, so memory is bounded by the busiest minute.

### Per-route timeout and throttle

Individual routes can override the global `--timeout.write` and `--throttle.user` settings via provider-specific `timeout` and `throttle` fields. This is useful for long-running endpoints (e.g. uploads, report generation) that need a deadline higher than the global write timeout, and for tightening rate limits on sensitive routes (e.g. login) without raising the global ceiling for everything else.

Precedence is "zero inherits global, positive overrides": a route with `timeout: 0` (or no `timeout` field) keeps the global `--timeout.write`; a route with `timeout: 5m` overrides it for matched requests only. The same rule applies to `throttle`.

The per-route timeout overrides the connection's read and write deadlines for matched requests, so it can extend past the global `--timeout.write` (default 30s). Routes without a per-route timeout still respect the global setting.

`--timeout.read-body` (default 60s) limits how long a client may take to send a whole request, headers and body, so a client trickling a body can't hold a connection and its upstream request open indefinitely. Once the body is read, the limit no longer applies, so long responses are not affected. Uploads that take longer, for example large files over slow links, need a per-route `timeout`, which replaces this limit for the route, or a higher global value; `0` turns the limit off. For HTTPS, Go limits the TLS handshake by the smallest positive value of `--timeout.read-header`, `--timeout.read-body` and `--timeout.write`, so a short `--timeout.read-body` also shortens the handshake.

**Limitation — transport-level response-header timeout:** the per-route `timeout` does NOT override `--timeout.resp-header` (default 5s). That timeout is set on the shared `http.Transport` and applies before the upstream begins sending response headers. If an upstream takes longer than `--timeout.resp-header` to start its response (e.g. a slow report endpoint), the request fails at that boundary regardless of the per-route `timeout`. To support such routes, raise `--timeout.resp-header` globally to the maximum needed by any slow-response route. Per-route override of transport-level timeouts is intentionally out of scope.

Provider syntax:
- **File provider** (YAML): `timeout: 5m`, `throttle: 2`
- **Static provider** (CSV): 6th and 7th positional fields, e.g. `*,^/upload/(.*),http://up:8080/$1,,,5m,2`
- **Docker provider**: `reproxy.timeout=5m`, `reproxy.throttle=2` (or `reproxy.<n>.timeout` / `reproxy.<n>.throttle` for multi-route containers)
- **Consul Catalog provider**: `reproxy.timeout=5m`, `reproxy.throttle=2`

## Upstream connection limits

Reproxy allows configuring upstream connection pool settings to control how many connections are maintained to backend servers:

- `--upstream.max-idle-conns` - Maximum number of idle connections across all upstream hosts. Default: 100.
- `--upstream.max-conns` - Maximum number of connections per upstream host (0 = unlimited). Default: 0.

Setting `--upstream.max-conns` limits concurrent connections to each backend, which is useful when upstream servers have limited capacity or to prevent connection exhaustion.

## Basic auth

Reproxy supports basic auth in two modes: global (all routes) and per-route.

### Global basic auth

Global basic auth protects all routes. This is useful for protecting endpoints during development and testing. To enable, set the htpasswd file with `--basic-htpasswd=<file location>` or env `BASIC_HTPASSWD=<file location>`.

Reproxy expects htpasswd file to be in the following format:

```
username1:bcrypt(password1)
username2:bcrypt(password2)
...
```
this can be generated with `htpasswd -nbB` command, i.e. `htpasswd -nbB test passwd`

### Per-route basic auth

Per-route auth allows different credentials for different routes. When a route has per-route auth configured, global auth is bypassed for that route. Per-route auth is configured via provider-specific settings:

- **File provider**: `auth` field in YAML, e.g., `auth: "user1:$2y$..., user2:$2y$..."`
- **Docker provider**: `reproxy.auth` label
- **Consul Catalog provider**: `reproxy.auth` tag
- **Static provider**: not supported (use file provider for per-route auth)

The format is a comma-separated list of `user:bcrypt_hash` pairs (same htpasswd format). Multiple users can be specified for the same route.

Example with docker-compose:
```yaml
services:
  admin-api:
    labels:
      - "reproxy.route=^/admin/(.*)"
      - "reproxy.dest=/$1"
      - "reproxy.auth=admin:$$2y$$05$$hashedpassword"
```

Note: In docker-compose, `$` must be escaped as `$$`.

## IP-based access control

Reproxy allows restricting access to the routes with a list of comma-separated subnets or ips. This is useful for the development and testing, before allowing unrestricted access to them. It also can be used to restrict access to the internal services. By default, all the routes are open for all the clients.

To restrict access to the routes, user should set appropriate keys for the routes, i.e. `reproxy.remote` for docker and consul, and `remote` for file provider. The value should be a list of comma-separated subnets or ips or subnets. For example `127.0.0.1, 192.168.1.0/24`. For more details see [docker provider](#docker-provider) and [consul catalog provider](#consul-catalog-provider) sections.

The check uses the same client address reproxy sends to the backend in `X-Real-IP`, see [client address and forwarded headers](#client-address-and-forwarded-headers). Without `--trusted-proxy` this is the remote address of the connection. Behind another proxy, set `--trusted-proxy` to that proxy's address and the check uses the client address it reports in `X-Forwarded-For`.

`--remote-lookup-headers` is deprecated. It used to read `X-Real-IP` and `X-Forwarded-For` from any sender, which let a client pick its own address. Reproxy refuses to start when it is set without `--trusted-proxy`, because ignoring it could let the fronting proxy's own address pass the allowlist on behalf of every client. With `--trusted-proxy` set, it is ignored.


## Plugins support

The core functionality of reproxy can be extended with external plugins. Each plugin is an independent process/container implementing [rpc server](https://golang.org/pkg/net/rpc/). Plugins are registered with reproxy conductor and added to the chain of the middlewares. Each plugin receives the request as route matching saw it, with headers and all matching route info, and responds with the headers and the status code. Any status code >= 400 treated as an error response and terminates flow immediately with the proxy error. There are two types of headers plugins can set:

- `HeadersIn` - incoming headers. Those will be sent to the proxied url, even if the client lists them in its `Connection` header
- `HeadersOut` - outgoing headers. Will be sent back to the client 

The request fields describe the request the way route matching saw it:

- `URL` - path and query, with the path in canonical escaping, so `/%66ail` arrives as `/fail`
- `Host` - request host without the port, e.g. `example.com` or `::1`
- `RemoteAddr` - the TCP peer as `ip:port`, which is a proxy's address when reproxy runs behind one
- `Header` - the request headers; `X-Real-IP` is replaced with the client address resolved through `--trusted-proxy` before the first plugin runs, while `X-Forwarded-For` stays as received and is trustworthy only for hops from trusted proxies. A plugin earlier in the chain can still change any of them via `HeadersIn`

`X-Real-IP`, `X-Forwarded-For`, `Forwarded` and `X-Forwarded-Host/Proto/Port` set through `HeadersIn` are handled like the ones sent by the client, see [client address and forwarded headers](#client-address-and-forwarded-headers). For example, `X-Forwarded-Proto` set by a plugin reaches the backend only when the request came from a trusted proxy.

By default headers set by a plugin will be mixed with the original headers. In case if plugin need to control all the headers, for example drop some of them, `OverrideHeaders*` field can be set by a plugin indicating to the core reproxy process the need to overwrite all the headers instead of mixing them in.

- `OverrideHeadersIn` - indicates plugin responsible for all incoming headers.
- `OverrideHeadersOut` - indicates plugin responsible for all outgoing headers 

To simplify the development process all the building blocks provided. It includes `lib.Plugin` handling registration, listening and dispatching calls as well as `lib.Request` and `lib.Response` defining input and output. Plugin's authors should implement concrete handlers satisfying `func(req lib.Request, res *lib.HandlerResponse) (err error)` signature. Each plugin may contain multiple handlers like this.

Anyone who can reach the registration listener (`--plugin.listen`) can add or remove plugins, and a removed auth plugin means unauthenticated requests pass. When the listener is reachable by anything but reproxy's own plugins, for example on a shared docker network, set `--plugin.secret`. Registration and unregistration without that secret as a bearer token are then refused; `lib.Plugin` sends it when its `Secret` field is set.

Unregistration (`DELETE`) removes a plugin only when both its name and address match the registration, so an old instance shutting down after its replacement registered from another address leaves the replacement in place. `lib.Plugin` sends the address it registered with; a client calling the registration API directly has to do the same.

reproxy keeps registrations in memory, so after it restarts, requests skip every plugin until that plugin registers again. A running `lib.Plugin` renews its registration (`PUT`) every 5s, and a renewal adds the plugin back when its name is missing. Until a renewal succeeds, requests are served without the plugin, so an auth plugin's check is skipped for at least that long. When no plugin holds the name, the first registration or renewal to succeed wins, which during a rolling update can be the older instance. A renewal for a name already registered, from any address, changes nothing and still answers 200. Recovery needs both a plugin built with this `lib` and a reproxy that accepts `PUT`; older versions on either side need the plugin restarted after reproxy restarts.

When reproxy can't listen on `--plugin.listen`, it logs a warning and serves without plugins, so an auth plugin's check is skipped on every request; watch for that warning when plugins enforce access. Outside docker the management API (`--mgmt.listen`) defaults to the same `127.0.0.1:8081`. The plugin listener binds first, so with both enabled on the default address the management API fails to start with a warning; give one of them another address.

All plugin calls of one request, including connecting to a plugin, share a time limit, `--plugin.timeout` (5s by default, also capped by the request's own deadline, 0 for no limit). A request whose plugins don't answer in time fails with 500. Each call uses a connection of its own, so a call that runs out of time closes only that connection and doesn't affect other requests. Up to 16 idle connections per plugin are kept for reuse; the number of open connections to a plugin grows with the number of its concurrent calls.


_See [examples/plugin](https://github.com/umputun/reproxy/tree/master/examples/plugin) for more info_

## Container security

By default, the reproxy container runs under the root user to simplify the initial setup and access the docker's socket. This is needed to allow the docker provider discovery of the running containers. However, if such a discovery is not required or the docker provider not in use, it is recommended to change the user to some less-privileged one. It can be done on the docker-compose level and on docker level with `user` option, see the section below for details.

Sometimes, even with inside-the-docker routing, it makes sense to disable the docker provider and setup rules with either static or file provider. All the containers running within a compose sharing the same network and accessible via local DNS. User can have a rule like this to avoid docker discovery: `- STATIC_RULES=*,/api/email/(.*),http://email-sender:8080/$$1`. This rule expects `email-sender` container defined inside the same compose. Please note: users can achieve the same result by using the docker network even if the destination service was defined in a different compose file. This way reproxy configuration can stay separate from the actual services.

There is nothing except reproxy binary inside the reproxy container, as it builds on top of an empty (scratch) image.

### Running with a non-root user

A user with UID `1001` (belonging to groups `1001` and `999`) is pre-created within the container and can be used for running reproxy as a non-root user:

```yaml
services:
  reproxy:
    user: 1001
    image: umputun/reproxy:latest
# <...>
# see examples/ssl/docker-compose.yml for the full file example
```

If you want to use the Docker provider, you will need to ensure this user has permission to access the Docker socket on the host system. How you set up these permissions depends on your host system configuration. For more information on configuring Docker socket permissions, see the [Docker documentation on securing the Docker daemon socket](https://docs.docker.com/engine/security/protect-access/).

## Options

Each option can be provided in two forms: command line or environment key:value pair. Some command line options have a short form, like `-l localhost:8080` and all of them have the long form, i.e `--listen=localhost:8080`. The environment key (name) [listed](#all-application-options) for each option as a suffix, i.e. `[$LISTEN]`.

All size options support unit suffixes, i.e. 10K (or 10k) for kilobytes, 16M (or 16m) for megabytes, 10G (or 10g) for gigabytes. Lack of any suffix (i.e. 1024) means bytes.

Some options are repeatable, in this case user may pass it multiple times with the command line, or comma-separated in env. For example `--ssl.fqdn` is such an option and can be passed as `--ssl.fqdn=a1.example.com --ssl.fqdn=a2.example.com` or as env `SSL_ACME_FQDN=a1.example.com,a2.example.com`

This is the list of all options supporting multiple elements: 

- `ssl.fqdn` (`SSL_ACME_FQDN`)
- `assets.cache` (`ASSETS_CACHE`)
- `docker.exclude` (`DOCKER_EXCLUDE`)
- `static.rule` (`$STATIC_RULES`)
- `header` (`$HEADER`)
- `drop-header` (`$DROP_HEADERS`)
- `trusted-proxy` (`$TRUSTED_PROXIES`)

## All Application Options

```
  -l, --listen=                     listen on host:port (default: 0.0.0.0:8080/8443 under docker, 127.0.0.1:80/443 without) [$LISTEN]
  -m, --max=                        max request size (default: 64K) [$MAX_SIZE]
  -g, --gzip                        enable gz compression [$GZIP]
      --gzip-exclude=               comma-separated media types never gz compressed, exact or type/*; empty disables exclusions (default: audio/*,video/*,image/jpeg,image/png,image/gif,image/webp,image/avif,font/woff,font/woff2,application/zip,application/gzip,application/x-gzip,application/x-7z-compressed,application/x-rar-compressed,application/vnd.rar,application/x-bzip2,application/x-xz,application/zstd) [$GZIP_EXCLUDE]
  -x, --header=                     outgoing proxy headers to add [$HEADER]
      --drop-header=                incoming headers to drop [$DROP_HEADERS]
      --basic-htpasswd=             htpasswd file for basic auth [$BASIC_HTPASSWD]      
      --lb-type=[random|failover|roundrobin]   load balancer type (default: random) [$LB_TYPE]
      --signature                   enable reproxy signature headers [$SIGNATURE]
      --remote-lookup-headers       deprecated, use --trusted-proxy [$REMOTE_LOOKUP_HEADERS]
      --trusted-proxy=              proxy IP or CIDR allowed to set X-Forwarded-For/Host/Proto/Port [$TRUSTED_PROXIES]
      --keep-host                   keep original Host header as default when proxying [$KEEP_HOST]
      --insecure                    skip SSL verification on destination host [$INSECURE]
      --dbg                         debug mode [$DEBUG]

ssl:
      --ssl.type=[none|static|auto] ssl (auto) support (default: none) [$SSL_TYPE]
      --ssl.cert=                   path to cert.pem file [$SSL_CERT]
      --ssl.key=                    path to key.pem file [$SSL_KEY]
      --ssl.acme-location=          dir where certificates will be stored by autocert manager (default: ./var/acme) [$SSL_ACME_LOCATION]
      --ssl.acme-email=             admin email for certificate notifications [$SSL_ACME_EMAIL]
      --ssl.http-port=              http port for redirect to https and acme challenge test (default: 8080 under docker, 80 without) [$SSL_HTTP_PORT]
      --ssl.fqdn=                   FQDN(s) for ACME certificates [$SSL_ACME_FQDN]

assets:
  -a, --assets.location=            assets location [$ASSETS_LOCATION]
      --assets.root=                assets web root (default: /) [$ASSETS_ROOT]
      --assets.spa                  spa treatment for assets [$ASSETS_SPA]
      --assets.cache=               cache duration for assets [$ASSETS_CACHE]
      --assets.not-found=           path to file to serve on 404, relative to location [$ASSETS_NOT_FOUND]

logger:
      --logger.stdout               enable stdout logging [$LOGGER_STDOUT]
      --logger.enabled              enable access and error rotated logs [$LOGGER_ENABLED]
      --logger.file=                location of access log (default: access.log) [$LOGGER_FILE]
      --logger.max-size=            maximum size before it gets rotated (default: 100M) [$LOGGER_MAX_SIZE]
      --logger.max-backups=         maximum number of old log files to retain (default: 10) [$LOGGER_MAX_BACKUPS]

docker:
      --docker.enabled              enable docker provider [$DOCKER_ENABLED]
      --docker.host=                docker host (default: unix:///var/run/docker.sock) [$DOCKER_HOST]
      --docker.network=             docker network [$DOCKER_NETWORK]
      --docker.exclude=             excluded containers [$DOCKER_EXCLUDE]
      --docker.auto                 enable automatic routing (without labels) [$DOCKER_AUTO]
      --docker.prefix=              prefix for docker source routes [$DOCKER_PREFIX]
      --docker.api-version=         docker API version (default: 1.24) [$DOCKER_API_VERSION]

consul-catalog:
      --consul-catalog.enabled      enable consul catalog provider [$CONSUL_CATALOG_ENABLED]
      --consul-catalog.address=     consul address (default: http://127.0.0.1:8500) [$CONSUL_CATALOG_ADDRESS]
      --consul-catalog.interval=    consul catalog check interval (default: 1s) [$CONSUL_CATALOG_INTERVAL]

file:
      --file.enabled                enable file provider [$FILE_ENABLED]
      --file.name=                  file name (default: reproxy.yml) [$FILE_NAME]
      --file.interval=              file check interval (default: 3s) [$FILE_INTERVAL]
      --file.delay=                 reload only after the file has been unchanged for this long (default: 500ms) [$FILE_DELAY]

static:
      --static.enabled              enable static provider [$STATIC_ENABLED]
      --static.rule=                routing rules [$STATIC_RULES]

timeout:
      --timeout.read-header=        read header server timeout (default: 5s) [$TIMEOUT_READ_HEADER]
      --timeout.read-body=          read request server timeout, headers and body, 0 for none (default: 60s) [$TIMEOUT_READ_BODY]
      --timeout.write=              write server timeout (default: 30s) [$TIMEOUT_WRITE]
      --timeout.idle=               idle server timeout (default: 30s) [$TIMEOUT_IDLE]
      --timeout.dial=               dial transport timeout (default: 30s) [$TIMEOUT_DIAL]
      --timeout.keep-alive=         keep-alive transport timeout (default: 30s) [$TIMEOUT_KEEP_ALIVE]
      --timeout.resp-header=        response header transport timeout (default: 5s) [$TIMEOUT_RESP_HEADER]
      --timeout.idle-conn=          idle connection transport timeout (default: 90s) [$TIMEOUT_IDLE_CONN]
      --timeout.tls=                TLS hanshake transport timeout (default: 10s) [$TIMEOUT_TLS]
      --timeout.continue=           expect continue transport timeout (default: 1s) [$TIMEOUT_CONTINUE]

mgmt:
      --mgmt.enabled                enable management API [$MGMT_ENABLED]
      --mgmt.listen=                listen on host:port (default: 0.0.0.0:8081 under docker, 127.0.0.1:8081 without) [$MGMT_LISTEN]
      --mgmt.raw-labels             use raw request paths and hosts as metrics labels [$MGMT_RAW_LABELS]
      --mgmt.low-cardinality        deprecated, route pattern labels are the default [$MGMT_LOW_CARDINALITY]

error:
      --error.enabled               enable html errors reporting [$ERROR_ENABLED]
      --error.template=             error message template file [$ERROR_TEMPLATE]

health-check:
      --health-check.enabled        enable automatic health-check [$HEALTH_CHECK_ENABLED]
      --health-check.interval=      automatic health-check interval (default: 300s) [$HEALTH_CHECK_INTERVAL]

throttle:
      --throttle.system=            throttle overall activity' (default: 0) [$THROTTLE_SYSTEM]
      --throttle.user=              limit req/sec per user and per proxy destination (default: 0) [$THROTTLE_USER]

upstream:
      --upstream.max-idle-conns=    max idle connections total (default: 100) [$UPSTREAM_MAX_IDLE_CONNS]
      --upstream.max-conns=         max connections per upstream host (0=unlimited) (default: 0) [$UPSTREAM_MAX_CONNS]

plugin:
      --plugin.enabled              enable plugin support [$PLUGIN_ENABLED]
      --plugin.listen=              registration listen on host:port (default: 127.0.0.1:8081) [$PLUGIN_LISTEN]
      --plugin.secret=              secret plugins must present to register [$PLUGIN_SECRET]
      --plugin.timeout=             limit for plugin calls of one request, 0 for none (default: 5s) [$PLUGIN_TIMEOUT]

Help Options:
  -h, --help                        Show this help message

```

## Status

The project is under active development and may have breaking changes till `v1` is released. However, we are trying our best not to break things unless there is a good reason. As of version 0.4.x, reproxy is considered good enough for real-life usage, and many setups are running it in production.
