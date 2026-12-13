package consulcatalog

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/reproxy/app/discovery"
)

func TestNew(t *testing.T) {
	cc := New(&ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return nil, nil
	}}, time.Second)

	assert.IsType(t, &ConsulCatalog{}, cc)
	assert.Equal(t, time.Second, cc.refreshInterval)
}

func TestConsulCatalog_List_error(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return nil, fmt.Errorf("err1")
	}}

	cc := &ConsulCatalog{client: clientMock}

	_, err := cc.List()
	require.Error(t, err)
	assert.Equal(t, "error get services list, err1", err.Error())
}

func TestConsulCatalog_List_invalidRouteSkipsService(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{
				ServiceID:      "bad",
				ServiceName:    "bad",
				ServiceAddress: "addr1",
				ServicePort:    1000,
				Labels:         map[string]string{"reproxy.route": "^/(api"},
			},
			{
				ServiceID:      "good",
				ServiceName:    "good",
				ServiceAddress: "addr2",
				ServicePort:    2000,
				Labels:         map[string]string{"reproxy.route": "^/web/(.*)"},
			},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}

	res, err := cc.List()
	require.NoError(t, err, "a service with an invalid route should not drop the other services")
	require.Len(t, res, 1)
	assert.Equal(t, "^/web/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "http://addr2:2000/$1", res[0].Dst)
}

func TestConsulCatalog_List_keepsSameRouteOrder(t *testing.T) {
	routes := []string{"^/svc/(.*)", "^/svc/(.*)", "^/r0/(.*)", "^/svc/(.*)"}
	for i := 1; i < 10; i++ {
		routes = append(routes, fmt.Sprintf("^/r%d/(.*)", i))
	}

	services := make([]consulService, 0, len(routes))
	for i, r := range routes {
		services = append(services, consulService{ServiceID: fmt.Sprintf("id%d", i), ServiceName: fmt.Sprintf("name%d", i),
			ServiceAddress: fmt.Sprintf("addr%d", i), ServicePort: 1000 + i, Labels: map[string]string{"reproxy.route": r}})
	}
	cc := &ConsulCatalog{client: &ConsulClientMock{GetFunc: func() ([]consulService, error) { return services, nil }}}

	res, err := cc.List()
	require.NoError(t, err)
	require.Len(t, res, 13)

	dsts := []string{}
	for _, m := range res {
		if m.SrcMatch.String() == "^/svc/(.*)" {
			dsts = append(dsts, m.Dst)
		}
	}
	assert.Equal(t, []string{"http://addr0:1000/$1", "http://addr1:1001/$1", "http://addr3:1003/$1"}, dsts)
}

func TestConsulCatalog_List(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{
				ServiceID:      "id0",
				ServiceName:    "name0",
				ServiceAddress: "addr0",
				ServicePort:    1000,
				Labels:         map[string]string{"foo.bar": "baz"},
			},
			{
				ServiceID:      "id1",
				ServiceName:    "name1",
				ServiceAddress: "addr1",
				ServicePort:    1000,
				Labels:         map[string]string{"reproxy.enabled": "false"},
			},
			{
				ServiceID:      "id2",
				ServiceName:    "name2",
				ServiceAddress: "addr2",
				ServicePort:    2000,
				Labels:         map[string]string{"reproxy.enabled": "true"},
			},
			{
				ServiceID:      "id3",
				ServiceName:    "name3",
				ServiceAddress: "addr3",
				ServicePort:    3000,
				Labels: map[string]string{"reproxy.route": "^/api/123/(.*)", "reproxy.dest": "/blah/$1",
					"reproxy.server": "example.com,domain.com", "reproxy.ping": "/ping",
					"reproxy.enabled": "yes", "reproxy.remote": "127.0.0.1,  192.168.1.0/24"},
			},
			{
				ServiceID:      "id4",
				ServiceName:    "name44",
				ServiceAddress: "addr44",
				ServicePort:    4000,
				Labels:         map[string]string{"reproxy.enabled": "1"},
			},
			{
				ServiceID:      "id5",
				ServiceName:    "name5",
				ServiceAddress: "adr5",
				ServicePort:    5000,
				Labels:         map[string]string{"reproxy.enabled": "true", "reproxy.keep-host": "true"},
			},
			{
				ServiceID:      "id6",
				ServiceName:    "name6",
				ServiceAddress: "adr6",
				ServicePort:    5001,
				Labels:         map[string]string{"reproxy.enabled": "true", "reproxy.keep-host": "false"},
			},
			{
				ServiceID:      "id7",
				ServiceName:    "name7",
				ServiceAddress: "adr7",
				ServicePort:    7000,
				Labels: map[string]string{"reproxy.route": "^/secure/(.*)", "reproxy.dest": "/$1",
					"reproxy.server": "secure.example.com", "reproxy.auth": "user1:$2y$05$hash1, user2:$2y$05$hash2"},
			},
		}, nil
	}}

	cc := &ConsulCatalog{
		client: clientMock,
	}

	res, err := cc.List()
	require.NoError(t, err)
	require.Len(t, res, 7)

	// sort slice for exclude random item positions after sorting by SrtMatch in List function
	sort.Slice(res, func(i, j int) bool {
		return len(res[i].Dst+res[i].Server) > len(res[j].Dst+res[j].Server)
	})

	// res[0]: secure.example.com with auth
	assert.Equal(t, "^/secure/(.*)", res[0].SrcMatch.String())
	assert.Equal(t, "http://adr7:7000/$1", res[0].Dst)
	assert.Equal(t, "secure.example.com", res[0].Server)
	assert.Equal(t, "http://adr7:7000/ping", res[0].PingURL)
	assert.Equal(t, (*bool)(nil), res[0].KeepHost)
	assert.Equal(t, []string{}, res[0].OnlyFromIPs)
	assert.Equal(t, []string{"user1:$2y$05$hash1", "user2:$2y$05$hash2"}, res[0].AuthUsers)

	// res[1]: example.com with remote IPs
	assert.Equal(t, "^/api/123/(.*)", res[1].SrcMatch.String())
	assert.Equal(t, "http://addr3:3000/blah/$1", res[1].Dst)
	assert.Equal(t, "example.com", res[1].Server)
	assert.Equal(t, "http://addr3:3000/ping", res[1].PingURL)
	assert.Equal(t, (*bool)(nil), res[1].KeepHost)
	assert.Equal(t, []string{"127.0.0.1", "192.168.1.0/24"}, res[1].OnlyFromIPs)
	assert.Equal(t, []string{}, res[1].AuthUsers)

	// res[2]: domain.com with remote IPs
	assert.Equal(t, "^/api/123/(.*)", res[2].SrcMatch.String())
	assert.Equal(t, "http://addr3:3000/blah/$1", res[2].Dst)
	assert.Equal(t, "domain.com", res[2].Server)
	assert.Equal(t, "http://addr3:3000/ping", res[2].PingURL)
	assert.Equal(t, (*bool)(nil), res[2].KeepHost)
	assert.Equal(t, []string{"127.0.0.1", "192.168.1.0/24"}, res[2].OnlyFromIPs)
	assert.Equal(t, []string{}, res[2].AuthUsers)

	// res[3]: id44
	assert.Equal(t, "^/(.*)", res[3].SrcMatch.String())
	assert.Equal(t, "http://addr44:4000/$1", res[3].Dst)
	assert.Equal(t, "http://addr44:4000/ping", res[3].PingURL)
	assert.Equal(t, "*", res[3].Server)
	assert.Equal(t, (*bool)(nil), res[3].KeepHost)
	assert.Equal(t, []string{}, res[3].OnlyFromIPs)
	assert.Equal(t, []string{}, res[3].AuthUsers)

	// res[4]: id2
	assert.Equal(t, "^/(.*)", res[4].SrcMatch.String())
	assert.Equal(t, "http://addr2:2000/$1", res[4].Dst)
	assert.Equal(t, "http://addr2:2000/ping", res[4].PingURL)
	assert.Equal(t, "*", res[4].Server)
	assert.Equal(t, (*bool)(nil), res[4].KeepHost)
	assert.Equal(t, []string{}, res[4].OnlyFromIPs)
	assert.Equal(t, []string{}, res[4].AuthUsers)

	// res[5]: id5 with keep-host=true
	tr := true
	assert.Equal(t, "^/(.*)", res[5].SrcMatch.String())
	assert.Equal(t, "http://adr5:5000/$1", res[5].Dst)
	assert.Equal(t, "http://adr5:5000/ping", res[5].PingURL)
	assert.Equal(t, "*", res[5].Server)
	assert.Equal(t, &tr, res[5].KeepHost)
	assert.Equal(t, []string{}, res[5].AuthUsers)

	// res[6]: id6 with keep-host=false
	fa := false
	assert.Equal(t, "^/(.*)", res[6].SrcMatch.String())
	assert.Equal(t, "http://adr6:5001/$1", res[6].Dst)
	assert.Equal(t, "http://adr6:5001/ping", res[6].PingURL)
	assert.Equal(t, "*", res[6].Server)
	assert.Equal(t, &fa, res[6].KeepHost)
	assert.Equal(t, []string{}, res[6].AuthUsers)

	for i := range 7 {
		assert.False(t, res[i].ForwardHealthChecks, "route %d should not have forward-health-checks", i)
		assert.Equal(t, time.Duration(0), res[i].Timeout, "route %d should not have timeout", i)
		assert.Equal(t, 0, res[i].Throttle, "route %d should not have throttle", i)
	}
}

func TestConsulCatalog_List_enabledTagWins(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{ServiceID: "id1", ServiceName: "off-false", ServiceAddress: "off-false", ServicePort: 1000,
				Labels: map[string]string{"reproxy.enabled": "false", "reproxy.route": "^/off-false/(.*)"}},
			{ServiceID: "id2", ServiceName: "off-no", ServiceAddress: "off-no", ServicePort: 2000,
				Labels: map[string]string{"reproxy.enabled": "no", "reproxy.server": "off.example.com"}},
			{ServiceID: "id3", ServiceName: "off-zero", ServiceAddress: "off-zero", ServicePort: 3000,
				Labels: map[string]string{"reproxy.enabled": "0", "reproxy.dest": "/x/$1"}},
			{ServiceID: "id4", ServiceName: "on", ServiceAddress: "on", ServicePort: 4000,
				Labels: map[string]string{"reproxy.enabled": "true", "reproxy.route": "^/on/(.*)"}},
			{ServiceID: "id5", ServiceName: "implicit", ServiceAddress: "implicit", ServicePort: 5000,
				Labels: map[string]string{"reproxy.route": "^/implicit/(.*)"}},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}
	res, err := cc.List()
	require.NoError(t, err)

	dests := make([]string, 0, len(res))
	for _, r := range res {
		dests = append(dests, r.Dst)
	}
	assert.Contains(t, dests, "http://on:4000/$1", "reproxy.enabled=true with a route should be listed")
	assert.Contains(t, dests, "http://implicit:5000/$1", "a route tag without reproxy.enabled should be listed")
	assert.NotContains(t, dests, "http://off-false:1000/$1", "reproxy.enabled=false should win over reproxy.route")
	assert.NotContains(t, dests, "http://off-no:2000/$1", "reproxy.enabled=no should win over reproxy.server")
	assert.NotContains(t, dests, "http://off-zero:3000/x/$1", "reproxy.enabled=0 should win over reproxy.dest")
	assert.Len(t, dests, 2)
}

func TestConsulCatalog_List_portTag(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{ServiceID: "id1", ServiceName: "port", ServiceAddress: "port", ServicePort: 1000,
				Labels: map[string]string{"reproxy.route": "^/port/(.*)", "reproxy.port": "9000"}},
			{ServiceID: "id2", ServiceName: "dest-ping", ServiceAddress: "dest-ping", ServicePort: 2000,
				Labels: map[string]string{"reproxy.dest": "/x/$1", "reproxy.ping": "/health", "reproxy.port": "9001"}},
			{ServiceID: "id3", ServiceName: "not-a-number", ServiceAddress: "not-a-number", ServicePort: 3000,
				Labels: map[string]string{"reproxy.route": "^/nan/(.*)", "reproxy.port": "abc"}},
			{ServiceID: "id4", ServiceName: "zero", ServiceAddress: "zero", ServicePort: 4000,
				Labels: map[string]string{"reproxy.route": "^/zero/(.*)", "reproxy.port": "0"}},
			{ServiceID: "id5", ServiceName: "too-big", ServiceAddress: "too-big", ServicePort: 5000,
				Labels: map[string]string{"reproxy.route": "^/big/(.*)", "reproxy.port": "70000"}},
			{ServiceID: "id6", ServiceName: "port-only", ServiceAddress: "port-only", ServicePort: 6000,
				Labels: map[string]string{"reproxy.port": "9002"}},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}
	res, err := cc.List()
	require.NoError(t, err)

	dests := make([]string, 0, len(res))
	pings := make([]string, 0, len(res))
	for _, r := range res {
		dests = append(dests, r.Dst)
		pings = append(pings, r.PingURL)
	}
	assert.ElementsMatch(t, []string{
		"http://port:9000/$1",
		"http://dest-ping:9001/x/$1",
		"http://not-a-number:3000/$1",
		"http://zero:4000/$1",
		"http://too-big:5000/$1",
	}, dests, "reproxy.port should set the destination port, an invalid value should keep the service port")
	assert.ElementsMatch(t, []string{
		"http://port:9000/ping",
		"http://dest-ping:9001/health",
		"http://not-a-number:3000/ping",
		"http://zero:4000/ping",
		"http://too-big:5000/ping",
	}, pings, "reproxy.port should set the ping port, an invalid value should keep the service port")
}

func TestConsulCatalog_List_ipv6Address(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{ServiceID: "id1", ServiceName: "default", ServiceAddress: "2001:db8::5", ServicePort: 8080,
				Labels: map[string]string{"reproxy.route": "^/v6/(.*)"}},
			{ServiceID: "id2", ServiceName: "dest-ping", ServiceAddress: "2001:db8::6", ServicePort: 9090,
				Labels: map[string]string{"reproxy.dest": "/x/$1", "reproxy.ping": "/health"}},
			{ServiceID: "id3", ServiceName: "bracketed", ServiceAddress: "[2001:db8::7]", ServicePort: 7070,
				Labels: map[string]string{"reproxy.route": "^/bracketed/(.*)"}},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}
	res, err := cc.List()
	require.NoError(t, err)
	require.Len(t, res, 3)

	assert.Equal(t, "http://[2001:db8::7]:7070/$1", res[0].Dst)
	assert.Equal(t, "http://[2001:db8::7]:7070/ping", res[0].PingURL)
	res = res[1:]
	assert.Equal(t, "http://[2001:db8::5]:8080/$1", res[0].Dst)
	assert.Equal(t, "http://[2001:db8::5]:8080/ping", res[0].PingURL)
	assert.Equal(t, "http://[2001:db8::6]:9090/x/$1", res[1].Dst)
	assert.Equal(t, "http://[2001:db8::6]:9090/health", res[1].PingURL)
}

func TestConsulCatalog_ListForwardHealthChecks(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{
				ServiceID:      "fhc1",
				ServiceName:    "fhcService",
				ServiceAddress: "addr-fhc",
				ServicePort:    9000,
				Labels: map[string]string{
					"reproxy.enabled":               "true",
					"reproxy.server":                "fhc.example.com",
					"reproxy.forward-health-checks": "true",
				},
			},
			{
				ServiceID:      "nofhc",
				ServiceName:    "noFhcService",
				ServiceAddress: "addr-nofhc",
				ServicePort:    9001,
				Labels: map[string]string{
					"reproxy.enabled": "true",
				},
			},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}
	res, err := cc.List()
	require.NoError(t, err)
	require.Len(t, res, 2)

	fhcByServer := map[string]bool{}
	for _, r := range res {
		fhcByServer[r.Server] = r.ForwardHealthChecks
	}
	assert.True(t, fhcByServer["fhc.example.com"])
	assert.False(t, fhcByServer["*"])
}

func TestConsulCatalog_ListTimeoutThrottle(t *testing.T) {
	clientMock := &ConsulClientMock{GetFunc: func() ([]consulService, error) {
		return []consulService{
			{
				ServiceID:      "valid",
				ServiceName:    "valid",
				ServiceAddress: "addr-v",
				ServicePort:    9000,
				Labels: map[string]string{
					"reproxy.enabled":  "true",
					"reproxy.server":   "v.example.com",
					"reproxy.timeout":  "5m",
					"reproxy.throttle": "10",
				},
			},
			{
				ServiceID:      "bad-dur",
				ServiceName:    "bad-dur",
				ServiceAddress: "addr-bd",
				ServicePort:    9001,
				Labels: map[string]string{
					"reproxy.enabled": "true",
					"reproxy.server":  "bd.example.com",
					"reproxy.timeout": "not-a-duration",
				},
			},
			{
				ServiceID:      "neg-dur",
				ServiceName:    "neg-dur",
				ServiceAddress: "addr-nd",
				ServicePort:    9002,
				Labels: map[string]string{
					"reproxy.enabled": "true",
					"reproxy.server":  "nd.example.com",
					"reproxy.timeout": "-5s",
				},
			},
			{
				ServiceID:      "bad-thr",
				ServiceName:    "bad-thr",
				ServiceAddress: "addr-bt",
				ServicePort:    9003,
				Labels: map[string]string{
					"reproxy.enabled":  "true",
					"reproxy.server":   "bt.example.com",
					"reproxy.throttle": "not-a-number",
				},
			},
			{
				ServiceID:      "neg-thr",
				ServiceName:    "neg-thr",
				ServiceAddress: "addr-nt",
				ServicePort:    9004,
				Labels: map[string]string{
					"reproxy.enabled":  "true",
					"reproxy.server":   "nt.example.com",
					"reproxy.throttle": "-1",
				},
			},
			{
				ServiceID:      "empty",
				ServiceName:    "empty",
				ServiceAddress: "addr-e",
				ServicePort:    9005,
				Labels: map[string]string{
					"reproxy.enabled":  "true",
					"reproxy.server":   "e.example.com",
					"reproxy.timeout":  "",
					"reproxy.throttle": "",
				},
			},
			{
				ServiceID:      "none",
				ServiceName:    "none",
				ServiceAddress: "addr-n",
				ServicePort:    9006,
				Labels: map[string]string{
					"reproxy.enabled": "true",
					"reproxy.server":  "n.example.com",
				},
			},
		}, nil
	}}

	cc := &ConsulCatalog{client: clientMock}
	res, err := cc.List()
	require.NoError(t, err)
	require.Len(t, res, 7)

	byServer := map[string]discovery.URLMapper{}
	for _, r := range res {
		byServer[r.Server] = r
	}

	assert.Equal(t, 5*time.Minute, byServer["v.example.com"].Timeout)
	assert.Equal(t, 10, byServer["v.example.com"].Throttle)

	assert.Equal(t, time.Duration(0), byServer["bd.example.com"].Timeout)
	assert.Equal(t, 0, byServer["bd.example.com"].Throttle)

	assert.Equal(t, time.Duration(0), byServer["nd.example.com"].Timeout)

	assert.Equal(t, 0, byServer["bt.example.com"].Throttle)
	assert.Equal(t, 0, byServer["nt.example.com"].Throttle)

	assert.Equal(t, time.Duration(0), byServer["e.example.com"].Timeout)
	assert.Equal(t, 0, byServer["e.example.com"].Throttle)

	assert.Equal(t, time.Duration(0), byServer["n.example.com"].Timeout)
	assert.Equal(t, 0, byServer["n.example.com"].Throttle)
}

func TestConsulCatalog_serviceListWasChanged(t *testing.T) {
	svc := func(id, addr string, port int, labels map[string]string) consulService {
		return consulService{ServiceID: id, ServiceAddress: addr, ServicePort: port, Labels: labels}
	}
	open := map[string]string{"reproxy.enabled": "true"}
	locked := map[string]string{"reproxy.enabled": "true", "reproxy.remote": "10.9.9.9"}
	tests := []struct {
		name     string
		prev     []consulService
		services []consulService
		want     bool
	}{
		{name: "empty, not changed", prev: []consulService{}, services: []consulService{}, want: false},
		{name: "not changed", prev: []consulService{{ServiceID: "1"}, {ServiceID: "2"}, {ServiceID: "3"}},
			services: []consulService{{ServiceID: "1"}, {ServiceID: "3"}, {ServiceID: "2"}}, want: false},
		{name: "changed", prev: []consulService{{ServiceID: "1"}, {ServiceID: "2"}, {ServiceID: "3"}},
			services: []consulService{{ServiceID: "1"}, {ServiceID: "100"}, {ServiceID: "2"}}, want: true},
		{name: "new service, changed", prev: []consulService{{ServiceID: "1"}, {ServiceID: "2"}, {ServiceID: "3"}},
			services: []consulService{{ServiceID: "1"}, {ServiceID: "3"}, {ServiceID: "2"}, {ServiceID: "4"}}, want: true},
		{name: "remove service, changed", prev: []consulService{{ServiceID: "1"}, {ServiceID: "2"}, {ServiceID: "3"}},
			services: []consulService{{ServiceID: "1"}, {ServiceID: "3"}}, want: true},
		{name: "labels changed", prev: []consulService{svc("1", "10.0.0.1", 80, open)},
			services: []consulService{svc("1", "10.0.0.1", 80, locked)}, want: true},
		{name: "address changed", prev: []consulService{svc("1", "10.0.0.1", 80, open)},
			services: []consulService{svc("1", "10.0.0.2", 80, open)}, want: true},
		{name: "port changed", prev: []consulService{svc("1", "10.0.0.1", 80, open)},
			services: []consulService{svc("1", "10.0.0.1", 81, open)}, want: true},
		{name: "same id on two nodes, one changed",
			prev:     []consulService{svc("1", "10.0.0.1", 80, open), svc("1", "10.0.0.2", 80, open)},
			services: []consulService{svc("1", "10.0.0.1", 80, open), svc("1", "10.0.0.1", 80, open)}, want: true},
		{name: "labels in another order, not changed", prev: []consulService{svc("1", "10.0.0.1", 80, locked)},
			services: []consulService{svc("1", "10.0.0.1", 80,
				map[string]string{"reproxy.remote": "10.9.9.9", "reproxy.enabled": "true"})}, want: false},
		{name: "labels with the same unquoted display", prev: []consulService{svc("1", "", 0, map[string]string{"a": "1 b:2"})},
			services: []consulService{svc("1", "", 0, map[string]string{"a": "1", "b": "2"})}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cc := New(nil, time.Second)
			cc.updateServices(tt.prev)
			assert.Equal(t, tt.want, cc.serviceListWasChanged(tt.services))
		})
	}
}

func TestConsulCatalog_updateServices(t *testing.T) {
	cc := New(nil, time.Second)
	cc.updateServices([]consulService{{ServiceID: "3"}, {ServiceID: "100"}})
	cc.updateServices([]consulService{{ServiceID: "1"}, {ServiceID: "2"}, {ServiceID: "3"}})
	assert.False(t, cc.serviceListWasChanged([]consulService{{ServiceID: "2"}, {ServiceID: "1"}, {ServiceID: "3"}}))
	assert.True(t, cc.serviceListWasChanged([]consulService{{ServiceID: "3"}, {ServiceID: "100"}}))
}

func TestConsulCatalog_checkUpdates_http_error(t *testing.T) {
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			return nil, fmt.Errorf("err1")
		},
	}
	cc := &ConsulCatalog{
		client: clientMock,
	}

	err := cc.checkUpdates(context.Background(), nil)
	require.Error(t, err)
	assert.Equal(t, "unable to get services list, err1", err.Error())
}

func TestConsulCatalog_checkUpdates_not_changed(t *testing.T) {
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			return nil, nil
		},
	}
	cc := New(clientMock, time.Second)

	err := cc.checkUpdates(context.Background(), nil)
	require.NoError(t, err)

	assert.Empty(t, cc.list)
}

func TestConsulCatalog_checkUpdates_changed(t *testing.T) {
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			return []consulService{{ServiceID: "1"}}, nil
		},
	}
	cc := New(clientMock, time.Second)
	cc.updateServices([]consulService{{ServiceID: "2"}})

	ch := make(chan discovery.ProviderID, 1)

	err := cc.checkUpdates(context.Background(), ch)
	require.NoError(t, err)

	assert.Equal(t, discovery.PIConsulCatalog, <-ch)
	assert.False(t, cc.serviceListWasChanged([]consulService{{ServiceID: "1"}}))
}

func TestConsulCatalog_checkUpdates_retryAfterListError(t *testing.T) {
	fail := false
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			if fail {
				return nil, fmt.Errorf("consul unavailable")
			}
			return []consulService{{ServiceID: "1", Labels: map[string]string{"reproxy.route": "/api/(.*)"}}}, nil
		},
	}
	cc := New(clientMock, time.Second)
	ch := make(chan discovery.ProviderID, 1)

	require.NoError(t, cc.checkUpdates(context.Background(), ch))
	assert.Equal(t, discovery.PIConsulCatalog, <-ch)

	fail = true
	_, err := cc.List()
	require.Error(t, err)

	fail = false
	require.NoError(t, cc.checkUpdates(context.Background(), ch))
	require.Len(t, ch, 1, "a failed list is retried with the catalog unchanged")
	assert.Equal(t, discovery.PIConsulCatalog, <-ch)

	require.NoError(t, cc.checkUpdates(context.Background(), ch))
	assert.Empty(t, ch, "one retry per failed list")
}

func TestConsulCatalog_checkUpdates_canceled(t *testing.T) {
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			return []consulService{{ServiceID: "1"}}, nil
		},
	}
	cc := New(clientMock, time.Second)
	cc.updateServices([]consulService{{ServiceID: "2"}})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // canceled before the send, unbuffered channel has no reader

	ch := make(chan discovery.ProviderID) // unbuffered, would block forever without ctx guard
	done := make(chan error, 1)
	go func() { done <- cc.checkUpdates(ctx, ch) }()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("checkUpdates blocked on send despite canceled context")
	}
}

func TestConsulCatalog_Events(t *testing.T) {
	clientMock := &ConsulClientMock{
		GetFunc: func() ([]consulService, error) {
			return []consulService{
				{
					ServiceID: "1",
					Labels:    map[string]string{"reproxy.enabled": "1"},
				},
			}, nil
		},
	}
	cc := New(clientMock, time.Millisecond)
	cc.updateServices([]consulService{{ServiceID: "2"}})

	ch := cc.Events(t.Context())

	var s discovery.ProviderID

	select {
	case s = <-ch:
	case <-time.After(time.Millisecond * 5):
		t.Fatal("not received event")
		return
	}

	assert.Equal(t, discovery.PIConsulCatalog, s)

	list, err := cc.List()
	require.NoError(t, err)
	assert.Len(t, list, 1)
}
