package proxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/caddyserver/certmagic"
	log "github.com/go-pkgz/lgr"
	R "github.com/go-pkgz/rest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/umputun/reproxy/app/discovery"
)

// sslMode defines ssl mode for rest server
type sslMode int8

const (
	// SSLNone defines to run http server only
	SSLNone sslMode = iota

	// SSLStatic defines to run both https and http server. Redirect http to https
	SSLStatic

	// SSLAuto defines to run both https and http server. Redirect http to https. Https server with autocert support
	SSLAuto
)

// SSLConfig holds all ssl params for rest server
type SSLConfig struct {
	SSLMode        sslMode
	Cert           string
	Key            string
	RedirHTTPPort  int
	NoHTTPRedirect bool // disable http to https redirect server

	ACMEDirectory         string                // URL of the ACME directory to use
	ACMELocation          string                // directory where the obtained certificates are stored
	ACMEEmail             string                // email address to use for the ACME account
	FQDNs                 []string              // list of fully qualified domain names to manage certificates for
	DNSProvider           certmagic.DNSProvider // provider to use for DNS-01 challenges
	TTL                   time.Duration         // TTL to use when setting DNS records for DNS-01 challenges
	DNSPropagationTimeout time.Duration         // maximum time to wait for DNS-01 challenge records to propagate
}

// httpToHTTPSRouter creates new router which does redirect from http to https server
// with default middlewares. Used in 'static' ssl mode.
func (h *Http) httpToHTTPSRouter() http.Handler {
	log.Printf("[DEBUG] create https-to-http redirect routes")
	return R.Wrap(h.redirectHandler(), R.Recoverer(log.Default()))
}

// httpChallengeRouter creates new router which performs ACME "http-01" challenge response
// with default middlewares. This part is necessary to obtain certificate from LE.
// If it receives not a acme challenge it performs redirect to https server.
// Used in 'auto' ssl mode.
func (h *Http) httpChallengeRouter(m AutocertManager) http.Handler {
	log.Printf("[DEBUG] create http-challenge routes")
	return R.Wrap(m.HTTPHandler(h.redirectHandler()), R.Recoverer(log.Default()))
}

// httpChallengeOnlyRouter creates new router which performs ACME "http-01" challenge response only.
// Non-challenge requests get 404 instead of redirect. Used in 'auto' ssl mode with --ssl.no-redirect.
func (h *Http) httpChallengeOnlyRouter(m AutocertManager) http.Handler {
	log.Printf("[DEBUG] create http-challenge-only routes (no redirect)")
	notFound := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	return R.Wrap(m.HTTPHandler(notFound), R.Recoverer(log.Default()))
}

func (h *Http) redirectHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server := discovery.HostName(r.Host)
		if strings.Contains(server, ":") {
			server = "[" + server + "]" // an ipv6 literal needs its brackets back in a url
		}
		// use standard HTTPS port by default
		httpsPort := 443
		// no need to specify the port if it's the standard HTTPS port
		portSuffix := fmt.Sprintf(":%d", httpsPort)
		if httpsPort == 443 {
			portSuffix = ""
		}
		// escaped path, the decoded one would turn %3F, %23 and %25 into ?, # and a bare %
		newURL := fmt.Sprintf("https://%s%s%s", server, portSuffix, r.URL.EscapedPath())
		if r.URL.RawQuery != "" {
			newURL += "?" + r.URL.RawQuery
		}
		// standard http->https upgrade: redirect target is built from the request Host header,
		// matching the pattern used by Go's autocert HTTPHandler, nginx, Caddy. Browsers send Host
		// based on URL hostname, so an attacker cannot make a victim's browser send a foreign Host
		// to redirect them elsewhere; a self-spoofed Host only redirects the spoofer to themselves.
		http.Redirect(w, r, newURL, http.StatusTemporaryRedirect) //nolint:gosec // see comment above
	})
}

//go:generate moq -out dns_provider_mock.go -fmt goimports . dnsProvider

type dnsProvider interface{ certmagic.DNSProvider }

// AutocertManager specifies methods for the automatic ACME certificate manager to implement
type AutocertManager interface {
	GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error)
	HTTPHandler(http.Handler) http.Handler
	CheckDomain(ctx context.Context, name string) error
}

func (h *Http) makeAutocertManager() AutocertManager {
	log.Printf("[DEBUG] autocert manager for domains: %+v, location: %s, email: %q, dns provider: %T",
		h.SSLConfig.FQDNs, h.SSLConfig.ACMELocation, h.SSLConfig.ACMEEmail, h.SSLConfig.DNSProvider)

	mngr := &cmmanager{}

	fqdns := map[string]struct{}{}
	for _, fqdn := range h.SSLConfig.FQDNs {
		fqdns[fqdn] = struct{}{}
	}

	logger := zap.New(zapcore.NewCore(
		zapcore.NewConsoleEncoder(zapcore.EncoderConfig{
			MessageKey:     "msg",
			EncodeDuration: zapcore.StringDurationEncoder,
		}),
		nopSyncer{Writer: log.ToWriter(log.Default(), "[WARN][certmagic]")},
		zap.WarnLevel,
	))

	// certmagic requires to make a configuration template in order to keep up
	// with the changes, for instance, in DNS providers in runtime in cache
	// configuration template itself is required in order to allow cache to invoke
	// certificate renewal at the time when the certificate is about to expire
	magicTmpl := certmagic.Config{
		RenewalWindowRatio: certmagic.DefaultRenewalWindowRatio,
		KeySource:          certmagic.DefaultKeyGenerator,
		Storage:            &certmagic.FileStorage{Path: h.SSLConfig.ACMELocation},
		OnDemand: &certmagic.OnDemandConfig{
			DecisionFunc: func(_ context.Context, name string) error {
				// check static FQDNs first (for explicit configuration)
				if _, ok := fqdns[name]; ok {
					return nil
				}
				// check dynamic servers from discovery providers
				if slices.Contains(h.Servers(), name) {
					return nil
				}
				return fmt.Errorf("not allowed domain %q", name)
			},
		},
		Logger: logger,
	}
	var cache *certmagic.Cache
	cache = certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(_ certmagic.Certificate) (*certmagic.Config, error) {
			return certmagic.New(cache, magicTmpl), nil
		},
		Logger: logger,
	})
	magic := certmagic.New(cache, magicTmpl)

	// configure the ACMEIssuer
	acmeIssuer := certmagic.ACMEIssuer{
		CA:     h.SSLConfig.ACMEDirectory,
		Email:  h.SSLConfig.ACMEEmail,
		Agreed: true,
		Logger: logger,
	}

	// use RedirHTTPPort if specified for the HTTP challenge
	// this allows ACME HTTP challenges to work in environments
	// where binding to port 80 isn't possible
	if h.SSLConfig.RedirHTTPPort != 0 {
		acmeIssuer.AltHTTPPort = h.SSLConfig.RedirHTTPPort
	}

	// certmagic binds port 443 for the TLS-ALPN challenge unless told where https is served already,
	// and a failed bind fails the whole issuance without trying the HTTP challenge
	if _, port, err := net.SplitHostPort(h.Address); err == nil {
		if tlsPort, err := strconv.Atoi(port); err == nil {
			acmeIssuer.AltTLSALPNPort = tlsPort
		}
	}

	acme := certmagic.NewACMEIssuer(magic, acmeIssuer)
	if h.SSLConfig.DNSProvider != nil {
		acme.DNS01Solver = &certmagic.DNS01Solver{
			DNSProvider:        h.SSLConfig.DNSProvider,
			TTL:                h.SSLConfig.TTL,
			PropagationTimeout: h.SSLConfig.DNSPropagationTimeout,
			Logger:             logger,
			Resolvers:          h.dnsResolvers,
		}
	}
	magic.Issuers = []certmagic.Issuer{acme}

	mngr.magic = magic
	mngr.acme = acme

	return mngr
}

type nopSyncer struct{ io.Writer }

func (nopSyncer) Sync() error { return nil }

type cmmanager struct {
	magic *certmagic.Config
	acme  *certmagic.ACMEIssuer
}

// GetCertificate returns certificate for the autocert manager
func (c cmmanager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert, err := c.magic.GetCertificate(hello)
	if err != nil {
		return nil, fmt.Errorf("failed to get certificate: %w", err)
	}
	return cert, nil
}

// HTTPHandler returns http handler for the autocert manager
func (c cmmanager) HTTPHandler(next http.Handler) http.Handler {
	return c.acme.HTTPChallengeHandler(next)
}

// CheckDomain checks if the domain is allowed by the autocert manager
func (c cmmanager) CheckDomain(ctx context.Context, name string) error {
	if c.magic.OnDemand == nil || c.magic.OnDemand.DecisionFunc == nil {
		return nil
	}
	if err := c.magic.OnDemand.DecisionFunc(ctx, name); err != nil {
		return fmt.Errorf("domain check failed: %w", err)
	}
	return nil
}

// makeHTTPSAutoCertServer makes https server with autocert mode (LE support)
func (h *Http) makeHTTPSAutocertServer(address string, router http.Handler, m AutocertManager) *http.Server {
	server := h.makeHTTPServer(address, router)
	cfg := h.makeTLSConfig()
	cfg.GetCertificate = m.GetCertificate
	cfg.NextProtos = []string{"h2", "http/1.1", "acme-tls/1"} // the last one is for the TLS-ALPN challenge
	server.TLSConfig = cfg
	return server
}

// makeHTTPSServer makes https server for static mode
func (h *Http) makeHTTPSServer(address string, router http.Handler) *http.Server {
	server := h.makeHTTPServer(address, router)
	server.TLSConfig = h.makeTLSConfig()
	return server
}

func (h *Http) makeTLSConfig() *tls.Config {
	return &tls.Config{
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
		},
		MinVersion: tls.VersionTLS12,
		CurvePreferences: []tls.CurveID{
			tls.CurveP256,
			tls.X25519,
			tls.CurveP384,
			tls.X25519MLKEM768,
			tls.SecP256r1MLKEM768,
			tls.SecP384r1MLKEM1024,
		},
	}
}
