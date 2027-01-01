package discovery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestService_Run(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/svc1/(.*)"), Dst: "http://127.0.0.1:8080/blah1/$1",
					ProviderID: PIFile},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/svc2/(.*)"),
					Dst: "http://127.0.0.2:8080/blah2/@1/abc", ProviderID: PIFile},
			}, nil
		},
	}
	p2 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "localhost", SrcMatch: *regexp.MustCompile("/api/svc3/xyz"),
					Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker, OnlyFromIPs: []string{"127.0.0.1"}},
			}, nil
		},
	}

	p3 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return nil, errors.New("failed")
		},
	}

	svc := NewService([]Provider{p1, p2, p3}, time.Millisecond*10)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	mappers := svc.Mappers()
	require.Len(t, mappers, 3)
	idx := slices.IndexFunc(mappers, func(m URLMapper) bool { return m.Server == "localhost" })
	require.NotEqual(t, -1, idx, "no route for localhost")
	assert.Equal(t, PIDocker, mappers[idx].ProviderID)
	assert.Equal(t, "/api/svc3/xyz", mappers[idx].SrcMatch.String())
	assert.Equal(t, "http://127.0.0.3:8080/blah3/xyz", mappers[idx].Dst)
	assert.Equal(t, []string{"127.0.0.1"}, mappers[idx].OnlyFromIPs)

	assert.Len(t, p1.EventsCalls(), 1)
	assert.Len(t, p2.EventsCalls(), 1)

	assert.Len(t, p1.ListCalls(), 1)
	assert.Len(t, p2.ListCalls(), 1)
}

func TestService_Match(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{SrcMatch: *regexp.MustCompile("^/api/svc1/(.*)"), Dst: "http://127.0.0.1:8080/blah1/$1", ProviderID: PIFile},
				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc2/(.*)"),
					Dst: "http://127.0.0.2:8080/blah2/$1/abc", ProviderID: PIFile},
				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc4/(.*)"),
					Dst: "http://127.0.0.4:8080/blah2/$1/abc", MatchType: MTProxy, dead: true},

				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc5/(.*)"),
					Dst: "http://127.0.0.5:8080/blah2/$1/abc", MatchType: MTProxy, dead: false},
				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc5/(.*)"),
					Dst: "http://127.0.0.5:8080/blah2/$1/abc/2", MatchType: MTProxy, dead: false},
				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc5/(.*)"),
					Dst: "http://127.0.0.5:8080/blah2/$1/abc/3", MatchType: MTProxy, dead: true},
			}, nil
		},
	}
	p2 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{SrcMatch: *regexp.MustCompile("/api/svc3/xyz"), Dst: "http://127.0.0.3:8080/blah3/xyz",
					OnlyFromIPs: []string{"127.0.0.1", "192.168.1.0/24"}, ProviderID: PIDocker},
				{SrcMatch: *regexp.MustCompile("/web"), Dst: "/var/web", ProviderID: PIDocker, MatchType: MTStatic,
					AssetsWebRoot: "/web", AssetsLocation: "/var/web"},
				{SrcMatch: *regexp.MustCompile("/www/"), Dst: "/var/web", ProviderID: PIDocker, MatchType: MTStatic,
					AssetsWebRoot: "/www", AssetsLocation: "/var/web"},
				{SrcMatch: *regexp.MustCompile("/path/"), Dst: "/var/web/path", ProviderID: PIDocker, MatchType: MTStatic},
				{SrcMatch: *regexp.MustCompile("/www2/"), Dst: "/var/web2", ProviderID: PIDocker, MatchType: MTStatic,
					AssetsWebRoot: "/www2", AssetsLocation: "/var/web2", AssetsSPA: true},
				{SrcMatch: *regexp.MustCompile(""), Dst: "", ProviderID: PIDocker, MatchType: MTStatic,
					AssetsWebRoot: "/", AssetsLocation: "/var/web0", AssetsSPA: true, Server: "m22.example.com"},
			}, nil
		},
	}
	svc := NewService([]Provider{p1, p2}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Len(t, svc.Mappers(), 12)

	tbl := []struct {
		server, src string
		res         Matches
	}{
		{"example.com", "/api/svc3/xyz/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.3:8080/blah3/xyz/something", Alive: true,
				Mapper: URLMapper{OnlyFromIPs: []string{"127.0.0.1", "192.168.1.0/24"}}}}}},
		{"example.com", "/api/svc3/xyz", Matches{MTProxy, []MatchedRoute{{
			Destination: "http://127.0.0.3:8080/blah3/xyz", Alive: true,
			Mapper: URLMapper{OnlyFromIPs: []string{"127.0.0.1", "192.168.1.0/24"}}}}}},
		{"abc.example.com", "/api/svc1/1234", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.1:8080/blah1/1234", Alive: true}}}},
		{"zzz.example.com", "/aaa/api/svc1/1234", Matches{MTProxy, nil}},
		{"m.example.com", "/api/svc2/1234", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.2:8080/blah2/1234/abc", Alive: true}}}},
		{"m1.example.com", "/api/svc2/1234", Matches{MTProxy, nil}},
		{"m.example.com", "/api/svc4/id12345", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.4:8080/blah2/id12345/abc", Alive: false}}}},

		{"m.example.com", "/api/svc5/num123456", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.5:8080/blah2/num123456/abc", Alive: true},
			{Destination: "http://127.0.0.5:8080/blah2/num123456/abc/2", Alive: true},
			{Destination: "http://127.0.0.5:8080/blah2/num123456/abc/3", Alive: false},
		}}},

		{"m1.example.com", "/web/index.html", Matches{MTStatic, []MatchedRoute{{Destination: "/web:/var/web/:norm", Alive: true}}}},
		{"m1.example.com", "/web/", Matches{MTStatic, []MatchedRoute{{Destination: "/web:/var/web/:norm", Alive: true}}}},
		{"m1.example.com", "/www/something", Matches{MTStatic, []MatchedRoute{{Destination: "/www:/var/web/:norm", Alive: true}}}},
		{"m1.example.com", "/www/", Matches{MTStatic, []MatchedRoute{{Destination: "/www:/var/web/:norm", Alive: true}}}},
		{"m1.example.com", "/www", Matches{MTStatic, []MatchedRoute{{Destination: "/www:/var/web/:norm", Alive: true}}}},
		{"xyx.example.com", "/path/something", Matches{MTStatic, []MatchedRoute{{Destination: "/path:/var/web/path/:norm", Alive: true}}}},
		{"m1.example.com", "/www2", Matches{MTStatic, []MatchedRoute{{Destination: "/www2:/var/web2/:spa", Alive: true}}}},
		{"m22.example.com", "/someplace/index.html", Matches{MTStatic, []MatchedRoute{{Destination: "/:/var/web0/:spa", Alive: true}}}},
	}

	for i, tt := range tbl {
		t.Run(strconv.Itoa(i)+"-"+tt.server, func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.res.Routes), res.Routes)
			for i := 0; i < len(res.Routes); i++ {
				assert.Equal(t, tt.res.Routes[i].Alive, res.Routes[i].Alive)
				assert.Equal(t, tt.res.Routes[i].Destination, res.Routes[i].Destination)
				assert.Equal(t, tt.res.Routes[i].Mapper.OnlyFromIPs, res.Routes[i].Mapper.OnlyFromIPs)
				assert.Equal(t, tt.res.Routes[i].Mapper.AuthUsers, res.Routes[i].Mapper.AuthUsers)
			}
			assert.Equal(t, tt.res.MatchType, res.MatchType)
		})
	}
}

func TestService_MatchLongerRuleFirstWithManyRules(t *testing.T) {
	// with 13 or more rules the sort that moves assets rules last must keep the longest-first order
	p := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			res := make([]URLMapper, 0, 13)
			res = append(res, URLMapper{SrcMatch: *regexp.MustCompile("^/static/assets/files/(.*)"), MatchType: MTStatic,
				AssetsWebRoot: "/static/assets/files", AssetsLocation: "/var/www/", ProviderID: PIFile})
			for i, src := range []string{"/api/v2/admin/", "/api/v2/users/", "/api/v1/", "/api/v2/", "/auth/",
				"/api/", "/db/", "/js/", "/ws/", "/a/", "/b/", "/c/"} {
				res = append(res, URLMapper{SrcMatch: *regexp.MustCompile("^" + src + "(.*)"),
					Dst: fmt.Sprintf("http://127.0.0.%d:8080/$1", i+1), ProviderID: PIFile})
			}
			return res, nil
		},
	}

	svc := NewService([]Provider{p}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, svc.Mappers(), 13)

	res := svc.Match("example.com", "/api/v2/users/42")
	require.Len(t, res.Routes, 1)
	assert.Equal(t, "http://127.0.0.2:8080/42", res.Routes[0].Destination)

	res = svc.Match("example.com", "/api/other")
	require.Len(t, res.Routes, 1)
	assert.Equal(t, "http://127.0.0.6:8080/other", res.Routes[0].Destination)
}

func TestService_MatchSameSourceKeepsConfigOrderWithManyRules(t *testing.T) {
	// with 13 or more rules the unstable length sort could reorder same-source backends and put a backup first
	mkProvider := func(id ProviderID, srcs, dsts []string) *ProviderMock {
		return &ProviderMock{
			EventsFunc: func(ctx context.Context) <-chan ProviderID {
				res := make(chan ProviderID, 1)
				res <- id
				return res
			},
			ListFunc: func() ([]URLMapper, error) {
				res := make([]URLMapper, 0, len(srcs))
				for i, src := range srcs {
					res = append(res, URLMapper{SrcMatch: *regexp.MustCompile(src), Dst: dsts[i], ProviderID: id})
				}
				return res, nil
			},
		}
	}

	srcs := append(make([]string, 0, 13), "^/svc/(.*)", "^/svc/(.*)", "^/svc/(.*)")
	dsts := append(make([]string, 0, 13), "http://primary:8080/$1", "http://backup1:8080/$1", "http://backup2:8080/$1")
	for i := range 10 {
		srcs = append(srcs, fmt.Sprintf("^/r%d/(.*)", i))
		dsts = append(dsts, fmt.Sprintf("http://other%d:8080/$1", i))
	}
	static := mkProvider(PIStatic, srcs, dsts)
	file := mkProvider(PIFile, []string{"^/svc/(.*)"}, []string{"http://backup3:8080/$1"})

	svc := NewService([]Provider{static, file}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, svc.Mappers(), 14)

	res := svc.Match("example.com", "/svc/42")
	dests := make([]string, 0, len(res.Routes))
	for _, r := range res.Routes {
		dests = append(dests, r.Destination)
	}
	assert.Equal(t, []string{"http://primary:8080/42", "http://backup1:8080/42", "http://backup2:8080/42",
		"http://backup3:8080/42"}, dests)
}

func TestService_MatchMultipleStaticSites(t *testing.T) {
	// reproduces issue #243: two servers with assets:true routes should serve from different directories
	p := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			// simulates file provider output with assets:true (no AssetsWebRoot/AssetsLocation set,
			// extendMapper fills them from route and dest)
			return []URLMapper{
				// regex route - this is what the user tried, should NOT match (broken config)
				{Server: "regex-ru", SrcMatch: *regexp.MustCompile("^/.*"), Dst: "/www/ru/",
					ProviderID: PIFile, MatchType: MTStatic},
				// path prefix route - this is the correct config
				{Server: "prefix-ru", SrcMatch: *regexp.MustCompile("/"), Dst: "/www/ru/",
					ProviderID: PIFile, MatchType: MTStatic},
				{Server: "prefix-en", SrcMatch: *regexp.MustCompile("/"), Dst: "/www/en/",
					ProviderID: PIFile, MatchType: MTStatic},
			}, nil
		},
	}

	svc := NewService([]Provider{p}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tbl := []struct {
		server, src string
		res         Matches
	}{
		// regex route "^/.*" doesn't work for static assets - AssetsWebRoot becomes "^/.*" literal
		{"regex-ru", "/index.html", Matches{MatchType: MTProxy, Routes: nil}},

		// path prefix routes work correctly per server
		{"prefix-ru", "/index.html", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/ru/:norm", Alive: true}}}},
		{"prefix-ru", "/", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/ru/:norm", Alive: true}}}},
		{"prefix-ru", "/sub/page.html", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/ru/:norm", Alive: true}}}},
		{"prefix-en", "/index.html", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/en/:norm", Alive: true}}}},
		{"prefix-en", "/", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/en/:norm", Alive: true}}}},

		// wrong server doesn't match
		{"prefix-ru", "/index.html", Matches{MTStatic, []MatchedRoute{{Destination: "/:/www/ru/:norm", Alive: true}}}},
		{"other-server", "/index.html", Matches{MatchType: MTProxy, Routes: nil}},
	}

	for i, tt := range tbl {
		t.Run(fmt.Sprintf("%d-%s-%s", i, tt.server, tt.src), func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.res.Routes), "routes mismatch for %s %s", tt.server, tt.src)
			for j := range res.Routes {
				assert.Equal(t, tt.res.Routes[j].Destination, res.Routes[j].Destination)
				assert.Equal(t, tt.res.Routes[j].Alive, res.Routes[j].Alive)
			}
			assert.Equal(t, tt.res.MatchType, res.MatchType)
		})
	}
}

func TestService_MatchServerRegex(t *testing.T) {
	mockProvider := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				// invalid regex
				{Server: "[", SrcMatch: *regexp.MustCompile("^/"),
					Dst: "http://127.0.0.10:8080/", MatchType: MTProxy, dead: false},

				// regex servers
				{Server: "test-prefix\\.(.*)", SrcMatch: *regexp.MustCompile("^/(.*)"),
					Dst: "http://127.0.0.1:8080/$host/blah/$1", MatchType: MTProxy, dead: false},
				{Server: "test-prefix2\\.(.*)", SrcMatch: *regexp.MustCompile("^/(.*)"),
					Dst: "http://127.0.0.1:8080/${host}/blah/$1", MatchType: MTProxy, dead: false},
				{Server: "(.*)\\.test-domain\\.(com|org)", SrcMatch: *regexp.MustCompile("^/bar/(.*)"),
					Dst: "http://127.0.0.2:8080/$1/foo", MatchType: MTProxy, dead: false},
				{Server: "*.test-domain2.com", SrcMatch: *regexp.MustCompile("^/foo/(.*)"),
					Dst: "http://127.0.0.3:8080/$1/bar", MatchType: MTProxy, dead: false},
				{Server: `^([^.]+)\.sub-domain\.com$`, SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "https://${host.1}.foo.com/$1", MatchType: MTProxy, dead: false},
				{Server: `^([^.]+)\.sub-domain2\.com$`, SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.5:8080/${host.1}/${host.0}${host.2}${host.99999999999999999999}/${host}/$1", MatchType: MTProxy, dead: false},
				{Server: "*.sub-domain3.com", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.6:8080/${host.1}/$1", MatchType: MTProxy, dead: false},
				{Server: `^(.+)\.sub-domain4\.com$`, SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://${host}:9/${host.1}/$1", MatchType: MTProxy, dead: false},

				// strict match
				{Server: "test-prefix.exact.com", SrcMatch: *regexp.MustCompile("/"),
					Dst: "http://127.0.0.4:8080", MatchType: MTProxy, dead: false},
			}, nil
		},
	}
	svc := NewService([]Provider{mockProvider}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tbl := []struct {
		name        string
		server, src string
		res         Matches
	}{
		{
			name:   "strict match",
			server: "test-prefix.exact.com",
			src:    "/",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.4:8080/", Alive: true}}},
		},
		{
			name:   "regex server with $host match",
			server: "test-prefix.example.com",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.1:8080/test-prefix.example.com/blah/some", Alive: true}}},
		},
		{
			name:   "regex server with ${host} match",
			server: "test-prefix2.example.com",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.1:8080/test-prefix2.example.com/blah/some", Alive: true}}},
		},
		{
			// regression: a $ in the Host header must not expand source regex groups
			name:   "regex server with $host and dollar in host",
			server: "test-prefix.$1",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.1:8080/test-prefix.$1/blah/some", Alive: true}}},
		},
		{
			name:   "regex server with ${host} and dollar in host",
			server: "test-prefix2.${1}",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.1:8080/test-prefix2.${1}/blah/some", Alive: true}}},
		},
		{
			name:   "regex server without a match",
			server: "another-prefix.example.com",
			src:    "/",
			res:    Matches{MTProxy, nil},
		},
		{
			name:   "regex server with test-domain.org match",
			server: "another-prefix.test-domain.org",
			src:    "/bar/123",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.2:8080/123/foo", Alive: true}}},
		},
		{
			name:   "regex server with test-domain.net mismatch",
			server: "another-prefix.test-domain.net",
			src:    "/",
			res:    Matches{MTProxy, nil},
		},
		{
			name:   "pattern server with *.test-domain2.com match",
			server: "test.test-domain2.com",
			src:    "/foo/123",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.3:8080/123/bar", Alive: true}}},
		},
		{
			name:   "regex server with ${host.1} match",
			server: "aaaa.sub-domain.com",
			src:    "/uuuu",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "https://aaaa.foo.com/uuuu", Alive: true}}},
		},
		{
			name:   "regex server with ${host.1} capturing $host",
			server: "$host.sub-domain.com",
			src:    "/uuuu",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "https://$host.foo.com/uuuu", Alive: true}}},
		},
		{
			name:   "regex server with ${host.1} capturing $1",
			server: "a$1.sub-domain.com",
			src:    "/uuuu",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "https://a$1.foo.com/uuuu", Alive: true}}},
		},
		{
			name:   "regex server with out of range ${host.0}, ${host.2} and ${host}",
			server: "bbbb.sub-domain2.com",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.5:8080/bbbb//bbbb.sub-domain2.com/some", Alive: true}}},
		},
		{
			// regression: host tokens inserted by one substitution must not be rescanned by another
			name:   "regex server with ${host} and ${host.1} and host token in host",
			server: "1${host.1}.sub-domain4.com",
			src:    "/evil.com/x",
			res: Matches{MTProxy, []MatchedRoute{{Destination: "http://1${host.1}.sub-domain4.com:9/1${host.1}/evil.com/x",
				Alive: true}}},
		},
		{
			name:   "pattern server with ${host.1} has no groups",
			server: "cccc.sub-domain3.com",
			src:    "/some",
			res:    Matches{MTProxy, []MatchedRoute{{Destination: "http://127.0.0.6:8080//some", Alive: true}}},
		},
	}

	for i, tt := range tbl {
		t.Run(strconv.Itoa(i)+"-"+tt.server, func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.res.Routes), res.Routes)
			for i := 0; i < len(res.Routes); i++ {
				assert.Equal(t, tt.res.Routes[i].Alive, res.Routes[i].Alive)
				assert.Equal(t, tt.res.Routes[i].Destination, res.Routes[i].Destination)
			}
			assert.Equal(t, tt.res.MatchType, res.MatchType)
		})
	}
}

func TestService_MatchServerCase(t *testing.T) {
	mockProvider := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "admin.example.com", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8001/$1", MatchType: MTProxy},
				{Server: "*.example.com", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8002/$1", MatchType: MTProxy},
				{Server: "Mixed.Example.org", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8003/$1", MatchType: MTProxy},
				{Server: `(?i)^([a-z0-9-]+)\.example\.net$`, SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://${host.1}:8004/$1", MatchType: MTProxy},
				{Server: "admin.example.net", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8005/$1", MatchType: MTProxy},
				{Server: "dotted.example.org.", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8006/$1", MatchType: MTProxy},
				{Server: "*.wild.example.org.", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8007/$1", MatchType: MTProxy},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)$"),
					Dst: "http://127.0.0.1:8009/$1", MatchType: MTProxy},
			}, nil
		},
	}
	svc := NewService([]Provider{mockProvider}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := svc.Run(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tbl := []struct {
		name, server, dest string
	}{
		{name: "exact host", server: "admin.example.com", dest: "http://127.0.0.1:8001/x"},
		{name: "exact host in upper case", server: "ADMIN.example.com", dest: "http://127.0.0.1:8001/x"},
		{name: "exact host in mixed case, repeated", server: "ADMIN.example.com", dest: "http://127.0.0.1:8001/x"},
		{name: "exact host in mixed case", server: "Admin.Example.Com", dest: "http://127.0.0.1:8001/x"},
		{name: "wildcard host in upper case", server: "other.EXAMPLE.com", dest: "http://127.0.0.1:8002/x"},
		{name: "mixed case config key", server: "mixed.example.org", dest: "http://127.0.0.1:8003/x"},
		{name: "exact host wins over case-insensitive regex", server: "ADMIN.example.net", dest: "http://127.0.0.1:8005/x"},
		{name: "regex capture keeps request case", server: "APP.example.net", dest: "http://APP:8004/x"},
		{name: "exact host with trailing dot", server: "admin.example.com.", dest: "http://127.0.0.1:8001/x"},
		{name: "dotted config key, plain host", server: "dotted.example.org", dest: "http://127.0.0.1:8006/x"},
		{name: "dotted config key, dotted host", server: "dotted.example.org.", dest: "http://127.0.0.1:8006/x"},
		{name: "wildcard with trailing dot host", server: "other.example.com.", dest: "http://127.0.0.1:8002/x"},
		{name: "dotted wildcard key, plain host", server: "a.wild.example.org", dest: "http://127.0.0.1:8007/x"},
		{name: "dotted wildcard key, dotted host", server: "a.wild.example.org.", dest: "http://127.0.0.1:8007/x"},
		{name: "unknown host falls back to catch-all", server: "unknown.test", dest: "http://127.0.0.1:8009/x"},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			res := svc.Match(tt.server, "/x")
			require.Len(t, res.Routes, 1, res.Routes)
			assert.Equal(t, tt.dest, res.Routes[0].Destination)
		})
	}
}

func TestService_MatchStaticEscapedPrefix(t *testing.T) {
	mockProvider := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "*", SrcMatch: *regexp.MustCompile("/private docs/"), Dst: "/srv/private", MatchType: MTStatic,
					AssetsWebRoot: "/private docs", AssetsLocation: "/srv/private"},
				{Server: "*", SrcMatch: *regexp.MustCompile("/über/"), Dst: "/srv/uber", MatchType: MTStatic,
					AssetsWebRoot: "/über", AssetsLocation: "/srv/uber"},
				{Server: "*", SrcMatch: *regexp.MustCompile("/"), Dst: "/srv/www", MatchType: MTStatic,
					AssetsWebRoot: "/", AssetsLocation: "/srv/www"},
			}, nil
		},
	}
	svc := NewService([]Provider{mockProvider}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	err := svc.Run(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tbl := []struct {
		name, src, dest string
	}{
		{name: "escaped root", src: "/private%20docs", dest: "/private docs:/srv/private/:norm"},
		{name: "escaped child", src: "/private%20docs/secret.txt", dest: "/private docs:/srv/private/:norm"},
		{name: "adjacent prefix", src: "/private%20docsx/secret.txt", dest: "/:/srv/www/:norm"},
		{name: "escaped non-ascii child", src: "/%C3%BCber/x", dest: "/über:/srv/uber/:norm"},
		{name: "public path", src: "/public/x", dest: "/:/srv/www/:norm"},
	}
	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			res := svc.Match("example.com", tt.src)
			require.Len(t, res.Routes, 1, res.Routes)
			assert.Equal(t, MTStatic, res.MatchType)
			assert.Equal(t, tt.dest, res.Routes[0].Destination)
		})
	}
}

func TestService_MatchHostChanged(t *testing.T) {
	tbl := []struct {
		name, server, src, dst, path, host string
		dest                               string
		changed                            bool
	}{
		{name: "glued path", src: "^/api", dst: "http://backend:8080", path: "/api/x", dest: "http://backend:8080/x"},
		{name: "glued nothing", src: "^/api", dst: "http://backend:8080", path: "/api", dest: "http://backend:8080"},
		{name: "glued userinfo", src: "^/api", dst: "http://backend:8080", path: "/api@other/x",
			dest: "http://backend:8080@other/x", changed: true},
		{name: "glued domain", src: "^/api", dst: "http://backend", path: "/api.other.com/x",
			dest: "http://backend.other.com/x", changed: true},
		{name: "glued port", src: "^/api", dst: "http://backend", path: "/api:9000/x", dest: "http://backend:9000/x", changed: true},
		{name: "glued digits of an ip", src: "^/api", dst: "http://10.0.0.5", path: "/api0/x", dest: "http://10.0.0.50/x", changed: true},
		{name: "glued to a path", src: "^/api", dst: "http://backend/v1", path: "/api@other/x", dest: "http://backend/v1@other/x"},
		{name: "group with slash", src: "^/api(.*)", dst: "http://backend$1", path: "/api/x", dest: "http://backend/x"},
		{name: "empty group", src: "^/api(.*)", dst: "http://backend$1", path: "/api", dest: "http://backend"},
		{name: "group with userinfo", src: "^/api(.*)", dst: "http://backend$1", path: "/api@other/x",
			dest: "http://backend@other/x", changed: true},
		{name: "group with domain", src: "^/api(.*)", dst: "http://backend${1}", path: "/api.other.com/x",
			dest: "http://backend.other.com/x", changed: true},
		{name: "group in at form", src: "^/api(.*)", dst: "http://backend@1", path: "/api.other.com/x",
			dest: "http://backend.other.com/x", changed: true},
		{name: "group after slash", src: "^/api/(.*)", dst: "http://backend/$1", path: "/api/@other/x", dest: "http://backend/@other/x"},
		{name: "extended route", src: "/api/", dst: "http://backend", path: "/api/@other/x", dest: "http://backend/@other/x"},
		{name: "host from group", src: "^/([a-z]+)/(.*)", dst: "http://$1.internal/$2", path: "/svc/x", dest: "http://svc.internal/x"},
		{name: "host suffix from group", src: "^/(.*)", dst: "http://svc-$1", path: "/foo/x", dest: "http://svc-foo/x"},
		{name: "whole host from group", src: "^/(.*)", dst: "http://$1", path: "/some.com/x", dest: "http://some.com/x"},
		{name: "host group then path group", src: "^/([a-z]+)(/.*)", dst: "http://$1$2", path: "/svc/x", dest: "http://svc/x"},
		{name: "host group drops the suffix", src: "^/(.*)", dst: "http://$1.internal", path: "/other.com/x",
			dest: "http://other.com/x.internal", changed: true},
		{name: "host group with userinfo", src: "^/([^/]+)/(.*)", dst: "http://svc-$1/$2", path: "/x@other/y",
			dest: "http://svc-x@other/y", changed: true},
		{name: "text after a path group", src: "^/docs(/.*)$", dst: "http://backend$1.html", path: "/docs/x", dest: "http://backend/x.html"},
		{name: "text after a group with domain", src: "^/docs(.*)$", dst: "http://backend$1.html", path: "/docs.other.com/x",
			dest: "http://backend.other.com/x.html", changed: true},
		{name: "two path groups", src: `^/api(/v\d+)?(/.*)$`, dst: "http://backend$1$2", path: "/api/v1/x", dest: "http://backend/v1/x"},
		{name: "two path groups, first empty", src: `^/api(/v\d+)?(/.*)$`, dst: "http://backend$1$2", path: "/api/x",
			dest: "http://backend/x"},
		{name: "text after two path groups, first empty", src: `^/api(/v\d+)?(/.*)$`, dst: "http://backend$1$2.html", path: "/api/x",
			dest: "http://backend/x.html"},
		{name: "host group, path group moves the suffix", src: "^/([^/]+)(.*)$", dst: "http://$1$2.internal", path: "/other.com/x",
			dest: "http://other.com/x.internal", changed: true},
		{name: "host group, empty path group keeps the suffix", src: "^/([^/]+)(.*)$", dst: "http://$1$2.internal", path: "/svc",
			dest: "http://svc.internal"},
		{name: "host group after text, path group moves the suffix", src: "^/([^/]+)(.*)$", dst: "http://svc-$1$2.internal",
			path: "/a.other.com/x", dest: "http://svc-a.other.com/x.internal", changed: true},
		{name: "host group with dot, path group moves the suffix", src: "^/([^/]+)(.*)$", dst: "http://$1.$2.internal",
			path: "/other.com/x", dest: "http://other.com./x.internal", changed: true},
		{name: "host group, path group moves a host token", src: "^/([^/]+)(.*)$", dst: "http://$1$2.$host", path: "/other.com/x",
			host: "example.com", dest: "http://other.com/x.example.com", changed: true},
		{name: "redirect, path group moves the suffix", src: "^/go/([^/]+)(.*)$", dst: "@302 https://$1$2.example.com",
			path: "/go/other.com/x", dest: "https://other.com/x.example.com", changed: true},
		{name: "host group with configured suffix, text after a path group", src: "^/([a-z]+)(/.*)$", dst: "http://$1.internal$2.html",
			path: "/svc/x", dest: "http://svc.internal/x.html"},
		{name: "server group, path group moves the suffix", server: `^(.*)\.example\.com$`, src: "^/api(.*)$",
			dst: "http://${host.1}$1.internal", path: "/api/x", host: "other.com.example.com", dest: "http://other.com/x.internal",
			changed: true},
		{name: "server group and path group", server: `^(.*)\.example\.com$`, src: "^/api(.*)$", dst: "http://${host.1}$1",
			path: "/api/x", host: "svc.example.com", dest: "http://svc/x"},
		{name: "server group with configured suffix, text after a path group", server: `^(.*)\.example\.com$`, src: "^/docs(/.*)$",
			dst: "https://${host.1}.foo.com$1.html", path: "/docs/x", host: "svc.example.com", dest: "https://svc.foo.com/x.html"},
		{name: "host token, text after a path group", src: "^(/docs/.*)$", dst: "@301 https://$host$1.html", path: "/docs/x",
			host: "example.com", dest: "https://example.com/docs/x.html"},
		{name: "two groups with domain", src: "^/api([^/]*)(/.*)?$", dst: "http://backend$1$2", path: "/api.other.com/x",
			dest: "http://backend.other.com/x", changed: true},
		{name: "host from two groups", src: "^/(dev-|prod-)([a-z]+)/(.*)", dst: "http://$1$2/$3", path: "/dev-svc/x",
			dest: "http://dev-svc/x", changed: true},
		{name: "host group and path group", src: "^/(users|orders)(.*)$", dst: "http://svc-$1$2", path: "/users/x", dest: "http://svc-users/x"},
		{name: "host group and empty path group", src: "^/(users|orders)(.*)$", dst: "http://svc-$1$2", path: "/users",
			dest: "http://svc-users"},
		{name: "host group and group with domain", src: "^/(users|orders)(.*)$", dst: "http://svc-$1$2", path: "/users.other.com/x",
			dest: "http://svc-users.other.com/x", changed: true},
		{name: "host group and group with port", src: "^/(users|orders)(.*)$", dst: "http://svc-$1$2", path: "/users:9000/x",
			dest: "http://svc-users:9000/x", changed: true},
		{name: "host group and group with other service", src: "^/(users|orders)(.*)$", dst: "http://svc-$1$2", path: "/users-admin/x",
			dest: "http://svc-users-admin/x", changed: true},
		{name: "host group ends with dash, group with domain", src: "^/([a-z0-9-]+)(.*)$", dst: "http://svc-$1$2",
			path: "/users-.other.com/x", dest: "http://svc-users-.other.com/x", changed: true},
		{name: "empty host group, group with domain", src: "^/(users|orders)?(.*)$", dst: "http://svc-$1$2", path: "/.other.com/x",
			dest: "http://svc-.other.com/x", changed: true},
		{name: "host groups with text between", src: "^/([a-z]+)/([0-9]+)(/.*)$", dst: "http://$1-$2$3", path: "/web/1/x",
			dest: "http://web-1/x"},
		{name: "redirect, host group and group with domain", src: "^/(users|orders)(.*)$", dst: "@302 https://svc-$1$2",
			path: "/users.other.com/x", dest: "https://svc-users.other.com/x", changed: true},
		{name: "host from two groups with userinfo", src: "^/([a-z]+)([^/]*)/(.*)", dst: "http://$1$2/$3", path: "/a@other/x",
			dest: "http://a@other/x", changed: true},
		{name: "port from group", src: `^/(\d+)/(.*)`, dst: "http://backend:$1/$2", path: "/9000/x", dest: "http://backend:9000/x"},
		{name: "incomplete host, glued path", src: "^/svc-", dst: "http://svc-", path: "/svc-foo/x", dest: "http://svc-foo/x",
			changed: true},
		{name: "redirect with a group turned into an empty host", src: "^/go-(.*)$", dst: "@302 https://$1.example.com",
			path: "/go-/other.com/x", dest: "https:///other.com/x.example.com", changed: true},
		{name: "redirect with an empty host token", src: "^/go(.*)$", dst: "@302 https://${host.1}$1", path: "/go/other.com",
			host: "example.com", dest: "https:///other.com", changed: true},
		{name: "restricted group", src: "^/(users|orders)", dst: "http://svc-$1", path: "/users/x", dest: "http://svc-users/x"},
		{name: "restricted group, glued domain", src: "^/(users|orders)", dst: "http://svc-$1", path: "/users.other.com/x",
			dest: "http://svc-users.other.com/x", changed: true},
		{name: "restricted group, glued port", src: "^/(users|orders)", dst: "http://svc-$1", path: "/users:9000/x",
			dest: "http://svc-users:9000/x", changed: true},
		{name: "restricted whole host, glued domain", src: `^/(a\.com|b\.com)`, dst: "@301 https://$1", path: "/a.com.other.com/x",
			dest: "https://a.com.other.com/x", changed: true},
		{name: "host with trailing dot", src: "^/api", dst: "http://backend.com.", path: "/api/x", dest: "http://backend.com./x"},
		{name: "host with trailing dot, glued domain", src: "^/api", dst: "http://backend.com.", path: "/apiother.com/x",
			dest: "http://backend.com.other.com/x", changed: true},
		{name: "match inside the path", src: "/api", dst: "http://backend", path: "/v1/api/x", dest: "/v1http://backend/x"},
		{name: "host token with trailing dot", src: "^/api(.*)", dst: "https://$host$1", path: "/apiother.com/x", host: "example.com.",
			dest: "https://example.com.other.com/x", changed: true},
		{name: "host token and path group", src: "^/api(.*)", dst: "https://${host}$1", path: "/api/x", host: "example.com.",
			dest: "https://example.com./x"},
		{name: "empty host group", src: "^/api(.*)", dst: "https://${host.1}$1", path: "/apiother.com/x", host: "example.com",
			dest: "https://other.com/x", changed: true},
		{name: "host token after a group with slash", src: "^/(.*)", dst: "https://${1}.${host}", path: "/other.com/x", host: "example.com",
			dest: "https://other.com/x.example.com", changed: true},
		{name: "host token", src: "^/api", dst: "https://$host", path: "/api/x", host: "example.com", dest: "https://example.com/x"},
		{name: "glued to host token", src: "^/api", dst: "https://$host", path: "/api.other.com/x", host: "example.com",
			dest: "https://example.com.other.com/x", changed: true},
		{name: "redirect", src: "^/old", dst: "@301 https://new.example.com", path: "/old/x", dest: "https://new.example.com/x"},
		{name: "redirect to other host", src: "^/old", dst: "@301 https://new.example.com", path: "/old@other/x",
			dest: "https://new.example.com@other/x", changed: true},
		{name: "relative redirect", src: "^/old/(.*)", dst: "@302 /new/$1", path: "/old/x", dest: "/new/x"},
		{name: "relative redirect turned into a host", src: "^/old(.*)", dst: "@302 /$1", path: "/old/other.com/x",
			dest: "//other.com/x", changed: true},
		{name: "relative redirect from a group", src: "^/old(.*)", dst: "@302 $1", path: "/old/x", dest: "/x"},
		{name: "relative redirect turned into a url", src: "^/old(.*)", dst: "@302 $1", path: "/oldhttps:other.com/x",
			dest: "https:other.com/x", changed: true},
		{name: "relative redirect turned into a url with slash", src: "^/old(.*)", dst: "@302 $1", path: "/oldhttp:/other.com",
			dest: "http:/other.com", changed: true},
		{name: "redirect to an app link", src: "^/chat/(.*)", dst: "@302 tg:resolve?domain=$1", path: "/chat/x", dest: "tg:resolve?domain=x"},
		{name: "url inside a relative redirect", src: "^/old/(.*)", dst: "@302 /web/http://some.com$1", path: "/old/x",
			dest: "/web/http://some.comx"},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			p := &ProviderMock{
				EventsFunc: func(ctx context.Context) <-chan ProviderID {
					res := make(chan ProviderID, 1)
					res <- PIFile
					return res
				},
				ListFunc: func() ([]URLMapper, error) {
					return []URLMapper{{Server: cmp.Or(tt.server, "*"), SrcMatch: *regexp.MustCompile(tt.src), Dst: tt.dst,
						ProviderID: PIFile}}, nil
				},
			}
			svc := NewService([]Provider{p}, time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			require.ErrorIs(t, svc.Run(ctx), context.DeadlineExceeded)

			res := svc.Match(tt.host, tt.path)
			require.Len(t, res.Routes, 1)
			assert.Equal(t, tt.dest, res.Routes[0].Destination)
			assert.Equal(t, tt.changed, res.Routes[0].HostChanged)
		})
	}
}

func TestService_MatchConcurrent(t *testing.T) {
	mockProvider := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "*.example.com", SrcMatch: *regexp.MustCompile("^/(.*)"),
					Dst: "http://127.0.0.1:8080/$1", MatchType: MTProxy},
				{Server: "(.*)\\.test-domain\\.com", SrcMatch: *regexp.MustCompile("^/(.*)"),
					Dst: "http://127.0.0.2:8080/$1", MatchType: MTProxy},
			}, nil
		},
	}
	svc := NewService([]Provider{mockProvider}, time.Millisecond*100)
	go func() { _ = svc.Run(t.Context()) }()

	// wait until discovery populates mappers instead of relying on a fixed deadline (flaky under slow -race)
	require.Eventually(t, func() bool {
		return len(svc.Match("host.example.com", "/some").Routes) == 1
	}, 2*time.Second, 10*time.Millisecond)

	// fire many concurrent Match calls for distinct uncached hostnames, each reaching the lazy
	// cache write at the wildcard/regex branch; -race flags any unsynchronized map access
	var wg sync.WaitGroup
	dests := make([]string, 200)
	for i := range 200 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			host := fmt.Sprintf("host%d.example.com", n)
			routes := svc.Match(host, "/some").Routes
			if assert.Len(t, routes, 1) {
				dests[n] = routes[0].Destination
			}
		}(i)
	}
	wg.Wait()
	for _, d := range dests {
		assert.Equal(t, "http://127.0.0.1:8080/some", d)
	}
}

func TestService_MappersCacheBoundedLRU(t *testing.T) {
	svc := matchTestService(t, []URLMapper{{
		Server: "*.example.com", SrcMatch: *regexp.MustCompile("^/(.*)"),
		Dst: "http://127.0.0.1:8080/$1", MatchType: MTProxy,
	}})

	for i := range mappersCacheCapacity {
		host := fmt.Sprintf("host-%d.example.com", i)
		require.Len(t, svc.Match(host, "/some").Routes, 1)
	}

	require.Len(t, svc.Match("host-0.example.com", "/some").Routes, 1)
	require.Len(t, svc.Match("overflow.example.com", "/some").Routes, 1)

	svc.cacheLock.RLock()
	defer svc.cacheLock.RUnlock()
	assert.Len(t, svc.mappersCache, mappersCacheCapacity)
	assert.Contains(t, svc.mappersCache, "host-0.example.com")
	assert.NotContains(t, svc.mappersCache, "host-1.example.com")
}

func TestService_MatchOverlappingServerPatterns(t *testing.T) {
	tbl := []struct {
		name     string
		servers  []string
		hostFmt  string
		wantDest string
	}{
		{name: "longer regex beats wildcard", servers: []string{`^admin-\d+\.example\.com$`, "*.example.com"},
			hostFmt: "admin-%d.example.com", wantDest: "http://winner/x"},
		{name: "longer wildcard beats regex", servers: []string{"*.admin.example.com", `^.*\.example\.com$`},
			hostFmt: "h%d.admin.example.com", wantDest: "http://winner/x"},
		{name: "equal length breaks ties lexically", servers: []string{`^h\d+\.(a|b)\.com$`, `^h\d+\.(b|a)\.com$`},
			hostFmt: "h%d.a.com", wantDest: "http://winner/x"},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			mappers := make([]URLMapper, 0, len(tt.servers))
			for i, srv := range tt.servers {
				dst := "http://loser/$1"
				if i == 0 {
					dst = "http://winner/$1"
				}
				mappers = append(mappers, URLMapper{Server: srv, SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: dst,
					MatchType: MTProxy})
			}
			svc := matchTestService(t, mappers)
			for i := range 200 {
				res := svc.Match(fmt.Sprintf(tt.hostFmt, i), "/x")
				require.Len(t, res.Routes, 1)
				require.Equal(t, tt.wantDest, res.Routes[0].Destination, "host %d", i)
			}
		})
	}
}

func TestService_ServerRegexCompiledAtInstall(t *testing.T) {
	svc := matchTestService(t, []URLMapper{
		{Server: "(.*)\\.example\\.com", SrcMatch: *regexp.MustCompile("^/"), Dst: "http://127.0.0.1"},
		{Server: "[", SrcMatch: *regexp.MustCompile("^/"), Dst: "http://127.0.0.2"},
	})

	svc.lock.RLock()
	defer svc.lock.RUnlock()
	re, ok := svc.serverRegexps["(.*)\\.example\\.com"]
	require.True(t, ok)
	assert.True(t, re.MatchString("host.example.com"))
	assert.NotContains(t, svc.serverRegexps, "[")
}

func TestService_MatchServerRegexInvalidateCache(t *testing.T) {
	res := make(chan ProviderID)
	serverRegex := "test-(.*)"
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: serverRegex, SrcMatch: *regexp.MustCompile("^/"), Dst: "http://127.0.0.1/foo"},
			}, nil
		},
	}

	svc := NewService([]Provider{p1}, time.Millisecond*10)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	go func() {
		err := svc.Run(ctx)
		assert.Error(t, err)
	}()

	res <- PIFile

	// wait for update
	time.Sleep(50 * time.Millisecond)

	match := svc.Match("test-server", "/")
	assert.Len(t, match.Routes, 1)

	serverRegex = "another-(.*)"
	res <- PIFile

	// wait for cache invalidation
	time.Sleep(50 * time.Millisecond)

	match = svc.Match("test-server", "/")
	assert.Empty(t, match.Routes)
}

func TestService_MatchConflictRegex(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{SrcMatch: *regexp.MustCompile("^/api/svc1/(.*)"), Dst: "http://127.0.0.1:8080/blah/$1", ProviderID: PIFile},
				{SrcMatch: *regexp.MustCompile("^/api/svc1/cat"), Dst: "http://127.0.0.2:8080/cat", ProviderID: PIFile},
				{SrcMatch: *regexp.MustCompile("^/api/svc1/abcd"), Dst: "http://127.0.0.3:8080/abcd", ProviderID: PIFile},
			}, nil
		},
	}

	svc := NewService([]Provider{p1}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Len(t, svc.Mappers(), 3)

	tbl := []struct {
		server, src string
		res         Matches
	}{
		{"example.com", "/api/svc1/xyz/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.1:8080/blah/xyz/something", Alive: true}}}},
		{"example.com", "/api/svc1/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.1:8080/blah/something", Alive: true}}}},
		{"example.com", "/api/svc1/cat", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.2:8080/cat", Alive: true}}}},
		{"example.com", "/api/svc1/abcd", Matches{MTProxy, []MatchedRoute{
			{Destination: "http://127.0.0.3:8080/abcd", Alive: true}}}},
	}

	for i, tt := range tbl {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.res.Routes), res.Routes)
			for i := 0; i < len(res.Routes); i++ {
				assert.Equal(t, tt.res.Routes[i].Alive, res.Routes[i].Alive)
				assert.Equal(t, tt.res.Routes[i].Destination, res.Routes[i].Destination)
			}
			assert.Equal(t, tt.res.MatchType, res.MatchType)
		})
	}
}

// https://github.com/umputun/reproxy/issues/192
func TestService_Match192(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{
					Server:     "*",
					SrcMatch:   *regexp.MustCompile("^/(.*)"),
					Dst:        "@temp https://site1.ru/",
					ProviderID: PIFile,
				},
				{
					Server:     "example1.ru",
					SrcMatch:   *regexp.MustCompile("^/(.*)"),
					Dst:        "@temp https://site2.ru/",
					ProviderID: PIFile,
				},
				{
					Server:     "example2.ru",
					SrcMatch:   *regexp.MustCompile("^/(.*)"),
					Dst:        "@temp https://site2.ru/",
					ProviderID: PIFile,
				},
			}, nil
		},
	}

	svc := NewService([]Provider{p1}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Len(t, svc.Mappers(), 3)

	tbl := []struct {
		server, src string
		res         Matches
	}{
		{"example2.ru", "/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "https://site2.ru/", Alive: true}}}},
		{"example1.ru", "/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "https://site2.ru/", Alive: true}}}},
		{"example123.ru", "/something", Matches{MTProxy, []MatchedRoute{
			{Destination: "https://site1.ru/", Alive: true}}}},
	}

	for i, tt := range tbl {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.res.Routes), res.Routes)
			for i := 0; i < len(res.Routes); i++ {
				assert.Equal(t, tt.res.Routes[i].Alive, res.Routes[i].Alive)
				assert.Equal(t, tt.res.Routes[i].Destination, res.Routes[i].Destination)
			}
			assert.Equal(t, tt.res.MatchType, res.MatchType)
		})
	}
}

// multiple routes for the same source on the catch-all server is a load-balancing setup,
// all of them should be returned when no concrete server matched
func TestService_MatchCatchAllLoadBalancing(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"),
					Dst: "http://127.0.0.1:8080/$1", ProviderID: PIFile},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"),
					Dst: "http://127.0.0.2:8080/$1", ProviderID: PIFile},
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/api/(.*)"),
					Dst: "http://127.0.0.3:8080/$1", ProviderID: PIFile},
			}, nil
		},
	}

	svc := NewService([]Provider{p1}, time.Millisecond*100)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Len(t, svc.Mappers(), 3)

	tbl := []struct {
		name, server, src string
		dests             []string
	}{
		{"both catch-all routes returned for unknown server", "some.example.ru", "/api/thing",
			[]string{"http://127.0.0.1:8080/thing", "http://127.0.0.2:8080/thing"}},
		{"concrete server drops catch-all routes", "example.com", "/api/thing",
			[]string{"http://127.0.0.3:8080/thing"}},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.dests), res.Routes)
			dests := make([]string, 0, len(res.Routes))
			for _, r := range res.Routes {
				assert.True(t, r.Alive)
				dests = append(dests, r.Destination)
			}
			assert.ElementsMatch(t, tt.dests, dests)
			assert.Equal(t, MTProxy, res.MatchType)
		})
	}
}

// matchTestService builds a Service populated with the given mappers, ready for Match calls.
func matchTestService(t *testing.T, mappers []URLMapper) *Service {
	t.Helper()
	p := &ProviderMock{
		EventsFunc: func(_ context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) { return mappers, nil },
	}
	svc := NewService([]Provider{p}, 20*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	t.Cleanup(cancel)
	require.ErrorIs(t, svc.Run(ctx), context.DeadlineExceeded)
	return svc
}

// a concrete server match must drop same-source default routes at every return point of Match:
// the presorted-src early return (a shorter default src following the matched one), the end-of-loop
// dedup, and the MTStatic branch's own early return. all-default matches keep every route so
// catch-all load balancing is preserved.
func TestService_MatchDefaultConcreteDedup(t *testing.T) {
	tbl := []struct {
		name        string
		mappers     []URLMapper
		server, src string
		wantDests   []string
		wantType    MatchType
	}{
		{
			name: "concrete drops star default via early return",
			mappers: []URLMapper{
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://concrete:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://star:8080/$1"},
				// shorter default src, sorts after the matched one and triggers the early return
				{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "http://star-root:8080/$1"},
			},
			server: "example.com", src: "/api/thing",
			wantDests: []string{"http://concrete:8080/thing"}, wantType: MTProxy,
		},
		{
			name: "concrete drops empty-server default via end-of-loop dedup",
			mappers: []URLMapper{
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://concrete:8080/$1"},
				{Server: "", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://empty:8080/$1"},
			},
			server: "example.com", src: "/api/thing",
			wantDests: []string{"http://concrete:8080/thing"}, wantType: MTProxy,
		},
		{
			name: "multiple concretes survive, defaults dropped",
			mappers: []URLMapper{
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://c1:8080/$1"},
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://c2:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://star:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "http://star-root:8080/$1"},
			},
			server: "example.com", src: "/api/thing",
			wantDests: []string{"http://c1:8080/thing", "http://c2:8080/thing"}, wantType: MTProxy,
		},
		{
			name: "all-default load balancing preserved via early return",
			mappers: []URLMapper{
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://star1:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://star2:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "http://star-root:8080/$1"},
			},
			server: "unknown.example.com", src: "/api/thing",
			wantDests: []string{"http://star1:8080/thing", "http://star2:8080/thing"}, wantType: MTProxy,
		},
		{
			name: "concrete proxy drops catch-all static (MTStatic branch)",
			mappers: []URLMapper{
				{Server: "example.com", SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "http://concrete:8080/$1"},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "/var/web",
					MatchType: MTStatic, AssetsWebRoot: "/", AssetsLocation: "/var/web"},
			},
			server: "example.com", src: "/foo",
			wantDests: []string{"http://concrete:8080/foo"}, wantType: MTProxy,
		},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			for i := range tt.mappers {
				tt.mappers[i].ProviderID = PIFile
			}
			svc := matchTestService(t, tt.mappers)
			res := svc.Match(tt.server, tt.src)
			require.Len(t, res.Routes, len(tt.wantDests), res.Routes)
			dests := make([]string, 0, len(res.Routes))
			for _, r := range res.Routes {
				dests = append(dests, r.Destination)
			}
			assert.ElementsMatch(t, tt.wantDests, dests)
			assert.Equal(t, tt.wantType, res.MatchType)
		})
	}
}

func TestService_Servers(t *testing.T) {
	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{SrcMatch: *regexp.MustCompile("^/api/svc1/(.*)"), Dst: "http://127.0.0.1:8080/blah1/$1", ProviderID: PIFile},
				{Server: "m.example.com", SrcMatch: *regexp.MustCompile("^/api/svc2/(.*)"),
					Dst: "http://127.0.0.2:8080/blah2/$1/abc", ProviderID: PIFile},
			}, nil
		},
	}
	p2 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "xx.reproxy.io", SrcMatch: *regexp.MustCompile("/api/svc3/xyz"),
					Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker},
			}, nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	svc := NewService([]Provider{p1, p2}, time.Millisecond*100)
	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Len(t, svc.mappers, 3)

	servers := svc.Servers()
	assert.Equal(t, []string{"m.example.com", "xx.reproxy.io"}, servers)

}

func TestService_extendRule(t *testing.T) {
	tbl := []struct {
		inp URLMapper
		out URLMapper
	}{
		{
			URLMapper{SrcMatch: *regexp.MustCompile("/")},
			URLMapper{SrcMatch: *regexp.MustCompile("^/(.*)"), Dst: "/$1"},
		},
		{
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("/api/blah/"), Dst: "http://localhost:8080/"},
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("^/api/blah/(.*)"), Dst: "http://localhost:8080/$1"},
		},
		{
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("/api/blah/(.*)/xxx/(.*_)"), Dst: "http://localhost:8080/$1/$2"},
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("/api/blah/(.*)/xxx/(.*_)"), Dst: "http://localhost:8080/$1/$2"},
		},
		{
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("/api/blah"), Dst: "http://localhost:8080/xxx", RedirectType: RTPerm},
			URLMapper{Server: "m.example.com", PingURL: "http://example.com/ping", ProviderID: "docker",
				SrcMatch: *regexp.MustCompile("/api/blah"), Dst: "http://localhost:8080/xxx", RedirectType: RTPerm},
		},
		{ // verify all fields are preserved when extending trailing slash routes
			URLMapper{Server: "s.example.com", PingURL: "http://example.com/ping", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("/admin/"), Dst: "http://localhost:9000/",
				KeepHost: func() *bool { b := true; return &b }(), OnlyFromIPs: []string{"192.168.1.0/24"},
				AuthUsers: []string{"user1:hash1", "user2:hash2"}, RedirectType: RTNone},
			URLMapper{Server: "s.example.com", PingURL: "http://example.com/ping", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("^/admin/(.*)"), Dst: "http://localhost:9000/$1",
				KeepHost: func() *bool { b := true; return &b }(), OnlyFromIPs: []string{"192.168.1.0/24"},
				AuthUsers: []string{"user1:hash1", "user2:hash2"}, RedirectType: RTNone},
		},
		{ // simple-extension src must preserve Timeout and Throttle
			URLMapper{Server: "t.example.com", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("/api/"), Dst: "http://upstream/",
				Timeout: 5 * time.Minute, Throttle: 7},
			URLMapper{Server: "t.example.com", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://upstream/$1",
				Timeout: 5 * time.Minute, Throttle: 7},
		},
		{ // non-extension src (already has capture group) also preserves Timeout and Throttle
			URLMapper{Server: "t.example.com", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://upstream/$1",
				Timeout: 30 * time.Second, Throttle: 3},
			URLMapper{Server: "t.example.com", ProviderID: "file",
				SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://upstream/$1",
				Timeout: 30 * time.Second, Throttle: 3},
		},
	}

	svc := &Service{}
	for i, tt := range tbl {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res := svc.extendMapper(tt.inp)
			assert.Equal(t, tt.out, res)
		})
	}
}

func TestService_redirects(t *testing.T) {
	tbl := []struct {
		inp URLMapper
		out URLMapper
	}{
		{
			URLMapper{Dst: "/blah"},
			URLMapper{Dst: "/blah", RedirectType: RTNone},
		},
		{
			URLMapper{Dst: "http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTNone},
		},
		{
			URLMapper{Dst: "@301 http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTPerm},
		},
		{
			URLMapper{Dst: "@perm http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTPerm},
		},
		{
			URLMapper{Dst: "@302 http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTTemp},
		},
		{
			URLMapper{Dst: "@tmp http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTTemp},
		},
		{
			URLMapper{Dst: "@temp http://example.com/blah"},
			URLMapper{Dst: "http://example.com/blah", RedirectType: RTTemp},
		},
		{
			URLMapper{Dst: "@blah http://example.com/blah"},
			URLMapper{Dst: "@blah http://example.com/blah", RedirectType: RTNone},
		},
	}

	svc := &Service{}
	for i, tt := range tbl {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			res := svc.redirects(tt.inp)
			assert.Equal(t, tt.out, res)
		})
	}
}

func TestService_ScheduleHealthCheck(t *testing.T) {
	randomPort := rand.Intn(10000) + 40000

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	}))
	defer ts.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	}))
	defer ts2.Close()

	wantMappers := []URLMapper{
		{SrcMatch: *regexp.MustCompile("/api/svc3/xyz"), Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker, PingURL: ts.URL},
		{SrcMatch: *regexp.MustCompile("/api/svc3/xyz"), Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker, PingURL: fmt.Sprintf("127.0.0.1:%d", randomPort)},
		{SrcMatch: *regexp.MustCompile("/api/svc3/xyz"), Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker, PingURL: ts2.URL},
	}

	p := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return wantMappers, nil
		},
	}

	svc := NewService([]Provider{p}, time.Millisecond*10)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := svc.Run(ctx)
	require.Error(t, err)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	mappers := svc.Mappers()
	assert.Len(t, mappers, 3)
	assert.Equal(t, wantMappers, mappers)

	svc.ScheduleHealthCheck(t.Context(), time.Microsecond*2)
	time.Sleep(time.Millisecond * 10)

	mappers = svc.Mappers()
	assert.False(t, mappers[0].dead)
	assert.True(t, mappers[1].dead)
	assert.False(t, mappers[2].dead)
}

func TestService_RunKeepsHealthAcrossReload(t *testing.T) {
	// a reload must keep a backend found dead excluded, and must not mark a new backend dead
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()
	oldPing, newPing := "http://127.0.0.1:8081/ping", ts.URL+"/ping"
	all := []URLMapper{
		{SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://127.0.0.1:8081/$1", ProviderID: PIDocker, PingURL: oldPing},
		{SrcMatch: *regexp.MustCompile("^/api/(.*)"), Dst: "http://127.0.0.1:8082/$1", ProviderID: PIDocker, PingURL: newPing},
	}
	var listLock sync.Mutex
	listed := 1
	events := make(chan ProviderID, 1)
	p := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID { return events },
		ListFunc: func() ([]URLMapper, error) {
			listLock.Lock()
			defer listLock.Unlock()
			return append([]URLMapper(nil), all[:listed]...), nil
		},
	}

	svc := NewService([]Provider{p}, 10*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	svc.ScheduleHealthCheck(ctx, time.Hour)
	go func() { _ = svc.Run(ctx) }()

	events <- PIDocker
	require.Eventually(t, func() bool { return len(svc.Mappers()) == 1 }, 2*time.Second, 5*time.Millisecond)
	svc.lock.Lock()
	for _, mappers := range svc.mappers {
		for i := range mappers {
			mappers[i].dead = true
		}
	}
	svc.lock.Unlock()

	listLock.Lock()
	listed = 2
	listLock.Unlock()
	events <- PIDocker
	require.Eventually(t, func() bool { return len(svc.Mappers()) == 2 }, 2*time.Second, 5*time.Millisecond)

	for _, m := range svc.Mappers() {
		if m.PingURL == oldPing {
			assert.True(t, m.dead, m.PingURL)
		}
	}
	require.Never(t, func() bool {
		for _, m := range svc.Mappers() {
			if m.PingURL == newPing && m.dead {
				return true
			}
		}
		return false
	}, 100*time.Millisecond, 5*time.Millisecond)
}

func Test_ping(t *testing.T) {
	port := rand.Intn(10000) + 40000
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	}))
	defer ts.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer ts2.Close()

	tests := []struct {
		name    string
		m       URLMapper
		wantMsg string
		wantErr bool
	}{
		{name: "test server, expected OK", m: URLMapper{PingURL: ts.URL}, wantMsg: "", wantErr: false},
		{name: "transport error, unreachable URL", m: URLMapper{PingURL: fmt.Sprintf("http://127.0.0.1:%d", port)},
			wantMsg: "failed to ping for health", wantErr: true},
		{name: "non-200 status code", m: URLMapper{PingURL: ts2.URL}, wantMsg: "failed ping status for health", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := tt.m.ping()
			if !tt.wantErr {
				require.NoError(t, err)
				assert.Equal(t, tt.wantMsg, msg)
				return
			}
			require.Error(t, err)
			assert.Contains(t, msg, tt.wantMsg)
		})
	}
}

func Test_pingRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("OK")) }))
	defer other.Close()
	otherPort := other.Listener.Addr().(*net.TCPAddr).Port

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, ok := strings.CutPrefix(r.URL.Path, "/hops/"); ok {
			left, err := strconv.Atoi(n)
			if !assert.NoError(t, err) {
				return
			}
			if left == 0 {
				_, _ = w.Write([]byte("OK"))
				return
			}
			http.Redirect(w, r, "/hops/"+strconv.Itoa(left-1), http.StatusFound)
			return
		}
		switch r.URL.Path {
		case "/other-port":
			http.Redirect(w, r, other.URL+"/ping", http.StatusFound)
		case "/other-host":
			http.Redirect(w, r, fmt.Sprintf("http://localhost:%d/ping", otherPort), http.StatusFound)
		}
	}))
	defer ts.Close()

	tbl := []struct {
		path    string
		wantErr bool
	}{
		{path: "/hops/1", wantErr: false},
		{path: "/hops/3", wantErr: false},
		{path: "/hops/4", wantErr: true},
		{path: "/other-port", wantErr: true},
		{path: "/other-host", wantErr: true},
	}
	for _, tt := range tbl {
		t.Run(tt.path, func(t *testing.T) {
			_, err := URLMapper{PingURL: ts.URL + tt.path}.ping()
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestURLMapper_checkPingRedirect(t *testing.T) {
	tbl := []struct {
		from, to string
		allowed  bool
	}{
		{from: "http://example.com/ping", to: "http://example.com:80/other", allowed: true},
		{from: "https://Example.com/ping", to: "https://example.com:443/", allowed: true},
		{from: "http://example.com/ping", to: "https://example.com/ping", allowed: false},
		{from: "http://example.com/ping", to: "http://example.com:8080/ping", allowed: false},
		{from: "http://example.com/ping", to: "http://internal.example.com/ping", allowed: false},
		{from: "http://σ.example/ping", to: "http://ς.example/ping", allowed: false},
		{from: "http://k.example/ping", to: "http://K.example/ping", allowed: false},
		{from: "http://[::A]:8080/ping", to: "http://[::a]:8080/other", allowed: true},
	}
	for _, tt := range tbl {
		t.Run(tt.from+" "+tt.to, func(t *testing.T) {
			via := httptest.NewRequest(http.MethodGet, tt.from, http.NoBody)
			req := httptest.NewRequest(http.MethodGet, tt.to, http.NoBody)
			err := URLMapper{}.checkPingRedirect(req, []*http.Request{via})
			if tt.allowed {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
}

func TestCheckHealth(t *testing.T) {
	failPingULR := "http://127.0.0.1:4321"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	}))
	defer ts.Close()

	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("OK"))
	}))
	defer ts2.Close()

	p1 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			res := make(chan ProviderID, 1)
			res <- PIFile
			return res
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/svc1/(.*)"), Dst: "http://127.0.0.1:8080/blah1/$1",
					ProviderID: PIFile, PingURL: ts.URL},
				{Server: "*", SrcMatch: *regexp.MustCompile("^/api/svc2/(.*)"),
					Dst: "http://127.0.0.2:8080/blah2/@1/abc", ProviderID: PIFile, PingURL: ts2.URL},
			}, nil
		},
	}
	p2 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return []URLMapper{
				{Server: "localhost", SrcMatch: *regexp.MustCompile("/api/svc3/xyz"),
					Dst: "http://127.0.0.3:8080/blah3/xyz", ProviderID: PIDocker, PingURL: failPingULR},
			}, nil
		},
	}

	p3 := &ProviderMock{
		EventsFunc: func(ctx context.Context) <-chan ProviderID {
			return make(chan ProviderID, 1)
		},
		ListFunc: func() ([]URLMapper, error) {
			return nil, errors.New("failed")
		},
	}

	svc := NewService([]Provider{p1, p2, p3}, time.Millisecond*50)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	_ = svc.Run(ctx)
	mappers := svc.Mappers()
	t.Logf("mappers: %v", mappers)

	res := svc.CheckHealth()
	assert.Len(t, res, 3)
	require.Error(t, res[failPingULR])
	assert.NoError(t, res[ts.URL])
	assert.NoError(t, res[ts2.URL])
}

func TestCheckHealthSharedPingURL(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		first := hits == 1
		mu.Unlock()
		if first {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer ts.Close()

	svc := matchTestService(t, []URLMapper{
		{Server: "*", SrcMatch: *regexp.MustCompile("^/a/(.*)"), Dst: "http://127.0.0.1:8080/$1", MatchType: MTProxy, PingURL: ts.URL},
		{Server: "*", SrcMatch: *regexp.MustCompile("^/b/(.*)"), Dst: "http://127.0.0.1:8081/$1", MatchType: MTProxy, PingURL: ts.URL},
	})

	res := svc.CheckHealth()
	require.Len(t, res, 1)
	require.Error(t, res[ts.URL], "a failed probe is not overwritten by a later one")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, hits, "a ping url shared by two routes is probed once")
}

func TestCheckHealthReleasesLockDuringPings(t *testing.T) {
	pinged, release := make(chan struct{}), make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(pinged)
		<-release
	}))
	defer ts.Close()

	svc := matchTestService(t, []URLMapper{{Server: "*", SrcMatch: *regexp.MustCompile("^/(.*)"),
		Dst: "http://127.0.0.1:8080/$1", MatchType: MTProxy, PingURL: ts.URL}})

	done := make(chan struct{})
	go func() {
		svc.CheckHealth()
		close(done)
	}()
	<-pinged
	locked := svc.lock.TryLock()
	if locked {
		svc.lock.Unlock()
	}
	close(release)
	<-done
	assert.True(t, locked, "route table must stay writable while pings are in flight")
}

func TestParseOnlyFrom(t *testing.T) {
	tbl := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "empty string",
			input:    "",
			expected: []string{},
		},
		{
			name:     "single IP",
			input:    "192.168.1.1",
			expected: []string{"192.168.1.1"},
		},
		{
			name:     "multiple IPs",
			input:    "192.168.1.1, 192.168.1.2, 192.168.1.3, 10.0.0.0/16",
			expected: []string{"192.168.1.1", "192.168.1.2", "192.168.1.3", "10.0.0.0/16"},
		},
		{
			name:     "multiple IPs with extra spaces",
			input:    " 192.168.1.1 , 192.168.1.2 , 192.168.1.3 ",
			expected: []string{"192.168.1.1", "192.168.1.2", "192.168.1.3"},
		},
		{
			name:     "empty elements filtered",
			input:    "192.168.1.1, , 192.168.1.2",
			expected: []string{"192.168.1.1", "192.168.1.2"},
		},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseOnlyFrom(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestParseAuth(t *testing.T) {
	tbl := []struct {
		name     string
		input    string
		expected []string
	}{
		{name: "empty string", input: "", expected: []string{}},
		{name: "single user:hash", input: "user1:$2y$05$hash1", expected: []string{"user1:$2y$05$hash1"}},
		{
			name:     "multiple users",
			input:    "user1:$2y$05$hash1, user2:$2y$05$hash2",
			expected: []string{"user1:$2y$05$hash1", "user2:$2y$05$hash2"},
		},
		{
			name:     "with extra spaces",
			input:    " user1:$2y$05$hash1 , user2:$2y$05$hash2 ",
			expected: []string{"user1:$2y$05$hash1", "user2:$2y$05$hash2"},
		},
		{
			name:     "empty elements filtered",
			input:    "user1:$2y$05$hash1, , user2:$2y$05$hash2",
			expected: []string{"user1:$2y$05$hash1", "user2:$2y$05$hash2"},
		},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseAuth(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHostName(t *testing.T) {
	tbl := []struct{ host, want string }{
		{host: "", want: ""},
		{host: "example.com", want: "example.com"},
		{host: "example.com:8080", want: "example.com"},
		{host: "example.com:", want: "example.com"},
		{host: "ADMIN.example.com:x", want: "ADMIN.example.com"},
		{host: "a.example.com:8080:9090", want: "a.example.com"},
		{host: "127.0.0.1:80", want: "127.0.0.1"},
		{host: "[::1]:8080", want: "::1"},
		{host: "[::1]", want: "::1"},
		{host: "[::1]:x", want: "::1"},
		{host: "[::1", want: "["},
	}

	for _, tt := range tbl {
		t.Run(tt.host, func(t *testing.T) {
			assert.Equal(t, tt.want, HostName(tt.host))
		})
	}
}

func TestService_MappersKeepsRouteOrder(t *testing.T) {
	// static and docker routes alternate, and a sort that isn't stable reorders equal elements once there are 13 or more
	routes := func(server string) (res []URLMapper) {
		for i := range 40 {
			provider := PIStatic
			if i%2 == 1 {
				provider = PIDocker
			}
			res = append(res, URLMapper{Server: server, SrcMatch: *regexp.MustCompile(fmt.Sprintf("^/r%02d/(.*)", i)),
				Dst: "http://127.0.0.1:8080/$1", MatchType: MTProxy, ProviderID: provider})
		}
		return res
	}
	first, second := routes("a.example.com"), routes("b.example.com")
	svc := &Service{mappers: map[string][]URLMapper{"b.example.com": second, "a.example.com": first}}

	assert.Equal(t, append(slices.Clone(first), second...), svc.Mappers())
}
