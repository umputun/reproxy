package proxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	log "github.com/go-pkgz/lgr"
	"github.com/libdns/libdns"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/umputun/reproxy/app/proxy/acmetest"
)

func TestSSL_KeyExchange(t *testing.T) {
	p := Http{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewUnstartedServer(handler)
	server.Config = p.makeHTTPSServer(server.Listener.Addr().String(), handler)
	server.TLS = server.Config.TLSConfig
	server.StartTLS()
	defer server.Close()

	cases := []struct {
		name    string
		version uint16
		groups  []tls.CurveID
		want    tls.CurveID
	}{
		{"hybrid TLS 1.3", tls.VersionTLS13, []tls.CurveID{tls.X25519MLKEM768, tls.X25519}, tls.X25519MLKEM768},
		{"hybrid P-256 TLS 1.3", tls.VersionTLS13, []tls.CurveID{tls.SecP256r1MLKEM768}, tls.SecP256r1MLKEM768},
		{"hybrid P-384 TLS 1.3", tls.VersionTLS13, []tls.CurveID{tls.SecP384r1MLKEM1024}, tls.SecP384r1MLKEM1024},
		{"classical TLS 1.3", tls.VersionTLS13, []tls.CurveID{tls.CurveP256}, tls.CurveP256},
		{"classical TLS 1.2", tls.VersionTLS12, []tls.CurveID{tls.CurveP384}, tls.CurveP384},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := *server.Client()
			transport := client.Transport.(*http.Transport).Clone()
			defer transport.CloseIdleConnections()
			transport.TLSClientConfig.MinVersion = tc.version
			transport.TLSClientConfig.MaxVersion = tc.version
			transport.TLSClientConfig.CurvePreferences = tc.groups
			client.Transport = transport
			client.Timeout = 5 * time.Second

			req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL, http.NoBody)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusNoContent, resp.StatusCode)
			require.NotNil(t, resp.TLS)
			assert.Equal(t, tc.version, resp.TLS.Version)
			assert.Equal(t, tc.want.String(), resp.TLS.CurveID.String())
		})
	}
}

func TestSSL_Redirect(t *testing.T) {
	p := Http{}

	ts := httptest.NewServer(p.httpToHTTPSRouter())
	defer ts.Close()

	client := http.Client{
		// prevent http redirect
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},

		// allow self-signed certificate
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint
		},
	}

	// check http to https redirect response
	resp, err := client.Get(strings.Replace(ts.URL, "127.0.0.1", "localhost", 1) + "/blah?param=1")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 307, resp.StatusCode)
	assert.Equal(t, "https://localhost/blah?param=1", resp.Header.Get("Location"))
}

func TestSSL_RedirectHost(t *testing.T) {
	tbl := []struct{ host, location string }{
		{host: "example.com", location: "https://example.com/blah?param=1"},
		{host: "example.com:80", location: "https://example.com/blah?param=1"},
		{host: "127.0.0.1:80", location: "https://127.0.0.1/blah?param=1"},
		{host: "[::1]:80", location: "https://[::1]/blah?param=1"},
		{host: "[::1]", location: "https://[::1]/blah?param=1"},
	}

	p := Http{}
	for _, tt := range tbl {
		t.Run(tt.host, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/blah?param=1", http.NoBody)
			req.Host = tt.host
			wr := httptest.NewRecorder()
			p.redirectHandler().ServeHTTP(wr, req)
			assert.Equal(t, http.StatusTemporaryRedirect, wr.Code)
			assert.Equal(t, tt.location, wr.Header().Get("Location"))
		})
	}
}

func TestSSL_RedirectEscapedPath(t *testing.T) {
	tbl := []struct{ target, location string }{
		{target: "/a%3Fb?x=1", location: "https://example.com/a%3Fb?x=1"},
		{target: "/a%23b", location: "https://example.com/a%23b"},
		{target: "/100%25", location: "https://example.com/100%25"},
		{target: "/a%20b/c%2Fd", location: "https://example.com/a%20b/c%2Fd"},
	}

	p := Http{}
	for _, tt := range tbl {
		t.Run(tt.target, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.target, http.NoBody)
			req.Host = "example.com"
			wr := httptest.NewRecorder()
			p.redirectHandler().ServeHTTP(wr, req)
			assert.Equal(t, http.StatusTemporaryRedirect, wr.Code)
			assert.Equal(t, tt.location, wr.Header().Get("Location"))
		})
	}
}

func TestSSL_httpChallengeOnlyRouter(t *testing.T) {
	log.Setup(log.Debug, log.LevelBraces)

	dir, err := os.MkdirTemp("", "acme")
	require.NoError(t, err)
	defer os.RemoveAll(dir)

	var tsURL string
	cas := acmetest.NewACMEServer(t,
		acmetest.ModifyRequest(func(r *http.Request) {
			r.URL.Host = strings.TrimPrefix(tsURL, "http://")
		}),
	)

	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, httpPortStr, err := net.SplitHostPort(httpListener.Addr().String())
	require.NoError(t, err)
	httpPort, err := strconv.Atoi(httpPortStr)
	require.NoError(t, err)
	httpListener.Close()

	p := Http{
		SSLConfig: SSLConfig{
			ACMELocation:  dir,
			FQDNs:         []string{"example.com", "localhost"},
			ACMEDirectory: cas.URL(),
			RedirHTTPPort: httpPort,
		},
	}

	m := p.makeAutocertManager()

	ts := httptest.NewServer(p.httpChallengeOnlyRouter(m))
	defer ts.Close()
	tsURL = ts.URL

	client := http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// non-challenge request should get 404, not redirect
	lh := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	resp, err := client.Get(lh + "/blah?param=1")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSSL_ACME_HTTPChallengeRouter(t *testing.T) {
	log.Setup(log.Debug, log.LevelBraces)

	dir, err := os.MkdirTemp("", "acme")
	require.NoError(t, err)
	log.Printf("[DEBUG] acme dir: %s", dir)
	defer os.RemoveAll(dir)

	var tsURL string
	cas := acmetest.NewACMEServer(t,
		acmetest.ModifyRequest(func(r *http.Request) {
			r.URL.Host = strings.TrimPrefix(tsURL, "http://")
		}),
	)

	// prepare a port for HTTP challenges
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, httpPortStr, err := net.SplitHostPort(httpListener.Addr().String())
	require.NoError(t, err)
	httpPort, err := strconv.Atoi(httpPortStr)
	require.NoError(t, err)
	httpListener.Close() // close it since we only needed it to get a port

	p := Http{
		SSLConfig: SSLConfig{
			ACMELocation:  dir,
			FQDNs:         []string{"example.com", "localhost"},
			ACMEDirectory: cas.URL(),
			RedirHTTPPort: httpPort, // use high-numbered port for ACME HTTP challenge
		},
	}

	m := p.makeAutocertManager()

	ts := httptest.NewServer(p.httpChallengeRouter(m))
	defer ts.Close()

	tsURL = ts.URL
	client := http.Client{
		// prevent http redirect
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	lh := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	// check http to https redirect response
	resp, err := client.Get(lh + "/blah?param=1")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 307, resp.StatusCode)
	assert.Equal(t, "https://localhost/blah?param=1", resp.Header.Get("Location"))

	// acquire new cert from CA and check it with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	certCh := make(chan struct {
		cert *tls.Certificate
		err  error
	})

	go func() {
		cert, err := m.GetCertificate(&tls.ClientHelloInfo{ServerName: "example.com"})
		certCh <- struct {
			cert *tls.Certificate
			err  error
		}{cert, err}
	}()

	// wait for certificate or timeout
	select {
	case <-ctx.Done():
		t.Fatalf("Certificate acquisition timed out: %v", ctx.Err())
	case result := <-certCh:
		require.NoError(t, result.err)
		assert.NotNil(t, result.cert)
	}
}

func TestSSL_ACME_TLSALPNChallenge(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	cas := acmetest.NewACMEServer(t, acmetest.TLSALPNAddr(addr))

	p := Http{
		Address: addr,
		SSLConfig: SSLConfig{
			ACMELocation:  t.TempDir(),
			FQDNs:         []string{"tls-alpn.example.com"},
			ACMEDirectory: cas.URL(),
		},
	}
	server := p.makeHTTPSAutocertServer(addr, http.NotFoundHandler(), p.makeAutocertManager())
	done := make(chan struct{})
	go func() {
		defer close(done)
		assert.ErrorIs(t, server.ServeTLS(ln, "", ""), http.ErrServerClosed)
	}()
	defer func() {
		assert.NoError(t, server.Close())
		<-done
	}()

	for _, protos := range [][]string{{"h2", "http/1.1"}, {"http/1.1"}} {
		t.Run(protos[0], func(t *testing.T) {
			conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", addr,
				&tls.Config{ServerName: "tls-alpn.example.com", NextProtos: protos, InsecureSkipVerify: true})
			require.NoError(t, err)
			defer conn.Close()
			assert.Equal(t, protos[0], conn.ConnectionState().NegotiatedProtocol)
			assert.Equal(t, []string{"tls-alpn.example.com"}, conn.ConnectionState().PeerCertificates[0].DNSNames)
		})
	}
}

func TestSSL_TLSALPNPort(t *testing.T) {
	tests := []struct {
		name, address string
		want          int
	}{
		{"docker default", "0.0.0.0:8443", 8443},
		{"local default", "127.0.0.1:443", 443},
		{"ipv6", "[::]:9443", 9443},
		{"no host", ":8443", 8443},
		{"named port keeps the library default", ":https", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Http{Address: tt.address}
			m, ok := p.makeAutocertManager().(*cmmanager)
			require.True(t, ok)
			assert.Equal(t, tt.want, m.acme.AltTLSALPNPort)
		})
	}
}

func TestSSL_ACME_DNSChallenge(t *testing.T) {
	log.Setup(log.Debug, log.LevelBraces)

	dir, err := os.MkdirTemp("", "acme")
	require.NoError(t, err)
	log.Printf("[DEBUG] acme dir: %s", dir)
	defer os.RemoveAll(dir)

	// use mutex to protect expectedToken from race conditions
	var expectedToken string
	var tokenMutex sync.Mutex

	getToken := func() string {
		tokenMutex.Lock()
		defer tokenMutex.Unlock()
		return expectedToken
	}

	setToken := func(token string) {
		tokenMutex.Lock()
		defer tokenMutex.Unlock()
		expectedToken = token
	}

	cas := acmetest.NewACMEServer(t,
		acmetest.CheckDNS(func(domain string) (exists bool, value string, err error) {
			assert.Equal(t, "example.com", domain)
			return true, getToken(), nil
		}),
	)

	dnsListener, err := net.ListenPacket("udp", ":0")
	require.NoError(t, err)
	dnsPort := strings.TrimPrefix(dnsListener.LocalAddr().String(), "[::]:")

	dnsMock := &dns.Server{
		Addr:       "localhost:" + dnsPort,
		Net:        "udp",
		PacketConn: dnsListener,
		Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
			msg := &dns.Msg{}
			msg.SetReply(r)

			if len(r.Question) == 0 {
				msg.SetRcode(r, dns.RcodeNameError)
				_ = w.WriteMsg(msg)
				return
			}

			switch r.Question[0].Qtype {
			case dns.TypeSOA:
				msg.Answer = []dns.RR{&dns.SOA{
					Hdr: dns.RR_Header{
						Name:   "example.com.",
						Rrtype: dns.TypeSOA,
						Class:  dns.ClassINET,
						Ttl:    0,
					},
					Ns:   "ns1.example.com.",
					Mbox: "hostmaster.example.com.",
				}}
			case dns.TypeTXT:
				assert.Equal(t, "_acme-challenge.example.com.", r.Question[0].Name)
				msg.Answer = []dns.RR{&dns.TXT{
					Hdr: dns.RR_Header{Name: r.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 0},
					Txt: []string{getToken()},
				}}
			default:
				msg.SetRcode(r, dns.RcodeNameError)
			}

			_ = w.WriteMsg(msg)
		}),
	}

	// create a channel to ensure DNS server is ready
	dnsReady := make(chan struct{})

	go func() {
		// signal that the DNS server is ready to accept connections
		close(dnsReady)
		// set a timeout for the DNS server
		dnsErr := dnsMock.ActivateAndServe()
		if dnsErr != nil && !strings.Contains(dnsErr.Error(), "use of closed network connection") {
			t.Logf("DNS server error: %v", err)
		}
	}()

	// wait for DNS server to be ready
	<-dnsReady

	// ensure the server is shut down at the end of the test
	defer dnsMock.Shutdown()

	t.Log("dns server started at", dnsMock.Addr)

	// prepare a port for HTTP challenges
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, httpPortStr, err := net.SplitHostPort(httpListener.Addr().String())
	require.NoError(t, err)
	httpPort, err := strconv.Atoi(httpPortStr)
	require.NoError(t, err)
	httpListener.Close() // close it since we only needed it to get a port

	p := Http{
		SSLConfig: SSLConfig{
			ACMELocation:  dir,
			FQDNs:         []string{"example.com", "localhost"},
			ACMEDirectory: cas.URL(),
			RedirHTTPPort: httpPort, // use high-numbered port for ACME HTTP challenge
			DNSProvider: &dnsProviderMock{
				AppendRecordsFunc: func(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
					assert.Equal(t, "example.com.", zone)
					assert.Len(t, recs, 1)
					rr := recs[0].RR()
					assert.Equal(t, "_acme-challenge", rr.Name)
					assert.Equal(t, "TXT", rr.Type)
					assert.NotEmpty(t, rr.Data)
					setToken(rr.Data)
					return recs, nil
				},
				DeleteRecordsFunc: func(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
					return recs, nil
				},
			},
		},
		dnsResolvers: []string{dnsMock.Addr},
	}

	m := p.makeAutocertManager()

	// create context with timeout to prevent test from hanging
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// use a channel to handle the certificate acquisition with timeout
	certCh := make(chan struct {
		cert *tls.Certificate
		err  error
	})

	go func() {
		cert, err := m.GetCertificate(&tls.ClientHelloInfo{ServerName: "example.com"})
		certCh <- struct {
			cert *tls.Certificate
			err  error
		}{cert, err}
	}()

	// wait for certificate or timeout
	select {
	case <-ctx.Done():
		t.Fatalf("Certificate acquisition timed out: %v", ctx.Err())
	case result := <-certCh:
		require.NoError(t, result.err)
		assert.NotNil(t, result.cert)
	}
}

func TestSSL_DNSPropagationTimeout(t *testing.T) {
	p := Http{
		SSLConfig: SSLConfig{
			DNSProvider:           &dnsProviderMock{},
			DNSPropagationTimeout: 5 * time.Minute,
		},
	}

	m, ok := p.makeAutocertManager().(*cmmanager)
	require.True(t, ok)
	solver, ok := m.acme.DNS01Solver.(*certmagic.DNS01Solver)
	require.True(t, ok)
	assert.Equal(t, 5*time.Minute, solver.PropagationTimeout)
}

func TestSSL_DynamicFQDNs(t *testing.T) {
	// test that autocert manager accepts domains dynamically added to Servers() after startup.
	// this verifies the fix for issue #207: reproxy should update allowed FQDNs dynamically
	// without requiring restart when new services are discovered.

	dir, err := os.MkdirTemp("", "acme")
	require.NoError(t, err)
	defer os.RemoveAll(dir)

	// use a slice that can be modified to simulate dynamic server discovery
	var servers []string
	var serversMu sync.Mutex

	getServers := func() []string {
		serversMu.Lock()
		defer serversMu.Unlock()
		return append([]string{}, servers...) // return a copy
	}

	setServers := func(s []string) {
		serversMu.Lock()
		defer serversMu.Unlock()
		servers = s
	}

	// start with initial server
	setServers([]string{"initial.example.com"})

	matcher := &MatcherMock{
		ServersFunc: getServers,
	}

	// simulate what Run() does: populate FQDNs from Servers() at startup
	p := Http{
		Matcher: matcher,
		SSLConfig: SSLConfig{
			ACMELocation: dir,
			FQDNs:        getServers(), // populated from Servers() at startup, like Run() does
		},
	}

	m := p.makeAutocertManager()

	// verify initial domain is allowed
	err = m.CheckDomain(context.Background(), "initial.example.com")
	require.NoError(t, err, "initial domain should be allowed")

	// add a new domain dynamically (simulating docker container start)
	setServers([]string{"initial.example.com", "new.example.com"})

	// verify new domain is allowed after dynamic update
	// this is the key assertion - currently fails because DecisionFunc uses static map
	err = m.CheckDomain(context.Background(), "new.example.com")
	require.NoError(t, err, "dynamically added domain should be allowed")
}
