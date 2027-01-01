// Package discovery provides a common interface for all providers and Match to
// transform source to destination URL.
// Run func starts event loop checking all providers and retrieving lists of rules.
// All lists combined into a merged one.
package discovery

import (
	"container/list"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	log "github.com/go-pkgz/lgr"
)

//go:generate moq -out provider_mock.go -fmt goimports . Provider

// Service implements discovery with multiple providers and url matcher
type Service struct {
	providers     []Provider
	mappers       map[string][]URLMapper
	mappersCache  map[string]*list.Element
	cacheOrder    *list.List
	serverRegexps map[string]*regexp.Regexp
	serverOrder   []string // non-default server keys, longest first, so overlapping patterns resolve the same way
	lock          sync.RWMutex
	// cacheLock guards mappersCache on the lazy read/write path in findMatchingMappers, which runs under
	// lock.RLock; the wholesale cache reset in Run runs under the exclusive lock.Lock and so needs no cacheLock
	cacheLock sync.RWMutex
	interval  time.Duration
}

const mappersCacheCapacity = 1024

type mapperCacheEntry struct {
	server  string
	mappers []URLMapper
}

// URLMapper contains all info about source and destination routes
type URLMapper struct {
	Server              string
	SrcMatch            regexp.Regexp
	Dst                 string
	ProviderID          ProviderID
	PingURL             string
	MatchType           MatchType
	RedirectType        RedirectType
	KeepHost            *bool
	ForwardHealthChecks bool
	OnlyFromIPs         []string
	AuthUsers           []string      // basic auth credentials as user:bcrypt_hash pairs
	Timeout             time.Duration // per-route request timeout, 0 = use global
	Throttle            int           // per-route req/sec per user, 0 = use global throttle.user

	AssetsLocation string // local FS root location
	AssetsWebRoot  string // web root location
	AssetsSPA      bool   // spa mode, redirect to webroot/index.html on not found

	dead bool
}

// Matches returns result of url mapping. May have multiple routes. Lack of any routes means no match was wound
type Matches struct {
	MatchType MatchType
	Routes    []MatchedRoute
}

// MatchedRoute contains a single match used to produce multi-matched Matches
type MatchedRoute struct {
	Destination string
	Alive       bool
	Mapper      URLMapper
	HostChanged bool // text from the request path altered the host the route is configured with
}

// Provider defines sources of mappers
type Provider interface {
	Events(ctx context.Context) (res <-chan ProviderID)
	List() (res []URLMapper, err error)
}

// ProviderID holds provider identifier to emulate enum of them
type ProviderID string

// enum of all provider ids
const (
	PIDocker        ProviderID = "docker"
	PIStatic        ProviderID = "static"
	PIFile          ProviderID = "file"
	PIConsulCatalog ProviderID = "consul-catalog"
)

var reGroup = regexp.MustCompile(`(^.*)/\(.*\)`) // capture regex group lil (anything) from src like /blah/foo/(.*)

var reHostToken = regexp.MustCompile(`\$\{host\.\d+\}|\$\{host\}|\$host`)

// reHostPiece splits the host of a destination to host tokens, route groups and the text between them
var reHostPiece = regexp.MustCompile(reHostToken.String() + `|\$\w+|\$\{\w+\}|[^$]+|\$`)

var reScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// MatchType defines the type of mapper (rule)
type MatchType int

// enum of all match types
const (
	MTProxy MatchType = iota
	MTStatic
)

func (m MatchType) String() string {
	switch m {
	case MTProxy:
		return "proxy"
	case MTStatic:
		return "static"
	default:
		return "unknown"
	}
}

// RedirectType defines types of redirects
type RedirectType int

// enum of all redirect types
const (
	RTNone RedirectType = 0
	RTPerm RedirectType = 301
	RTTemp RedirectType = 302
)

// NewService makes service with given providers
func NewService(providers []Provider, interval time.Duration) *Service {
	return &Service{providers: providers, interval: interval}
}

// Run runs blocking loop getting events from all providers
// and updating all mappers on each event
func (s *Service) Run(ctx context.Context) error {

	evChs := make([]<-chan ProviderID, 0, len(s.providers))
	for _, p := range s.providers {
		evChs = append(evChs, p.Events(ctx))
	}
	ch := s.mergeEvents(ctx, evChs...)
	var evRecv bool
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("discovery service interrupted: %w", ctx.Err())
		case ev := <-ch:
			log.Printf("[DEBUG] new update event received, %s", ev)
			evRecv = true
		case <-time.After(s.interval):
			if !evRecv {
				continue
			}
			evRecv = false
			lst := s.mergeLists()
			for _, m := range lst {
				onlyFrom := ""
				if len(m.OnlyFromIPs) > 0 {
					onlyFrom = fmt.Sprintf(" +[%v]", strings.Join(m.OnlyFromIPs, ",")) // show onlyFrom if set
				}
				if m.MatchType == MTProxy {
					log.Printf("[INFO] proxy  %s: %s %s -> %s%s", m.ProviderID, m.Server, m.SrcMatch.String(), m.Dst, onlyFrom)
				}
				if m.MatchType == MTStatic {
					log.Printf("[INFO] assets %s: %s %s -> %s%s", m.ProviderID, m.Server, m.AssetsWebRoot,
						m.AssetsLocation, onlyFrom)
				}
			}
			s.lock.Lock()
			// keep backends found dead excluded until the health check passes them
			deadPings := map[string]bool{}
			for _, mappers := range s.mappers {
				for _, m := range mappers {
					if m.PingURL != "" && m.dead {
						deadPings[m.PingURL] = true
					}
				}
			}
			s.mappers = make(map[string][]URLMapper)
			s.mappersCache = make(map[string]*list.Element)
			s.cacheOrder = list.New()
			s.serverRegexps = make(map[string]*regexp.Regexp)
			s.serverOrder = nil
			for _, m := range lst {
				if m.PingURL != "" && deadPings[m.PingURL] {
					m.dead = true
				}
				s.mappers[m.Server] = append(s.mappers[m.Server], m)
			}
			for server := range s.mappers {
				if isDefaultServer(server) {
					continue
				}
				s.serverOrder = append(s.serverOrder, server)
				if strings.HasPrefix(server, "*.") {
					continue
				}
				re, err := regexp.Compile(server)
				if err != nil {
					log.Printf("[WARN] invalid regexp %s: %s", server, err)
					continue
				}
				s.serverRegexps[server] = re
			}
			sort.Slice(s.serverOrder, func(i, j int) bool {
				if len(s.serverOrder[i]) != len(s.serverOrder[j]) {
					return len(s.serverOrder[i]) > len(s.serverOrder[j])
				}
				return s.serverOrder[i] < s.serverOrder[j]
			})
			s.lock.Unlock()
		}
	}
}

// isDefaultServer reports whether server is the catch-all/default server key ("*" or "")
func isDefaultServer(server string) bool {
	return server == "*" || server == ""
}

// HostName returns the server name of a Host header value: a bracketed IPv6 literal without brackets
// and port, anything else up to the first colon. url.URL.Hostname keeps a non-numeric port such as
// "admin.example.com:x" in the name, which would miss its exact or wildcard server.
func HostName(host string) string {
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end > 0 {
			return host[1:end]
		}
	}
	name, _, _ := strings.Cut(host, ":")
	return name
}

// hasConcreteRoute reports whether any route is served by a concrete (non-default) server
func hasConcreteRoute(routes []MatchedRoute) bool {
	for _, r := range routes {
		if !isDefaultServer(r.Mapper.Server) {
			return true
		}
	}
	return false
}

// Match url to all mappers. Returns Matches with potentially multiple destinations for MTProxy.
// For MTStatic always a single match because fail-over doesn't supported for assets
func (s *Service) Match(srv, src string) (res Matches) {

	// if the match returns both default (catch-all) and concrete server routes, drop the default ones as the
	// concrete server is a better match. if every matched route is on the default server keep them all, multiple
	// routes for the same source on the catch-all server is a legit load-balancing setup.
	dropDefaultsIfConcrete := func(routes []MatchedRoute) []MatchedRoute {
		if len(routes) <= 1 {
			return routes
		}
		concrete := make([]MatchedRoute, 0, len(routes))
		for _, r := range routes {
			if !isDefaultServer(r.Mapper.Server) {
				concrete = append(concrete, r)
			}
		}
		if len(concrete) > 0 && len(concrete) < len(routes) {
			return concrete
		}
		return routes
	}

	s.lock.RLock()
	defer s.lock.RUnlock()

	lastSrcMatch := ""
	for _, srvName := range []string{srv, "*", ""} {
		for _, m := range s.findMatchingMappers(srvName) {

			// if the first match found and the next src match is not identical we can stop as src match regexes presorted.
			// filter default routes here too, this early return otherwise bypasses the post-loop dedup below
			if len(res.Routes) > 0 && m.SrcMatch.String() != lastSrcMatch {
				res.Routes = dropDefaultsIfConcrete(res.Routes)
				return res
			}

			switch m.MatchType {
			case MTProxy:
				dest := s.replaceHost(m.Dst, srv, m.Server) // host tokens first, before regex match
				dest = m.SrcMatch.ReplaceAllString(src, dest)
				if src != dest { // regex matched because dest changed after replacement
					lastSrcMatch = m.SrcMatch.String()
					res.MatchType = MTProxy
					res.Routes = append(res.Routes, MatchedRoute{Destination: dest, Alive: m.IsAlive(), Mapper: m,
						HostChanged: s.hostChanged(&m.SrcMatch, src, m.Dst, dest)})
				}
			case MTStatic:
				// src is the escaped request path, so compare it with the escaped form of the root
				root := (&url.URL{Path: m.AssetsWebRoot}).EscapedPath()
				wr := root
				if wr != "/" {
					wr += "/"
				}
				if src == root || strings.HasPrefix(src, wr) {
					// a default-server assets route must not override a concrete server match found in
					// an earlier bucket; return the concrete match instead of appending the catch-all
					// assets (this branch returns directly and would otherwise skip the dedup below)
					if isDefaultServer(m.Server) && hasConcreteRoute(res.Routes) {
						res.Routes = dropDefaultsIfConcrete(res.Routes)
						return res
					}
					res.MatchType = MTStatic
					destSfx := ":norm"
					if m.AssetsSPA {
						destSfx = ":spa"
					}
					res.Routes = append(res.Routes, MatchedRoute{
						Destination: m.AssetsWebRoot + ":" + m.AssetsLocation + destSfx, Alive: true, Mapper: m})
					return res
				}
			}
		}
	}

	res.Routes = dropDefaultsIfConcrete(res.Routes)
	return res
}

// replaceHost replaces $host and ${host} in dest with srv, and ${host.N} with group N of the server
// regex matched against srv. A missing group gives an empty string, and so does any group of an exact,
// *.x.com or default server, as those have no groups. caller must hold s.lock.RLock.
func (s *Service) replaceHost(dest, srv, server string) string {
	if !strings.Contains(dest, "$host") && !strings.Contains(dest, "${host") {
		return dest
	}
	var groups []string
	if re, ok := s.serverRegexps[server]; ok && strings.Contains(dest, "${host.") {
		groups = re.FindStringSubmatch(srv)
	}
	// single pass so inserted host text is never rescanned; $ escaped as the result is expanded next
	return reHostToken.ReplaceAllStringFunc(dest, func(token string) string {
		val := srv
		if strings.HasPrefix(token, "${host.") {
			val = ""
			n, err := strconv.Atoi(token[len("${host.") : len(token)-1])
			if err == nil && n >= 1 && n < len(groups) {
				val = groups[n]
			}
		}
		return strings.ReplaceAll(val, "$", "$$")
	})
}

// hostChanged reports whether text from the request path alters the host configured in dst, given dest, the
// expansion of dst for src. Without a slash after the host, as in ^/api -> http://backend, the rest of the
// path joins it, and /api@other or /api.other.com would go to another server. A group may still pick the
// host when the configured text before it is incomplete, as in http://svc-$1 or http://$1.internal/$2. Of
// adjacent groups only the first one may, so $2 of http://svc-$1$2 has to be empty or start with a slash.
// When a group or ${host.N} picked the host, a path can't start before the configured text that follows:
// http://$1$2.internal would go to any server. In http://backend$1.html it can, the host is already set.
// It looks at dst before host substitution, as a client can end its Host with a dot to look incomplete.
func (s *Service) hostChanged(re *regexp.Regexp, src, dst, dest string) bool {
	scheme, host, ok := strings.Cut(dst, "//")
	if !ok || strings.Contains(scheme, "/") { // relative redirect or a scheme without a host
		return strings.HasPrefix(dest, "//") || reScheme.MatchString(dest) && !reScheme.MatchString(dst)
	}
	loc := re.FindStringSubmatchIndex(src)
	if len(loc) == 0 || loc[0] > 0 { // dest starts with a part of the path, so it has no host at all
		return false
	}
	if _, after, _ := strings.Cut(dest, "//"); strings.HasPrefix(after, "/") {
		return true // no host left, and browsers open https:///other.com as https://other.com
	}
	rest := src[loc[1]:] // the unmatched part of the path follows dst
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host, rest = host[:i], ""
	}

	complete := false // the host needs nothing from the path
	picked := false   // the host so far ends with what a group or ${host.N} gave, not with configured text
	ended := false    // the path started after a picked host, as foo/bar does in http://svc-$1
	for _, piece := range reHostPiece.FindAllString(host, -1) {
		token := reHostToken.MatchString(piece)
		if token || piece[0] != '$' {
			if ended {
				return true // the configured end of the host became a part of the path
			}
			complete = token || !strings.ContainsAny(piece[len(piece)-1:], ".-_:")
			if strings.HasPrefix(piece, "${host.") {
				picked = true
			} else if complete {
				picked = false
			}
			continue
		}
		picks := !complete
		complete = true // even after an empty group, as the client decides whether it is empty
		text := string(re.ExpandString(nil, piece, src, loc))
		if text == "" || ended {
			continue
		}
		name, _, slash := strings.Cut(text, "/")
		if name == "" && !picked {
			return false // the path starts here
		}
		if name != "" && !picks || strings.Contains(name, "@") {
			return true
		}
		picked, ended = true, slash
	}
	return !ended && rest != "" && rest[0] != '/' // unlike a group, the rest never picks the host
}

// findMatchingMappers resolves srvName to its mappers. caller must hold s.lock.RLock for the s.mappers
// access (Match does); mappersCache is guarded internally by s.cacheLock.
func (s *Service) findMatchingMappers(srvName string) []URLMapper {
	// strict match - for backward compatibility
	if mappers, isStrictMatch := s.mappers[srvName]; isStrictMatch {
		return mappers
	}

	// a host matching several patterns resolves to the longest key: the route policy (auth, allowlist) comes
	// with the mappers, so it must not depend on which request filled the cache
	cachedMapper, isCached := s.cachedMappers(srvName)
	if isCached {
		return cachedMapper
	}

	// host names are case-insensitive and "example.com." is the same host as "example.com", so such a
	// spelling must still hit its exact server before any wildcard or regex server can claim it
	host := strings.TrimSuffix(srvName, ".")
	for _, mapperServer := range s.serverOrder {
		if strings.EqualFold(strings.TrimSuffix(mapperServer, "."), host) {
			mapper := s.mappers[mapperServer]
			s.cacheMappers(srvName, mapper)
			return mapper
		}
	}

	for _, mapperServer := range s.serverOrder {
		mapper := s.mappers[mapperServer]
		// handle *.example.com simple patterns
		if strings.HasPrefix(mapperServer, "*.") {
			domainPattern := strings.ToLower(strings.TrimSuffix(mapperServer[1:], ".")) // strip the '*'
			if strings.HasSuffix(strings.ToLower(host), domainPattern) {
				s.cacheMappers(srvName, mapper)
				return mapper
			}
			continue
		}

		re, ok := s.serverRegexps[mapperServer]
		if !ok {
			continue
		}

		if re.MatchString(srvName) {
			s.cacheMappers(srvName, mapper)
			return mapper
		}
	}

	return nil
}

func (s *Service) cachedMappers(server string) ([]URLMapper, bool) {
	s.cacheLock.Lock()
	defer s.cacheLock.Unlock()

	elem, ok := s.mappersCache[server]
	if !ok {
		return nil, false
	}
	s.cacheOrder.MoveToFront(elem)
	return elem.Value.(mapperCacheEntry).mappers, true
}

func (s *Service) cacheMappers(server string, mappers []URLMapper) {
	s.cacheLock.Lock()
	defer s.cacheLock.Unlock()

	if elem, ok := s.mappersCache[server]; ok {
		entry := elem.Value.(mapperCacheEntry)
		entry.mappers = mappers
		elem.Value = entry
		s.cacheOrder.MoveToFront(elem)
		return
	}
	elem := s.cacheOrder.PushFront(mapperCacheEntry{server: server, mappers: mappers})
	s.mappersCache[server] = elem
	if s.cacheOrder.Len() <= mappersCacheCapacity {
		return
	}
	oldest := s.cacheOrder.Back()
	delete(s.mappersCache, oldest.Value.(mapperCacheEntry).server)
	s.cacheOrder.Remove(oldest)
}

// ScheduleHealthCheck starts background loop with health-check
func (s *Service) ScheduleHealthCheck(ctx context.Context, interval time.Duration) {
	log.Printf("health-check scheduled every %s", interval)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				pingErrs := s.CheckHealth()

				s.lock.Lock()
				for _, mappers := range s.mappers {
					for i := range mappers {
						if err, ok := pingErrs[mappers[i].PingURL]; ok {
							mappers[i].dead = false
							if err != nil {
								mappers[i].dead = true
							}
						}
					}
				}
				s.lock.Unlock()
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Servers return list of all servers, skips "*" (catch-all/default)
func (s *Service) Servers() (servers []string) {
	s.lock.RLock()
	defer s.lock.RUnlock()
	for key, ms := range s.mappers {
		if isDefaultServer(key) {
			continue
		}
		for _, m := range ms {
			servers = append(servers, m.Server)
		}
	}
	sort.Strings(servers)
	return servers
}

// Mappers return list of all mappers sorted by server, routes of a server keep the order they are matched in
func (s *Service) Mappers() (mappers []URLMapper) {
	s.lock.RLock()
	defer s.lock.RUnlock()
	for _, m := range s.mappers {
		mappers = append(mappers, m...)
	}
	sort.SliceStable(mappers, func(i, j int) bool {
		return mappers[i].Server < mappers[j].Server
	})
	return mappers
}

// CheckHealth starts health-check for service's mappers
func (s *Service) CheckHealth() (pingResult map[string]error) {
	// pings run without the lock, a slow backend would otherwise hold off route reloads
	// one probe per url: results are keyed by it, and a second probe could replace a failure with a success
	s.lock.RLock()
	var toPing []URLMapper
	seen := map[string]bool{}
	for _, mappers := range s.mappers {
		for _, m := range mappers {
			if m.MatchType == MTProxy && m.PingURL != "" && !seen[m.PingURL] {
				seen[m.PingURL] = true
				toPing = append(toPing, m)
			}
		}
	}
	s.lock.RUnlock()

	const concurrent = 8
	sema := make(chan struct{}, concurrent) // limit health check to 8 concurrent calls

	// runs pings in parallel
	type pingError struct {
		pingURL string
		err     error
	}
	outCh := make(chan pingError, concurrent)

	var wg sync.WaitGroup
	for _, m := range toPing {
		wg.Add(1)
		go func(m URLMapper) {
			sema <- struct{}{}
			defer func() {
				<-sema
				wg.Done()
			}()

			errMsg, err := m.ping()
			if err != nil {
				log.Printf("[DEBUG] %s", errMsg)
			}
			outCh <- pingError{m.PingURL, err}
		}(m)
	}

	go func() {
		wg.Wait()
		close(outCh)
	}()

	pingResult = make(map[string]error)
	for res := range outCh {
		pingResult[res.pingURL] = res.err
	}

	return pingResult
}

func (s *Service) mergeLists() (res []URLMapper) {
	for _, p := range s.providers {
		lst, err := p.List()
		if err != nil {
			log.Printf("[DEBUG] can't get list for %T, %v", p, err)
			continue
		}
		for i := range lst {
			lst[i] = s.redirects(lst[i])
			lst[i] = s.extendMapper(lst[i])
		}
		res = append(res, lst...)
	}

	// prioritize longer rules first, stable to keep same-source rules in provider order and each
	// provider's own order, which decides the failover primary
	sort.SliceStable(res, func(i, j int) bool {

		src1 := reGroup.ReplaceAllString(res[i].SrcMatch.String(), "$1")
		src2 := reGroup.ReplaceAllString(res[j].SrcMatch.String(), "$1")

		// sort by len first, to make longer matches first
		if len(src1) != len(src2) {
			return len(src1) > len(src2)
		}
		// if len identical sort by SrcMatch string to keep same SrcMatch grouped together
		return res[i].SrcMatch.String() < res[j].SrcMatch.String()
	})

	// sort to put assets down in the list, stable to keep the longest-first order from above
	sort.SliceStable(res, func(i, j int) bool {
		return res[i].MatchType < res[j].MatchType
	})

	return res
}

// extendMapper from /something/blah->http://example.com/api to ^/something/blah/(.*)->http://example.com/api/$1
// also substitutes @ in dest by $. The reason for this substitution - some providers, for example docker
// treat $ in a special way for variable substitution and user has to escape $, like this reproxy.dest: '/$$1'
// It can be simplified with @, i.e. reproxy.dest: '/@1'
func (s *Service) extendMapper(m URLMapper) URLMapper {

	src := m.SrcMatch.String()
	m.Dst = strings.ReplaceAll(m.Dst, "@", "$") // allow group defined as @n instead of $n (yaml friendly)

	// static match with assets uses AssetsWebRoot and AssetsLocation
	if m.MatchType == MTStatic && m.AssetsWebRoot != "" && m.AssetsLocation != "" {
		if m.AssetsWebRoot != "/" {
			m.AssetsWebRoot = strings.TrimSuffix(m.AssetsWebRoot, "/")
		}
		m.AssetsLocation = strings.TrimSuffix(m.AssetsLocation, "/") + "/"
	}

	// static match without assets defined defaulted to src:dst/
	if m.MatchType == MTStatic && m.AssetsWebRoot == "" && m.AssetsLocation == "" {
		m.AssetsWebRoot = src
		if m.AssetsWebRoot != "/" {
			m.AssetsWebRoot = strings.TrimSuffix(m.AssetsWebRoot, "/")
		}
		m.AssetsLocation = strings.TrimSuffix(m.Dst, "/") + "/"
	}

	// don't extend src and dst with dst or src regex groups
	if strings.Contains(m.Dst, "$") || strings.Contains(m.Dst, "@") || strings.Contains(src, "(") {
		return m
	}

	// destination with with / suffix don't need more dst extension
	if !strings.HasSuffix(src, "/") && m.MatchType == MTProxy {
		return m
	}

	res := URLMapper{
		Server:              m.Server,
		Dst:                 strings.TrimSuffix(m.Dst, "/") + "/$1",
		ProviderID:          m.ProviderID,
		PingURL:             m.PingURL,
		MatchType:           m.MatchType,
		AssetsWebRoot:       m.AssetsWebRoot,
		AssetsLocation:      m.AssetsLocation,
		AssetsSPA:           m.AssetsSPA,
		RedirectType:        m.RedirectType,
		KeepHost:            m.KeepHost,
		ForwardHealthChecks: m.ForwardHealthChecks,
		OnlyFromIPs:         m.OnlyFromIPs,
		AuthUsers:           m.AuthUsers,
		Timeout:             m.Timeout,
		Throttle:            m.Throttle,
	}
	rx, err := regexp.Compile("^" + strings.TrimSuffix(src, "/") + "/(.*)")
	if err != nil {
		log.Printf("[WARN] can't extend %s, %v", m.SrcMatch.String(), err)
		return m
	}
	res.SrcMatch = *rx
	return res
}

// redirects process @code prefix and sets redirect type, i.e. "@302 /something"
func (s *Service) redirects(m URLMapper) URLMapper {
	switch {
	case strings.HasPrefix(m.Dst, "@301 ") && len(m.Dst) > 4:
		m.Dst = m.Dst[5:]
		m.RedirectType = RTPerm
	case strings.HasPrefix(m.Dst, "@perm ") && len(m.Dst) > 5:
		m.Dst = m.Dst[6:]
		m.RedirectType = RTPerm
	case (strings.HasPrefix(m.Dst, "@302 ") || strings.HasPrefix(m.Dst, "@tmp ")) && len(m.Dst) > 4:
		m.Dst = m.Dst[5:]
		m.RedirectType = RTTemp
	case strings.HasPrefix(m.Dst, "@temp ") && len(m.Dst) > 5:
		m.Dst = m.Dst[6:]
		m.RedirectType = RTTemp
	default:
		m.RedirectType = RTNone
	}
	return m
}

func (s *Service) mergeEvents(ctx context.Context, chs ...<-chan ProviderID) <-chan ProviderID {
	var wg sync.WaitGroup
	out := make(chan ProviderID)

	output := func(ctx context.Context, c <-chan ProviderID) {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case v, ok := <-c:
				if !ok {
					return
				}
				select {
				case out <- v:
				case <-ctx.Done():
					return
				}
			}
		}
	}

	wg.Add(len(chs))
	for _, c := range chs {
		go output(ctx, c)
	}

	go func() {
		wg.Wait()
		close(out)
	}()
	return out
}

// IsAlive indicates whether mapper destination is alive
func (m URLMapper) IsAlive() bool {
	return !m.dead
}

func (m URLMapper) ping() (string, error) {
	client := http.Client{Timeout: 500 * time.Millisecond, CheckRedirect: m.checkPingRedirect}

	resp, err := client.Get(m.PingURL)
	if err != nil {
		errMsg := strings.ReplaceAll(err.Error(), "\"", "")
		errMsg = fmt.Sprintf("failed to ping for health %s, %s", m.PingURL, errMsg)
		return errMsg, fmt.Errorf("%s %s: %s, %v", m.Server, m.SrcMatch.String(), m.PingURL, errMsg)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errMsg := fmt.Sprintf("failed ping status for health %s (%s)", m.PingURL, resp.Status)
		return errMsg, fmt.Errorf("%s %s: %s, %s", m.Server, m.SrcMatch.String(), m.PingURL, resp.Status)
	}

	return "", nil
}

// maxPingRedirects bounds the redirects a health probe follows.
const maxPingRedirects = 3

// checkPingRedirect lets a health probe follow a redirect only within the backend it pings, so a
// ping URL can't point reproxy at another host and borrow that host's answer.
func (m URLMapper) checkPingRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxPingRedirects {
		return fmt.Errorf("ping stopped after %d redirects", maxPingRedirects)
	}
	origin, target := via[0].URL, req.URL
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	// unicode case folding treats names as equal that idna maps to different hosts (σ and ς), so only
	// ascii hostnames compare case-insensitively and any other must match exactly
	sameHost := func(a, b string) bool {
		for _, r := range a + b {
			if r >= utf8.RuneSelf {
				return a == b
			}
		}
		return strings.EqualFold(a, b)
	}
	if target.Scheme != origin.Scheme || !sameHost(target.Hostname(), origin.Hostname()) || port(target) != port(origin) {
		return fmt.Errorf("ping redirect to another backend %s refused", target.Redacted())
	}
	return nil
}

// ParseOnlyFrom parses comma separated list of IPs
func ParseOnlyFrom(s string) []string {
	return parseCommaSeparated(s)
}

// ParseAuth parses comma separated list of user:bcrypt_hash pairs for basic auth
func ParseAuth(s string) []string {
	return parseCommaSeparated(s)
}

// parseCommaSeparated splits a comma-separated string and returns trimmed non-empty values
func parseCommaSeparated(s string) (res []string) {
	if s == "" {
		return []string{}
	}
	for v := range strings.SplitSeq(s, ",") {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res
}
