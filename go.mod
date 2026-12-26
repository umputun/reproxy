module github.com/umputun/reproxy

go 1.27

// keep listeners on plain TCP: Go enables Multipath TCP on Linux listen sockets by default since 1.24,
// and the demonstrated CVE-2026-98432 exploit goes through MPTCP; GODEBUG=multipathtcp=2 at run time restores it
godebug multipathtcp=0

require (
	github.com/caddyserver/certmagic v0.25.6
	github.com/didip/tollbooth/v7 v7.0.2
	github.com/go-pkgz/lgr v0.14.1
	github.com/go-pkgz/repeater v1.2.0
	github.com/go-pkgz/rest v1.26.1
	github.com/gorilla/handlers v1.5.2
	github.com/libdns/cloudflare v0.2.2
	github.com/libdns/digitalocean v0.0.0-20250606071607-dfa7af5c2e31
	github.com/libdns/dnsimple v0.5.0
	github.com/libdns/duckdns v0.3.0
	github.com/libdns/gandi v1.2.1
	github.com/libdns/godaddy v1.1.0
	github.com/libdns/hetzner v1.0.0
	github.com/libdns/libdns v1.1.1
	github.com/libdns/linode v0.5.0
	github.com/libdns/namecheap v1.0.0
	github.com/libdns/porkbun v1.1.0
	github.com/libdns/route53 v1.6.3
	github.com/libdns/scaleway v0.3.1
	github.com/miekg/dns v1.1.74
	github.com/prometheus/client_golang v1.25.0
	github.com/stretchr/testify v1.12.1
	github.com/umputun/go-flags v1.5.1
	go.uber.org/zap v1.28.0
	golang.org/x/crypto v0.62.0
	golang.org/x/net v0.65.0
	gopkg.in/natefinch/lumberjack.v2 v2.2.1
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/aws/aws-sdk-go-v2 v1.51.2 // indirect
	github.com/aws/aws-sdk-go-v2/config v1.34.3 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.22.3 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.17 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.32 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/route53 v1.76.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.3 // indirect
	github.com/aws/smithy-go v1.32.1 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/caddyserver/zerossl v0.1.6 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/digitalocean/godo v1.260.0 // indirect
	github.com/dnsimple/dnsimple-go/v8 v8.3.1 // indirect
	github.com/felixge/httpsnoop v1.1.0 // indirect
	github.com/go-pkgz/expirable-cache/v3 v3.2.1 // indirect
	github.com/go-resty/resty/v2 v2.17.2 // indirect
	github.com/google/go-querystring v1.2.0 // indirect
	github.com/hashicorp/go-cleanhttp v0.5.2 // indirect
	github.com/hashicorp/go-retryablehttp v0.7.8 // indirect
	github.com/klauspost/cpuid/v2 v2.4.2 // indirect
	github.com/linode/linodego v1.69.1 // indirect
	github.com/mholt/acmez/v3 v3.2.0 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/pandatix/go-abnf v0.6.0 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.75.0 // indirect
	github.com/prometheus/procfs v0.23.0 // indirect
	github.com/scaleway/scaleway-sdk-go v1.44.0 // indirect
	github.com/shopspring/decimal v1.6.0 // indirect
	github.com/zeebo/blake3 v0.3.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/oauth2 v0.38.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
	gopkg.in/ini.v1 v1.68.0 // indirect
)
