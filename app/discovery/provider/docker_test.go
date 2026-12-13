package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/reproxy/app/discovery"
)

func TestDocker_List(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "c0", State: "running", IP: "127.0.0.2", Ports: []int{12348},
					Labels: map[string]string{"reproxy.route": "^/a/(.*)", "reproxy.dest": "/a/$1",
						"reproxy.server": "example.com", "reproxy.ping": "/ping"},
				},
				{
					Name: "c1", State: "running", IP: "127.0.0.2", Ports: []int{12345},
					Labels: map[string]string{"reproxy.route": "^/api/123/(.*)", "reproxy.dest": "/blah/$1",
						"reproxy.server": "example.com", "reproxy.ping": "/ping", "reproxy.remote": "192.168.1.0/24, 127.0.0.1"},
				},
				{
					Name: "c1", State: "running", IP: "127.0.0.21", Ports: []int{12345},
					Labels: map[string]string{"reproxy.route": "^/api/90/(.*)", "reproxy.dest": "http://example.com/blah/$1",
						"reproxy.server": "example.com", "reproxy.ping": "https://example.com//ping"},
				},
				{
					Name: "c2", State: "running", IP: "127.0.0.3", Ports: []int{12346},
					Labels: map[string]string{"reproxy.enabled": "y"},
				},
				{
					Name: "c3", State: "stopped",
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.2", Ports: []int{12345}, // not enabled
				},
				{
					Name: "c5", State: "running", IP: "127.0.0.122", Ports: []int{2345}, // not enabled
					Labels: map[string]string{"reproxy.enabled": "false"},
				},
				{
					Name: "c6", State: "running", IP: "127.0.0.6", Ports: []int{8080},
					Labels: map[string]string{"reproxy.route": "^/secure/(.*)", "reproxy.dest": "/$1",
						"reproxy.server": "secure.example.com", "reproxy.auth": "user1:$2y$05$hash1, user2:$2y$05$hash2"},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 5)

	assert.Equal(t, "^/api/123/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12345/blah/$1", res[0].Dst)
	assert.Equal(t, "example.com", res[0].Server)
	assert.Equal(t, "http://127.0.0.2:12345/ping", res[0].PingURL)
	assert.Equal(t, []string{"192.168.1.0/24", "127.0.0.1"}, res[0].OnlyFromIPs)
	assert.Equal(t, []string{}, res[0].AuthUsers)

	assert.Equal(t, "^/api/90/(.*)", res[1].SrcMatch.String())
	assert.Equal(t, "http://example.com/blah/$1", res[1].Dst)
	assert.Equal(t, "https://example.com//ping", res[1].PingURL)
	assert.Equal(t, "example.com", res[1].Server)
	assert.Equal(t, []string{}, res[1].OnlyFromIPs)
	assert.Equal(t, []string{}, res[1].AuthUsers)

	assert.Equal(t, "^/secure/(.*)", res[2].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.6:8080/$1", res[2].Dst)
	assert.Equal(t, "secure.example.com", res[2].Server)
	assert.Equal(t, []string{"user1:$2y$05$hash1", "user2:$2y$05$hash2"}, res[2].AuthUsers)

	assert.Equal(t, "^/c2/(.*)", res[3].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:12346/$1", res[3].Dst)
	assert.Equal(t, "http://127.0.0.3:12346/ping", res[3].PingURL)
	assert.Equal(t, "*", res[3].Server)
	assert.Equal(t, []string{}, res[3].OnlyFromIPs)
	assert.Equal(t, []string{}, res[3].AuthUsers)

	assert.Equal(t, "^/a/(.*)", res[4].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12348/a/$1", res[4].Dst)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[4].PingURL)
	assert.Equal(t, "example.com", res[4].Server)
	assert.Equal(t, []string{}, res[4].OnlyFromIPs)
	assert.Equal(t, []string{}, res[4].AuthUsers)
}

func TestDocker_ListMulti(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "c0", State: "running", IP: "127.0.0.2", Ports: []int{12348},
					Labels: map[string]string{"reproxy.route": "^/a/(.*)", "reproxy.dest": "/a/$1",
						"reproxy.server": "example.com", "reproxy.ping": "/ping"},
				},
				{
					Name: "c1", State: "running", IP: "127.0.0.2", Ports: []int{12345},
					Labels: map[string]string{"reproxy.route": "^/api/123/(.*)", "reproxy.dest": "/blah/$1",
						"reproxy.server": "example.com", "reproxy.ping": "/ping"},
				},
				{
					Name: "c2", State: "running", IP: "127.0.0.3", Ports: []int{12346},
					Labels: map[string]string{"reproxy.enabled": "y"},
				},
				{
					Name: "c2m", State: "running", IP: "127.0.0.3", Ports: []int{7890, 56789},
					Labels: map[string]string{
						"reproxy.enabled": "y",
						"reproxy.1.route": "/api/1/(.*)",
						"reproxy.1.dest":  "/blah/1/$1",
					},
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.12", Ports: []int{12345},
					Labels: map[string]string{"reproxy.port": "12345"},
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.12", Ports: []int{12345},
					Labels: map[string]string{"reproxy.port": "12xx345"}, // bad port
				},
				{
					Name: "c23", State: "running", IP: "127.0.0.3", Ports: []int{12346},
					Labels: map[string]string{"reproxy.enabled": "y", "reproxy.route": "^/api/123/(.***)"}, // bad regex
				},
				{
					Name: "c3", State: "stopped",
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.2", Ports: []int{12345}, // not enabled
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.2", Ports: []int{12345}, // not enabled, port mismatch
					Labels: map[string]string{"reproxy.port": "9999"},
				},
				{
					Name: "c5", State: "running", IP: "127.0.0.122", Ports: []int{2345}, // not enabled
					Labels: map[string]string{"reproxy.enabled": "false"},
				},
				{
					Name: "c6", State: "running", IP: "127.0.0.3", Ports: []int{12346},
					Labels: map[string]string{"reproxy.enabled": "y", "reproxy.keep-host": "y", "reproxy.route": "^/ky/"},
				},
				{
					Name: "c7", State: "running", IP: "127.0.0.3", Ports: []int{12346},
					Labels: map[string]string{"reproxy.enabled": "y", "reproxy.keep-host": "n", "reproxy.route": "^/kn/"},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 8)

	assert.Equal(t, "^/api/123/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12345/blah/$1", res[0].Dst)
	assert.Equal(t, "example.com", res[0].Server)
	assert.Equal(t, "http://127.0.0.2:12345/ping", res[0].PingURL)
	assert.Nil(t, res[0].KeepHost)

	assert.Equal(t, "/api/1/(.*)", res[1].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:7890/blah/1/$1", res[1].Dst)
	assert.Equal(t, "http://127.0.0.3:7890/ping", res[1].PingURL)
	assert.Equal(t, "*", res[1].Server)

	assert.Equal(t, "^/c2m/(.*)", res[2].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:7890/$1", res[2].Dst)
	assert.Equal(t, "http://127.0.0.3:7890/ping", res[2].PingURL)
	assert.Equal(t, "*", res[2].Server)

	assert.Equal(t, "^/c2/(.*)", res[3].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:12346/$1", res[3].Dst)
	assert.Equal(t, "http://127.0.0.3:12346/ping", res[3].PingURL)
	assert.Equal(t, "*", res[3].Server)

	assert.Equal(t, "^/c4/(.*)", res[4].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.12:12345/$1", res[4].Dst)
	assert.Equal(t, "http://127.0.0.12:12345/ping", res[4].PingURL)
	assert.Equal(t, "*", res[4].Server)

	assert.Equal(t, "^/a/(.*)", res[5].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12348/a/$1", res[5].Dst)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[5].PingURL)
	assert.Equal(t, "example.com", res[5].Server)

	assert.Equal(t, "^/ky/", res[6].SrcMatch.String())
	assert.True(t, *res[6].KeepHost)

	assert.Equal(t, "^/kn/", res[7].SrcMatch.String())
	assert.False(t, *res[7].KeepHost)

	for i := range 8 {
		assert.False(t, res[i].ForwardHealthChecks, "route %d should not have forward-health-checks", i)
	}
}

func TestDocker_ListForwardHealthChecks(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "abs", State: "running", IP: "127.0.0.10", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":                "abs.example.com",
						"reproxy.route":                 "^/(.*)",
						"reproxy.dest":                  "/$1",
						"reproxy.forward-health-checks": "yes",
					},
				},
				{
					Name: "normal", State: "running", IP: "127.0.0.11", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server": "normal.example.com",
						"reproxy.route":  "^/(.*)",
						"reproxy.dest":   "/$1",
					},
				},
				{
					Name: "multi", State: "running", IP: "127.0.0.12", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.0.route":                 "^/api/(.*)",
						"reproxy.0.dest":                  "/api/$1",
						"reproxy.1.route":                 "^/web/(.*)",
						"reproxy.1.dest":                  "/web/$1",
						"reproxy.1.forward-health-checks": "true",
					},
				},
				{
					Name: "explicit-false", State: "running", IP: "127.0.0.13", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":                "falsy.example.com",
						"reproxy.route":                 "^/(.*)",
						"reproxy.dest":                  "/$1",
						"reproxy.forward-health-checks": "false",
					},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 5)

	fhcByServer := map[string]bool{}
	for _, r := range res {
		fhcByServer[r.Server] = r.ForwardHealthChecks
	}
	assert.True(t, fhcByServer["abs.example.com"], "abs.example.com should have forward-health-checks")
	assert.False(t, fhcByServer["normal.example.com"], "normal.example.com should not have forward-health-checks")
	assert.False(t, fhcByServer["falsy.example.com"], "falsy.example.com with forward-health-checks=false should not have forward-health-checks")

	fhcByRoute := map[string]bool{}
	for _, r := range res {
		fhcByRoute[r.SrcMatch.String()] = r.ForwardHealthChecks
	}
	assert.False(t, fhcByRoute["^/api/(.*)"], "multi route 0 should not have forward-health-checks")
	assert.True(t, fhcByRoute["^/web/(.*)"], "multi route 1 should have forward-health-checks")
}

func TestDocker_ListTimeoutThrottle(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "with-timeout", State: "running", IP: "127.0.0.20", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":  "tmo.example.com",
						"reproxy.route":   "^/(.*)",
						"reproxy.dest":    "/$1",
						"reproxy.timeout": "5m",
					},
				},
				{
					Name: "with-throttle", State: "running", IP: "127.0.0.21", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":   "thr.example.com",
						"reproxy.route":    "^/(.*)",
						"reproxy.dest":     "/$1",
						"reproxy.throttle": "10",
					},
				},
				{
					Name: "with-both", State: "running", IP: "127.0.0.22", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":   "both.example.com",
						"reproxy.route":    "^/(.*)",
						"reproxy.dest":     "/$1",
						"reproxy.timeout":  "30s",
						"reproxy.throttle": "5",
					},
				},
				{
					Name: "bad-timeout", State: "running", IP: "127.0.0.23", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":  "bad-tmo.example.com",
						"reproxy.route":   "^/(.*)",
						"reproxy.dest":    "/$1",
						"reproxy.timeout": "not-a-duration",
					},
				},
				{
					Name: "bad-throttle", State: "running", IP: "127.0.0.24", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":   "bad-thr.example.com",
						"reproxy.route":    "^/(.*)",
						"reproxy.dest":     "/$1",
						"reproxy.throttle": "abc",
					},
				},
				{
					Name: "negative-timeout", State: "running", IP: "127.0.0.25", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":  "neg-tmo.example.com",
						"reproxy.route":   "^/(.*)",
						"reproxy.dest":    "/$1",
						"reproxy.timeout": "-5s",
					},
				},
				{
					Name: "negative-throttle", State: "running", IP: "127.0.0.26", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server":   "neg-thr.example.com",
						"reproxy.route":    "^/(.*)",
						"reproxy.dest":     "/$1",
						"reproxy.throttle": "-1",
					},
				},
				{
					Name: "no-labels", State: "running", IP: "127.0.0.27", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.server": "plain.example.com",
						"reproxy.route":  "^/(.*)",
						"reproxy.dest":   "/$1",
					},
				},
				{
					Name: "multi-route", State: "running", IP: "127.0.0.28", Ports: []int{8080},
					Labels: map[string]string{
						"reproxy.0.route":    "^/api/(.*)",
						"reproxy.0.dest":     "/api/$1",
						"reproxy.1.route":    "^/web/(.*)",
						"reproxy.1.dest":     "/web/$1",
						"reproxy.1.timeout":  "1m",
						"reproxy.1.throttle": "20",
					},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)

	timeoutByServer := map[string]time.Duration{}
	throttleByServer := map[string]int{}
	for _, r := range res {
		timeoutByServer[r.Server] = r.Timeout
		throttleByServer[r.Server] = r.Throttle
	}

	assert.Equal(t, 5*time.Minute, timeoutByServer["tmo.example.com"], "timeout label parsed")
	assert.Equal(t, 0, throttleByServer["tmo.example.com"], "no throttle label means zero")

	assert.Equal(t, time.Duration(0), timeoutByServer["thr.example.com"], "no timeout label means zero")
	assert.Equal(t, 10, throttleByServer["thr.example.com"], "throttle label parsed")

	assert.Equal(t, 30*time.Second, timeoutByServer["both.example.com"], "both timeout and throttle parse")
	assert.Equal(t, 5, throttleByServer["both.example.com"], "both timeout and throttle parse")

	assert.Equal(t, time.Duration(0), timeoutByServer["bad-tmo.example.com"], "invalid timeout falls back to zero")
	assert.Equal(t, time.Duration(0), timeoutByServer["neg-tmo.example.com"], "negative timeout falls back to zero")

	assert.Equal(t, 0, throttleByServer["bad-thr.example.com"], "invalid throttle falls back to zero")
	assert.Equal(t, 0, throttleByServer["neg-thr.example.com"], "negative throttle falls back to zero")

	assert.Equal(t, time.Duration(0), timeoutByServer["plain.example.com"], "no labels means zero timeout")
	assert.Equal(t, 0, throttleByServer["plain.example.com"], "no labels means zero throttle")

	timeoutByRoute := map[string]time.Duration{}
	throttleByRoute := map[string]int{}
	for _, r := range res {
		timeoutByRoute[r.SrcMatch.String()] = r.Timeout
		throttleByRoute[r.SrcMatch.String()] = r.Throttle
	}
	assert.Equal(t, time.Duration(0), timeoutByRoute["^/api/(.*)"], "multi-route 0 has no timeout")
	assert.Equal(t, 0, throttleByRoute["^/api/(.*)"], "multi-route 0 has no throttle")
	assert.Equal(t, time.Minute, timeoutByRoute["^/web/(.*)"], "multi-route 1 timeout parsed")
	assert.Equal(t, 20, throttleByRoute["^/web/(.*)"], "multi-route 1 throttle parsed")
}

func TestDocker_getTimeoutValue(t *testing.T) {
	d := Docker{}
	tbl := []struct {
		name   string
		labels map[string]string
		n      int
		want   time.Duration
	}{
		{"missing", map[string]string{}, 0, 0},
		{"empty value", map[string]string{"reproxy.timeout": ""}, 0, 0},
		{"valid 5m", map[string]string{"reproxy.timeout": "5m"}, 0, 5 * time.Minute},
		{"valid 100ms", map[string]string{"reproxy.timeout": "100ms"}, 0, 100 * time.Millisecond},
		{"invalid", map[string]string{"reproxy.timeout": "abc"}, 0, 0},
		{"negative", map[string]string{"reproxy.timeout": "-1s"}, 0, 0},
		{"numbered route 1", map[string]string{"reproxy.1.timeout": "2s"}, 1, 2 * time.Second},
		{"numbered route 0 explicit", map[string]string{"reproxy.0.timeout": "3s"}, 0, 3 * time.Second},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, d.getTimeoutValue(tt.labels, tt.n))
		})
	}
}

func TestDocker_getThrottleValue(t *testing.T) {
	d := Docker{}
	tbl := []struct {
		name   string
		labels map[string]string
		n      int
		want   int
	}{
		{"missing", map[string]string{}, 0, 0},
		{"empty value", map[string]string{"reproxy.throttle": ""}, 0, 0},
		{"valid 10", map[string]string{"reproxy.throttle": "10"}, 0, 10},
		{"invalid", map[string]string{"reproxy.throttle": "abc"}, 0, 0},
		{"negative", map[string]string{"reproxy.throttle": "-1"}, 0, 0},
		{"numbered route 1", map[string]string{"reproxy.1.throttle": "5"}, 1, 5},
		{"numbered route 0 explicit", map[string]string{"reproxy.0.throttle": "7"}, 0, 7},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, d.getThrottleValue(tt.labels, tt.n))
		})
	}
}

func TestDocker_ListMultiFallBack(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "c0", State: "running", IP: "127.0.0.2", Ports: []int{12348},
					Labels: map[string]string{
						"reproxy.server": "example.com", "reproxy.route": "^/a/(.*)", "reproxy.dest": "/a/$1",
						"reproxy.ping": "/ping", "reproxy.assets": "/web:/var/www",

						"reproxy.1.route": "^/a/1/(.*)", "reproxy.1.dest": "/a/1/$1", "reproxy.1.ping": "/ping",

						"reproxy.2.server": "m2.example.com", "reproxy.2.route": "^/a/2/(.*)",
						"reproxy.2.dest": "/a/2/$1", "reproxy.2.assets": "/web2:/var/www2",

						"reproxy.3.server": "feedmaster.umputun.com",
						"reproxy.3.route":  "^/feed/echo-msk/source/(.*)",
						"reproxy.3.dest":   "https://master.feed-master.com/feed/echo-msk/source/@1",
					},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 6, "4 proxy, 2 assets")

	assert.Equal(t, "^/feed/echo-msk/source/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "https://master.feed-master.com/feed/echo-msk/source/@1", res[0].Dst)
	assert.Equal(t, "feedmaster.umputun.com", res[0].Server)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[0].PingURL)

	assert.Equal(t, "^/a/1/(.*)", res[1].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12348/a/1/$1", res[1].Dst)
	assert.Equal(t, "example.com", res[1].Server)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[1].PingURL)

	assert.Equal(t, "^/a/2/(.*)", res[2].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12348/a/2/$1", res[2].Dst)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[2].PingURL)
	assert.Equal(t, "m2.example.com", res[2].Server)

	assert.Equal(t, "^/a/2/(.*)", res[3].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12348/a/2/$1", res[3].Dst)
	assert.Equal(t, "http://127.0.0.2:12348/ping", res[3].PingURL)
	assert.Equal(t, "m2.example.com", res[3].Server)
	assert.Equal(t, "/web2", res[3].AssetsWebRoot)
	assert.Equal(t, "/var/www2", res[3].AssetsLocation)
}

func TestDocker_ListAssetsSPA(t *testing.T) {
	spaLabels := map[string]string{"on": "true", "yes": "yes", "bare": "", "off": "false", "no": "no", "zero": "0",
		"n": "n", "spaced": " No ", "upper": "FALSE", "absent": ""}
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			res := make([]containerInfo, 0, len(spaLabels))
			for name, v := range spaLabels {
				labels := map[string]string{"reproxy.server": name + ".example.com", "reproxy.assets": "/web:/var/www"}
				if name != "absent" {
					labels["reproxy.spa"] = v
				}
				res = append(res, containerInfo{Name: name, State: "running", IP: "127.0.0.2", Ports: []int{8080}, Labels: labels})
			}
			return res, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, len(spaLabels))

	spaByServer := map[string]bool{}
	for _, r := range res {
		assert.Equal(t, discovery.MTStatic, r.MatchType, r.Server)
		spaByServer[r.Server] = r.AssetsSPA
	}
	assert.True(t, spaByServer["on.example.com"], "reproxy.spa=true should turn spa on")
	assert.True(t, spaByServer["yes.example.com"], "reproxy.spa=yes should turn spa on")
	assert.True(t, spaByServer["bare.example.com"], "a bare reproxy.spa label should turn spa on")
	assert.False(t, spaByServer["off.example.com"], "reproxy.spa=false should leave spa off")
	assert.False(t, spaByServer["no.example.com"], "reproxy.spa=no should leave spa off")
	assert.False(t, spaByServer["zero.example.com"], "reproxy.spa=0 should leave spa off")
	assert.False(t, spaByServer["n.example.com"], "reproxy.spa=n should leave spa off")
	assert.False(t, spaByServer["spaced.example.com"], "reproxy.spa=' No ' should leave spa off")
	assert.False(t, spaByServer["upper.example.com"], "reproxy.spa=FALSE should leave spa off")
	assert.False(t, spaByServer["absent.example.com"], "no reproxy.spa label should leave spa off")
}

func TestDocker_ListNumberedEnabled(t *testing.T) {
	tbl := []struct {
		name    string
		autoAPI bool
		labels  map[string]string
		want    []string
	}{
		{name: "numbered true", labels: map[string]string{"reproxy.1.enabled": "true"}, want: []string{"^/c1/(.*)"}},
		{name: "numbered false alone", labels: map[string]string{"reproxy.1.enabled": "false"}, want: []string{}},
		{name: "numbered zero with route", labels: map[string]string{"reproxy.1.enabled": "0", "reproxy.1.route": "^/one/(.*)"},
			want: []string{}},
		{name: "numbered false with enabled sibling", labels: map[string]string{
			"reproxy.1.enabled": "false", "reproxy.1.route": "^/one/(.*)", "reproxy.1.server": "one.example.com",
			"reproxy.2.enabled": "true", "reproxy.2.route": "^/two/(.*)", "reproxy.2.server": "two.example.com"},
			want: []string{"^/two/(.*)"}},
		{name: "route zero disabled under auto api", autoAPI: true,
			labels: map[string]string{"reproxy.0.enabled": "NO", "reproxy.1.route": "^/one/(.*)"}, want: []string{"^/one/(.*)"}},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			dclient := &DockerClientMock{
				ListContainersFunc: func() ([]containerInfo, error) {
					return []containerInfo{{Name: "c1", State: "running", IP: "127.0.0.2", Ports: []int{8080}, Labels: tt.labels}}, nil
				},
			}
			d := Docker{DockerClient: dclient, AutoAPI: tt.autoAPI}
			res, err := d.List()
			require.NoError(t, err)
			routes := []string{}
			for _, r := range res {
				routes = append(routes, r.SrcMatch.String())
			}
			assert.ElementsMatch(t, tt.want, routes)
		})
	}
}

func TestDocker_ListWithAutoAPI(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "c1", State: "running", IP: "127.0.0.2", Ports: []int{1345, 12345},
					Labels: map[string]string{"reproxy.route": "^/api/123/(.*)", "reproxy.dest": "/blah/$1",
						"reproxy.port": "12345", "reproxy.server": "example.com, example2.com", "reproxy.ping": "/ping"},
				},
				{
					Name: "c2", State: "running", IP: "127.0.0.3", Ports: []int{12346},
				},
				{
					Name: "c3", State: "stopped",
				},
				{
					Name: "c4", State: "running", IP: "127.0.0.122", Ports: []int{2345},
					Labels: map[string]string{"reproxy.enabled": "false"},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient, AutoAPI: true, APIPrefix: "/api"}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 3)

	assert.Equal(t, "^/api/123/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12345/blah/$1", res[0].Dst)
	assert.Equal(t, "example.com", res[0].Server)
	assert.Equal(t, "http://127.0.0.2:12345/ping", res[0].PingURL)

	assert.Equal(t, "^/api/123/(.*)", res[1].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.2:12345/blah/$1", res[1].Dst)
	assert.Equal(t, "example2.com", res[1].Server)
	assert.Equal(t, "http://127.0.0.2:12345/ping", res[1].PingURL)

	assert.Equal(t, "^/api/c2/(.*)", res[2].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:12346/$1", res[2].Dst)
	assert.Equal(t, "http://127.0.0.3:12346/ping", res[2].PingURL)
	assert.Equal(t, "*", res[2].Server)
}

func TestDocker_ListPriority(t *testing.T) {
	dclient := &DockerClientMock{
		ListContainersFunc: func() ([]containerInfo, error) {
			return []containerInfo{
				{
					Name: "c0", State: "running", IP: "127.0.0.2", Ports: []int{12348},
					Labels: map[string]string{"reproxy.route": "^/whoami/(.*)", "reproxy.dest": "/$1",
						"reproxy.server": "example.com", "reproxy.ping": "/ping", "reproxy.assets": "/:/assets/static1"},
				},
			}, nil
		},
	}

	d := Docker{DockerClient: dclient}
	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 2)
	assert.Equal(t, discovery.MTProxy, res[0].MatchType)
	assert.Equal(t, discovery.MTStatic, res[1].MatchType)
}

func TestDocker_ListKeepsSameRouteOrder(t *testing.T) {
	routes := []string{"^/svc/(.*)", "^/svc/(.*)", "^/r0/(.*)", "^/svc/(.*)"}
	for i := 1; i < 10; i++ {
		routes = append(routes, fmt.Sprintf("^/r%d/(.*)", i))
	}

	containers := make([]containerInfo, 0, len(routes))
	for i, r := range routes {
		containers = append(containers, containerInfo{Name: fmt.Sprintf("c%d", i), State: "running",
			IP: fmt.Sprintf("127.0.0.%d", i+1), Ports: []int{8080}, Labels: map[string]string{"reproxy.route": r}})
	}
	d := Docker{DockerClient: &DockerClientMock{ListContainersFunc: func() ([]containerInfo, error) { return containers, nil }}}

	res, err := d.List()
	require.NoError(t, err)
	require.Len(t, res, 13)

	dsts := []string{}
	for _, m := range res {
		if m.SrcMatch.String() == "^/svc/(.*)" {
			dsts = append(dsts, m.Dst)
		}
	}
	assert.Equal(t, []string{"http://127.0.0.1:8080/$1", "http://127.0.0.2:8080/$1", "http://127.0.0.4:8080/$1"}, dsts)
}

func TestDocker_events_canceled(t *testing.T) {
	d := Docker{
		DockerClient: &DockerClientMock{
			ListContainersFunc: func() ([]containerInfo, error) {
				return []containerInfo{{ID: "1", Name: "1", State: "running", IP: "127.0.0.1", Ports: []int{12345}}}, nil
			},
		},
		RefreshInterval: time.Hour,
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // canceled before the send, unbuffered channel has no reader

	events := make(chan discovery.ProviderID) // unbuffered, would block forever without ctx guard
	done := make(chan error, 1)
	go func() { done <- d.events(ctx, events) }()

	select {
	case err := <-done:
		require.Error(t, err) // returns context.Canceled, not blocked on the send
	case <-time.After(time.Second):
		t.Fatal("events blocked on send despite canceled context")
	}
}

func TestDocker_refresh(t *testing.T) {
	containers := make(chan []containerInfo)

	d := Docker{
		DockerClient: &DockerClientMock{
			ListContainersFunc: func() ([]containerInfo, error) {
				return <-containers, nil
			},
		},
		RefreshInterval: time.Nanosecond,
	}

	events := make(chan discovery.ProviderID)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	stub := func(id string) containerInfo {
		return containerInfo{ID: id, Name: id, State: "running", IP: "127.0.0." + id, Ports: []int{12345}}
	}

	recv := func() {
		select {
		case <-events:
			return
		case <-time.After(time.Second):
			t.Fatal("No refresh notification was received after 1s")
		}
	}

	go func() {
		if err := d.events(ctx, events); !errors.Is(err, context.Canceled) {
			log.Fatal(err)
		}
	}()

	// start some
	containers <- []containerInfo{stub("1"), stub("2")}
	recv()

	// nothing changed
	containers <- []containerInfo{stub("1"), stub("2")}
	time.Sleep(time.Millisecond)
	assert.Empty(t, events, "unexpected refresh notification")

	// stopped
	containers <- []containerInfo{stub("1")}
	recv()

	// one changed
	containers <- []containerInfo{
		{ID: "1", Name: "1", State: "running", IP: "127.42.42.42", Ports: []int{12345}},
	}
	recv()

	time.Sleep(time.Millisecond)
	assert.Empty(t, events, "unexpect refresh notification from events channel")
}

func TestDocker_routesAfterListError(t *testing.T) {
	containers := []containerInfo{
		{ID: "1", Name: "c1", State: "running", IP: "127.0.0.1", Ports: []int{8080}},
		{ID: "2", Name: "c2", State: "running", IP: "127.0.0.2", Ports: []int{8080}},
	}

	tbl := []struct {
		name         string
		running      func(at time.Duration) int // number of running containers
		down         func(at time.Duration) bool
		otherEventAt time.Duration // another provider asks for a reload, 0 for never
		lostAt       time.Duration // the docker routes are gone by this time
		backAt       time.Duration // and are back by this time
		reloads      int           // in the first two minutes
	}{
		{
			name: "reload after a container change",
			running: func(at time.Duration) int {
				if at < 5*time.Second {
					return 1
				}
				return 2
			},
			down:   func(at time.Duration) bool { return at > 10*time.Second && at < 15*time.Second },
			lostAt: 12 * time.Second, backAt: 22 * time.Second, reloads: 3, // start, change, retry
		},
		{
			name:         "reload by another provider, docker down for several polls",
			running:      func(time.Duration) int { return 2 },
			down:         func(at time.Duration) bool { return at > 3*time.Second && at < 55*time.Second },
			otherEventAt: 4 * time.Second,
			lostAt:       6 * time.Second, backAt: 62 * time.Second, reloads: 3, // start, other provider, retry
		},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				d := Docker{
					DockerClient: &DockerClientMock{
						ListContainersFunc: func() ([]containerInfo, error) {
							at := time.Since(start)
							if tt.down(at) {
								return nil, errors.New("docker unavailable")
							}
							return containers[:tt.running(at)], nil
						},
					},
					AutoAPI:         true,
					RefreshInterval: 10 * time.Second,
				}
				otherEvents := make(chan discovery.ProviderID)
				other := &discovery.ProviderMock{
					EventsFunc: func(context.Context) <-chan discovery.ProviderID { return otherEvents },
					ListFunc:   func() ([]discovery.URLMapper, error) { return nil, nil },
				}

				ctx, cancel := context.WithCancel(context.Background())
				svc := discovery.NewService([]discovery.Provider{&d, other}, time.Second)
				done := make(chan error, 1)
				go func() { done <- svc.Run(ctx) }()
				defer func() {
					cancel()
					require.ErrorIs(t, <-done, context.Canceled)
				}()
				sleepUntil := func(at time.Duration) { time.Sleep(at - time.Since(start)) }

				sleepUntil(2 * time.Second)
				assert.Len(t, svc.Mappers(), tt.running(0), "routes at start")

				if tt.otherEventAt > 0 {
					sleepUntil(tt.otherEventAt)
					otherEvents <- discovery.PIFile
				}
				sleepUntil(tt.lostAt)
				assert.Empty(t, svc.Mappers(), "the reload could not list the containers")

				sleepUntil(tt.backAt)
				assert.Len(t, svc.Mappers(), 2, "routes are back after docker recovers")

				sleepUntil(2 * time.Minute)
				assert.Len(t, other.ListCalls(), tt.reloads, "one retry, no reload loop")
			})
		})
	}
}

func TestDockerClient(t *testing.T) {
	t.Run("without v prefix", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, `/v1.44/containers/json`, r.URL.Path)
			resp, err := os.ReadFile("testdata/containers.json")
			assert.NoError(t, err)
			w.Write(resp)
		}))
		defer srv.Close()
		addr := fmt.Sprintf("tcp://%s", strings.TrimPrefix(srv.URL, "http://"))

		client := NewDockerClient(addr, "bridge", "1.44")
		c, err := client.ListContainers()
		require.NoError(t, err, "unexpected error while listing containers")

		assert.Len(t, c, 2)
		assert.NotEmpty(t, c[0].ID)
		assert.Equal(t, "nginx", c[0].Name)
		assert.Equal(t, "running", c[0].State)
		assert.Equal(t, "172.17.0.3", c[0].IP)
		assert.Equal(t, "y", c[0].Labels["reproxy.enabled"])
		assert.Equal(t, []int{80}, c[0].Ports)
		assert.Equal(t, time.Unix(1618417435, 0), c[0].TS)
		assert.Empty(t, c[1].IP)
	})

	t.Run("with v prefix", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, `/v1.24/containers/json`, r.URL.Path) // should not become vv1.24
			resp, err := os.ReadFile("testdata/containers.json")
			assert.NoError(t, err)
			w.Write(resp)
		}))
		defer srv.Close()
		addr := fmt.Sprintf("tcp://%s", strings.TrimPrefix(srv.URL, "http://"))

		client := NewDockerClient(addr, "bridge", "v1.24")
		_, err := client.ListContainers()
		require.NoError(t, err)
	})
}

func TestDockerClient_error(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message": "bruh"}`, http.StatusInternalServerError)
	}))

	defer srv.Close()
	addr := fmt.Sprintf("tcp://%s", strings.TrimPrefix(srv.URL, "http://"))

	client := NewDockerClient(addr, "bridge", "1.44")
	_, err := client.ListContainers()
	require.EqualError(t, err, "unexpected error from docker daemon: bruh")
}

func TestDockerClient_multipleNetworks(t *testing.T) {
	// random network selection caused spurious route refreshes
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"id1","Names":["/web"],"State":"running","Created":1618417435,
			"NetworkSettings":{"Networks":{"net-b":{"IPAddress":"10.0.2.5"},"net-a":{"IPAddress":"10.0.1.5"},
			"net-c":{"IPAddress":"10.0.3.5"}}},"Ports":[{"PrivatePort":8080}]}]`))
	}))
	defer srv.Close()
	addr := fmt.Sprintf("tcp://%s", strings.TrimPrefix(srv.URL, "http://"))

	client := NewDockerClient(addr, "", "1.44")
	for range 50 {
		c, err := client.ListContainers()
		require.NoError(t, err)
		require.Len(t, c, 1)
		require.Equal(t, "10.0.1.5", c[0].IP, "the first network by name is picked")
	}
}

func TestDockerClient_networkWithoutIP(t *testing.T) {
	// docker reports an empty IPAddress for an IPv6-only network; it sorts first here
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":"id1","Names":["/web"],"State":"running","Created":1618417435,
			"NetworkSettings":{"Networks":{"net-b":{"IPAddress":"10.0.2.5"},"net-a":{"IPAddress":""},
			"net-c":{"IPAddress":"10.0.3.5"}}},"Ports":[{"PrivatePort":8080}]}]`))
	}))
	defer srv.Close()
	addr := fmt.Sprintf("tcp://%s", strings.TrimPrefix(srv.URL, "http://"))

	t.Run("no network defined, empty address skipped", func(t *testing.T) {
		client := NewDockerClient(addr, "", "1.44")
		for range 50 {
			c, err := client.ListContainers()
			require.NoError(t, err)
			require.Len(t, c, 1)
			require.Equal(t, "10.0.2.5", c[0].IP, "the first network by name with an address is picked")
		}
	})

	t.Run("defined network with empty address, no fall through", func(t *testing.T) {
		client := NewDockerClient(addr, "net-a", "1.44")
		for range 50 {
			c, err := client.ListContainers()
			require.NoError(t, err)
			require.Len(t, c, 1)
			require.Empty(t, c[0].IP, "another network must not be used when --docker.network is set")
		}
	})
}

func TestDocker_labelN(t *testing.T) {

	tbl := []struct {
		labels map[string]string
		n      int
		suffix string
		res    string
		ok     bool
	}{
		{map[string]string{}, 0, "port", "", false},
		{map[string]string{"a": "123", "reproxy.port": "9999"}, 0, "port", "9999", true},
		{map[string]string{"a": "123", "reproxy.0.port": "9999"}, 0, "port", "9999", true},
		{map[string]string{"a": "123", "reproxy.1.port": "9999"}, 0, "port", "", false},
		{map[string]string{"a": "123", "reproxy.1.port": "9999"}, 1, "port", "9999", true},
		{map[string]string{"a": "123", "reproxy.1.port": "9999", "reproxy.0.port": "7777"}, 1, "port", "9999", true},
		{map[string]string{"a": "123", "reproxy.1.port": "9999", "reproxy.0.port": "7777"}, 0, "port", "7777", true},
		{map[string]string{"reproxy.2.dest": "@302 https://master.feed-master.com/feed/echo-msk/source/@1"}, 2, "dest",
			"@302 https://master.feed-master.com/feed/echo-msk/source/@1", true},
	}

	d := Docker{}
	for i, tt := range tbl {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res, ok := d.labelN(tt.labels, tt.n, tt.suffix)
			require.Equal(t, tt.ok, ok)
			if !ok {
				return
			}
			assert.Equal(t, tt.res, res)
		})
	}

}
