package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/reproxy/app/discovery"
	"github.com/umputun/reproxy/app/discovery/provider"
	"github.com/umputun/reproxy/app/mgmt"
)

func Test_healthHandlerDeadlock(t *testing.T) {

	ds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, strings.HasSuffix(r.RequestURI, "/ping"))
		time.Sleep(time.Millisecond * time.Duration(rand.Intn(5)))
		if rand.Intn(10) == 5 {
			w.WriteHeader(400)
		}
	}))

	rules := make([]string, 0, 90)
	for i := 0; i < cap(rules); i++ {
		rules = append(rules, fmt.Sprintf("*,^/api/(.*),localhost/%d/$1,%s/%d/$1/ping", i, ds.URL, i))
	}

	svc := discovery.NewService([]discovery.Provider{
		&provider.Static{Rules: rules}}, time.Millisecond*10)
	go func() {
		_ = svc.Run(t.Context())
	}()
	time.Sleep(20 * time.Millisecond)

	h := Http{Matcher: svc}

	rr := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.healthHandler(rr, &http.Request{})
		done <- struct{}{}
	}()

	select {
	case <-done:
	case <-time.After(time.Millisecond * 100):
		assert.Fail(t, "deadlock")
	}
}

func TestHttp_healthHandler(t *testing.T) {
	port, releasePort := getFreePort(t)
	h := Http{Timeouts: Timeouts{ResponseHeader: 200 * time.Millisecond}, Address: fmt.Sprintf("127.0.0.1:%d", port)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("req: %v", r)
		w.Header().Add("h1", "v1")
		fmt.Fprintf(w, "response %s", r.URL.String())
	}))

	var count int
	var mux sync.Mutex
	ps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.Lock()
		defer mux.Unlock()
		count++
		t.Logf("req: %v", r)
		if r.URL.Path == "/123/ping" {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))

	svc := discovery.NewService([]discovery.Provider{
		&provider.Static{Rules: []string{
			"localhost,^/api/(.*)," + ds.URL + "/123/$1," + ps.URL + "/123/ping",
			"localhost,^/xyz/(.*)," + ds.URL + "/123/$1," + ps.URL + "/xxx/ping",
			"127.0.0.1,^/api/(.*)," + ds.URL + "/567/$1," + ps.URL + "/567/ping",
			"127.0.0.1,^/api/(.*)," + ds.URL + "/567/$1,",
			"127.0.0.1,^/api/(.*),assets:/567/$1," + ps.URL + "/567/ping",
		},
		}}, time.Millisecond*10)

	go func() {
		_ = svc.Run(t.Context())
	}()

	h.Matcher = svc
	h.Metrics = mgmt.NewMetrics(mgmt.MetricsConfig{})
	releasePort()
	go func() {
		_ = h.Run(ctx)
	}()

	require.Eventually(t, func() bool { return len(svc.Mappers()) == 5 }, time.Second, 10*time.Millisecond)

	client := http.Client{}
	var resp *http.Response
	require.Eventually(t, func() bool {
		req, err := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/health", http.NoBody)
		if err != nil {
			return false
		}
		resp, err = client.Do(req)
		return err == nil
	}, time.Second, 10*time.Millisecond, "server failed to start")
	defer resp.Body.Close()
	assert.Equal(t, http.StatusExpectationFailed, resp.StatusCode)

	res := map[string]any{}
	err := json.NewDecoder(resp.Body).Decode(&res)
	require.NoError(t, err)
	assert.Equal(t, "failed", res["status"])
	assert.InDelta(t, 4., res["services"], 0.001)
	assert.InDelta(t, 1., res["passed"], 0.001)
	assert.InDelta(t, 2., res["failed"], 0.001)
	assert.NotContains(t, res, "errors")
	assert.Equal(t, 3, count, "3 pings for non-assets routes")

	resp2, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/health")
	require.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusExpectationFailed, resp2.StatusCode)
	mux.Lock()
	defer mux.Unlock()
	assert.Equal(t, 3, count, "second request within the cache window sends no pings")
}

func TestHttp_healthHandlerSharesProbes(t *testing.T) {
	m := &MatcherMock{
		MappersFunc: func() []discovery.URLMapper { return []discovery.URLMapper{{MatchType: discovery.MTProxy}} },
		CheckHealthFunc: func() map[string]error {
			time.Sleep(50 * time.Millisecond)
			return map[string]error{"http://10.0.0.1/ping": errors.New("dial tcp 10.0.0.1:80: refused")}
		},
	}
	h := Http{Matcher: m}

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			rr := httptest.NewRecorder()
			h.healthHandler(rr, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
			assert.Equal(t, http.StatusExpectationFailed, rr.Code)
			assert.NotContains(t, rr.Body.String(), "10.0.0.1")
		})
	}
	wg.Wait()
	assert.Len(t, m.CheckHealthCalls(), 1)

	h.health.at = time.Now().Add(-healthCacheTTL)
	rr := httptest.NewRecorder()
	h.healthHandler(rr, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
	assert.JSONEq(t, `{"status":"failed","services":1,"failed":1}`, rr.Body.String())
	assert.Len(t, m.CheckHealthCalls(), 2)
}

func TestHttp_pingHandler(t *testing.T) {
	port, releasePort := getFreePort(t)
	h := Http{Timeouts: Timeouts{ResponseHeader: 200 * time.Millisecond}, Address: fmt.Sprintf("127.0.0.1:%d", port)}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	svc := discovery.NewService([]discovery.Provider{
		&provider.Static{Rules: []string{
			"localhost,^/xyz/(.*),/123/$1,/xxx/ping",
		},
		}}, time.Millisecond*10)

	go func() {
		_ = svc.Run(t.Context())
	}()

	h.Matcher = svc
	h.Metrics = mgmt.NewMetrics(mgmt.MetricsConfig{})

	releasePort()
	go func() {
		_ = h.Run(ctx)
	}()
	time.Sleep(20 * time.Millisecond)

	client := http.Client{}
	req, err := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/ping", http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, "pong", string(b))
}

func TestHttp_pingForwardHealthChecks(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success": true}`))
	}))
	defer backend.Close()

	port, releasePort := getFreePort(t)

	h := Http{Timeouts: Timeouts{ResponseHeader: 200 * time.Millisecond}, Address: fmt.Sprintf("127.0.0.1:%d", port)}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	svc := discovery.NewService([]discovery.Provider{
		&provider.Static{Rules: []string{
			fmt.Sprintf("fhc.example.com,^/(.*),%s/$1,,true", backend.URL),
			"normal.example.com,^/(.*),http://127.0.0.1:9999/$1,",
		}},
	}, time.Millisecond*10)

	go func() {
		_ = svc.Run(ctx)
	}()
	time.Sleep(20 * time.Millisecond)

	h.Matcher = svc
	h.Metrics = mgmt.NewMetrics(mgmt.MetricsConfig{})

	releasePort()
	go func() {
		_ = h.Run(ctx)
	}()

	client := http.Client{}

	t.Run("ping forwarded to backend when forward-health-checks enabled", func(t *testing.T) {
		var resp *http.Response
		require.Eventually(t, func() bool {
			req, e := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/ping", port), http.NoBody)
			if e != nil {
				return false
			}
			req.Host = "fhc.example.com"
			resp, e = client.Do(req)
			return e == nil
		}, time.Second, 10*time.Millisecond, "server failed to start")
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		b, e := io.ReadAll(resp.Body)
		require.NoError(t, e)
		assert.Equal(t, `{"success": true}`, string(b))
	})

	t.Run("health forwarded to backend when forward-health-checks enabled", func(t *testing.T) {
		req, e := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/health", port), http.NoBody)
		require.NoError(t, e)
		req.Host = "fhc.example.com"
		resp, e := client.Do(req)
		require.NoError(t, e)
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		require.NoError(t, e)
		assert.Equal(t, `{"success": true}`, string(b))
	})

	t.Run("ping returns pong for host without forward-health-checks", func(t *testing.T) {
		req, e := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/ping", port), http.NoBody)
		require.NoError(t, e)
		req.Host = "normal.example.com"
		resp, e := client.Do(req)
		require.NoError(t, e)
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		require.NoError(t, e)
		assert.Equal(t, "pong", string(b))
	})

	t.Run("ping returns pong for unmatched host", func(t *testing.T) {
		req, e := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/ping", port), http.NoBody)
		require.NoError(t, e)
		req.Host = "unknown.example.com"
		resp, e := client.Do(req)
		require.NoError(t, e)
		defer resp.Body.Close()
		b, e := io.ReadAll(resp.Body)
		require.NoError(t, e)
		assert.Equal(t, "pong", string(b))
	})
}

func TestHttp_shouldForwardHealthChecksEncodedPath(t *testing.T) {
	tbl := []struct{ target, route string }{
		{target: "/ping", route: "/ping"},
		{target: "/%70ing", route: "/ping"},
		{target: "/%68ealth", route: "/health"},
	}
	for _, tt := range tbl {
		t.Run(tt.target, func(t *testing.T) {
			h := Http{Matcher: &MatcherMock{MatchFunc: func(_, src string) discovery.Matches {
				if src != tt.route {
					return discovery.Matches{}
				}
				return discovery.Matches{Routes: []discovery.MatchedRoute{{Mapper: discovery.URLMapper{ForwardHealthChecks: true}}}}
			}}}
			assert.True(t, h.shouldForwardHealthChecks(httptest.NewRequest(http.MethodGet, tt.target, http.NoBody)))
		})
	}
}
