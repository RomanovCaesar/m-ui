package app

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ruleSetTestURL = "https://example.com/set.yaml?token=SECRET"

func ruleSetTestState() State {
	state := defaultState()
	state.RuleSets = []MihomoRuleSet{{ID: "one", Name: "ads", URL: ruleSetTestURL, Behavior: "domain", Format: "yaml"}}
	state.RoutingRules = []MihomoRoutingRule{{ID: "r", Type: "RULE-SET", Payload: "ads", Target: "REJECT"}, {ID: "m", Type: "MATCH", Target: "DIRECT"}}
	return state
}

func TestRuleSetConfig(t *testing.T) {
	config := renderedConfig(t, ruleSetTestState())
	item := mapValue(mapValue(config["rule-providers"])["ads"])
	if item["type"] != "http" || item["url"] != ruleSetTestURL || item["behavior"] != "domain" || item["format"] != "yaml" || item["interval"] != 24*3600 || item["proxy"] != "DIRECT" {
		t.Errorf("rule-providers: %v", item)
	}
	if rules := fmt.Sprint(config["rules"]); !strings.Contains(rules, "RULE-SET,ads,REJECT") {
		t.Errorf("rules: %s", rules)
	}
	if config = renderedConfig(t, defaultState()); config["rule-providers"] != nil || config["dns"] != nil || config["sniffer"] != nil {
		t.Errorf("an installation that uses none of it gets a changed configuration: %v", config)
	}
}

func TestRuleSetValidation(t *testing.T) {
	for name, change := range map[string]func(*State){
		"unknown set": func(s *State) { s.RoutingRules[0].Payload = "other" },
		"unknown set in AND": func(s *State) {
			s.RoutingRules[0].Type, s.RoutingRules[0].Payload = "AND", "((RULE-SET,other),(NETWORK,udp))"
		},
		"unknown set in NOT": func(s *State) {
			s.RoutingRules[0].Type, s.RoutingRules[0].Payload = "AND", "((NOT,((RULE-SET,other))),(NETWORK,udp))"
		},
		"comma in the name":   func(s *State) { s.RuleSets[0].Name = "a,b" },
		"duplicate name":      func(s *State) { s.RuleSets = append(s.RuleSets, s.RuleSets[0]) },
		"classical mrs":       func(s *State) { s.RuleSets[0].Behavior, s.RuleSets[0].Format = "classical", "mrs" },
		"unknown type":        func(s *State) { s.RuleSets[0].Behavior = "x" },
		"no link":             func(s *State) { s.RuleSets[0].URL = "" },
		"not a link":          func(s *State) { s.RuleSets[0].URL = "file:///etc/passwd" },
		"unknown outbound":    func(s *State) { s.RuleSets[0].Proxy = "gone" },
		"interval":            func(s *State) { s.RuleSets[0].UpdateHours = 721 },
		"path in the ID":      func(s *State) { s.RuleSets[0].ID = "../x" },
		"slash in the name":   func(s *State) { s.RuleSets[0].Name = "a/b"; s.RoutingRules = s.RoutingRules[1:] },
		"set removed, in use": func(s *State) { s.RuleSets = nil },
	} {
		state := ruleSetTestState()
		change(&state)
		if _, err := renderStateConfig(state); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the message shows the link: %v", name, err)
		}
	}
	state := ruleSetTestState()
	state.RoutingRules[0].Type, state.RoutingRules[0].Payload = "AND", "((RULE-SET,ads,no-resolve),(NETWORK,udp))"
	if _, err := renderStateConfig(state); err != nil {
		t.Errorf("RULE-SET inside AND: %v", err)
	}
}

func TestCheckRuleSet(t *testing.T) {
	for _, test := range []struct {
		content, behavior, format string
		want                      int
	}{
		{"payload:\n  - '+.example.com'\n  - ads.net\n", "domain", "yaml", 2},
		{"# list\n+.example.com\n\n// x\n.ads.net\n", "domain", "text", 2},
		{"10.0.0.0/8\n2001:db8::/32\n1.1.1.1\n", "ipcidr", "text", 3},
		{"payload:\n  - DOMAIN-SUFFIX,example.com\n  - IP-CIDR,10.0.0.0/8,no-resolve\n", "classical", "yaml", 2},
		{"<html><body>Not found</body></html>", "domain", "text", 0},
		{"<!DOCTYPE html>\n<html>\n<p>x</p>", "domain", "yaml", 0},
		{"payload:\n  - DOMAIN-SUFFIX,example.com\n", "domain", "yaml", 0},
		{"+.example.com\n", "ipcidr", "text", 0},
		{"example.com\n", "classical", "text", 0},
		{"", "domain", "text", 0},
	} {
		count, err := checkRuleSet([]byte(test.content), test.behavior, test.format)
		if count != test.want || (err == nil) != (test.want > 0) {
			t.Errorf("%s/%s %q: %d, %v", test.behavior, test.format, test.content, count, err)
		}
	}
}

// Saving a set whose link does not work changes nothing; one that works has its
// file in place before the core hears of it.
func TestRuleSetIsDownloadedBeforeItIsSaved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/good" {
			_, _ = io.WriteString(w, "+.example.com\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	m := newEmptyImportManager(t)
	app := &App{manager: m, subTemplates: &SubTemplateManager{client: newSubTemplateClient(true)}}
	save := func(path string) *httptest.ResponseRecorder {
		set := MihomoRuleSet{ID: "x", Name: "ads", URL: server.URL + path + "?token=SECRET", Behavior: "domain", Format: "text"}
		payload := mihomoSettingsPayload{RoutingRules: ruleSetTestState().RoutingRules, RuleSets: &[]MihomoRuleSet{set}}
		body, _ := json.Marshal(payload)
		request := httptest.NewRequest(http.MethodPut, "/api/mihomo/settings", strings.NewReader(string(body)))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		app.handleMihomoSettings(recorder, request)
		return recorder
	}
	if got := save("/missing"); got.Code != http.StatusBadRequest || strings.Contains(got.Body.String(), "SECRET") {
		t.Fatalf("broken link: %d %s", got.Code, got.Body)
	}
	if len(m.state.RuleSets) != 0 {
		t.Fatal("a set that cannot be downloaded was saved")
	}
	if got := save("/good"); got.Code != http.StatusOK {
		t.Fatalf("working link: %d %s", got.Code, got.Body)
	}
	if len(m.state.RuleSets) != 1 {
		t.Fatal("the set was not saved")
	}
	path := filepath.Join(m.dataDir, filepath.FromSlash(m.state.RuleSets[0].cachePath()))
	if data, err := os.ReadFile(path); err != nil || string(data) != "+.example.com\n" {
		t.Fatalf("cache: %q %v", data, err)
	}
	// Later the link may break: the set stays, with its file.
	server.Close()
	if got := save("/good"); got.Code != http.StatusOK {
		t.Fatalf("saving again with the link down: %d %s", got.Code, got.Body)
	}
	removeStaleRuleSets(m.dataDir, nil)
	if _, err := os.Stat(path); err == nil {
		t.Error("the file of a removed set stays")
	}
	// The real client does not reach into the server's own network.
	if err := m.fetchRuleSet(context.Background(), publicLinkClient, MihomoRuleSet{ID: "y", URL: "http://127.0.0.1:1/x", Behavior: "domain", Format: "text"}); err != errSubTemplateAddress {
		t.Errorf("private address: %v", err)
	}
}

func TestPlaceholderNodeFitsTheFilters(t *testing.T) {
	for _, test := range []struct{ filter, exclude, want string }{
		{"", "", "m-ui"}, {"HK|SG", "", "HK"}, {"(?i)hong kong|hk", "", "hong kong"}, {"香港|日本", "香港", "日本"}, {"HK`SG", "HK", "SG"},
		{"", "m-ui", ""}, {`^\d{4}$`, "", ""},
	} {
		if got := placeholderNodeName(test.filter, test.exclude); got != test.want {
			t.Errorf("filter %q, exclude %q: %q, want %q", test.filter, test.exclude, got, test.want)
		}
	}
}

func TestPlaceholdersDoNotReplaceFiles(t *testing.T) {
	dir := t.TempDir()
	root := map[string]any{"rule-providers": map[string]any{"a": map[string]any{"path": "./rulesets/a.text", "behavior": "domain", "format": "text"}, "b": map[string]any{"path": "./rulesets/b.text", "behavior": "domain", "format": "text"}}}
	_ = os.MkdirAll(filepath.Join(dir, "rulesets"), 0700)
	_ = os.WriteFile(filepath.Join(dir, "rulesets", "a.text"), []byte("kept"), 0600)
	seedProviderFiles(dir, root)
	if data, _ := os.ReadFile(filepath.Join(dir, "rulesets", "a.text")); string(data) != "kept" {
		t.Errorf("an existing file was replaced: %q", data)
	}
	info, err := os.Stat(filepath.Join(dir, "rulesets", "b.text"))
	if err != nil || !isPlaceholder(info.ModTime()) {
		t.Errorf("placeholder: %v %v", info, err)
	}
}

func proxyClient(port int) *http.Client {
	proxy, _ := url.Parse(fmt.Sprintf("http://alice:pw@127.0.0.1:%d", port))
	return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
}

// proxyTestManager runs a core with one HTTP inbound.
func proxyTestManager(t *testing.T) (*CoreManager, *http.Client) {
	t.Helper()
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	m := newEmptyImportManager(t)
	port := compatPort(t)
	m.state.Settings.CorePath, m.state.Settings.APIAddress = core, fmt.Sprintf("127.0.0.1:%d", compatPort(t))
	m.state.Inbounds = []Inbound{{ID: "a", Name: "web", Type: "http", Listen: "127.0.0.1", Port: port, Enabled: true, Clients: []Client{{ID: "1", Name: "alice", Username: "alice", Password: "pw", Enabled: true}}}}
	m.state.RoutingRules = []MihomoRoutingRule{{ID: "m", Type: "MATCH", Target: "DIRECT"}}
	startRealManager(t, m)
	return m, proxyClient(port)
}

// A source that does not answer must not hold up anyone else's connections.
func TestRealCoreProvidersDoNotStall(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	release := make(chan struct{})
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		switch r.URL.Path {
		case "/domain.mrs":
			_, _ = w.Write(placeholderRuleSet("domain", "mrs"))
		case "/ipcidr.mrs":
			_, _ = w.Write(placeholderRuleSet("ipcidr", "mrs"))
		case "/nodes":
			_, _ = io.WriteString(w, "proxies:\n  - {name: HK 1, type: ss, server: 127.0.0.1, port: 2, cipher: aes-128-gcm, password: x}\n  - {name: HK 2, type: ss, server: 127.0.0.1, port: 3, cipher: aes-128-gcm, password: x}\n")
		default:
			_, _ = io.WriteString(w, "DOMAIN-SUFFIX,blocked.test\nDOMAIN-SUFFIX,blocked2.test\n")
		}
	}))
	defer source.Close()
	m, client := proxyTestManager(t)
	get := func() error {
		response, err := client.Get(target.URL)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("status %d", response.StatusCode)
		}
		return nil
	}
	// The core answers its API a moment before the inbound listens.
	err := get()
	for deadline := time.Now().Add(5 * time.Second); err != nil && time.Now().Before(deadline); err = get() {
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	for index, set := range []MihomoRuleSet{
		{Behavior: "domain", Format: "yaml"}, {Behavior: "ipcidr", Format: "yaml"}, {Behavior: "classical", Format: "yaml"}, {Behavior: "domain", Format: "text"},
		{Behavior: "ipcidr", Format: "text"}, {Behavior: "classical", Format: "text"}, {Behavior: "domain", Format: "mrs"}, {Behavior: "ipcidr", Format: "mrs"},
	} {
		set.ID, set.Name = fmt.Sprint("s", index), set.Behavior+"-"+set.Format
		set.URL = source.URL + "/" + set.Behavior + "." + set.Format
		m.state.RuleSets = append(m.state.RuleSets, set)
		m.state.RoutingRules = slices.Insert(m.state.RoutingRules, 0, MihomoRoutingRule{ID: set.ID, Type: "RULE-SET", Payload: set.Name, Target: "REJECT"})
	}
	m.state.ProxyProviders = []MihomoProvider{{ID: "p", Name: "airport", URL: source.URL + "/nodes", UpdateHours: 24, Filter: "HK|SG"}}
	m.state.Outbounds = []MihomoOutbound{{ID: "g", Kind: "group", Name: "auto", Type: "url-test", Use: []string{"airport"}, TestURL: target.URL, Interval: 300}}
	m.mu.Unlock()

	var failures atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 40 {
			if err := get(); err != nil {
				failures.Add(1)
				t.Logf("while applying: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	started := time.Now()
	if err := m.applyNow(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 8*time.Second {
		t.Errorf("applying took %v", took)
	}
	<-done
	if failures.Load() > 0 {
		t.Errorf("%d connections failed while a source did not answer", failures.Load())
	}
	started = time.Now()
	if err := m.restartCore(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the core after a restart", 8*time.Second, func() bool { return get() == nil })
	t.Logf("restarted in %v", time.Since(started).Round(time.Millisecond))

	sets, err := m.ruleSetStatuses(context.Background())
	if err != nil || len(sets) != 8 {
		t.Fatalf("%v %v", sets, err)
	}
	for _, set := range sets {
		if !set.Loaded || set.Rules != 0 || !set.UpdatedAt.IsZero() {
			t.Errorf("a placeholder is shown as downloaded: %+v", set)
		}
	}
	nodes, err := m.proxyProviderStatuses(context.Background())
	if err != nil || !nodes[0].Loaded || nodes[0].Nodes != 0 {
		t.Errorf("source: %+v %v", nodes, err)
	}
	close(release)
	waitFor(t, "the downloads in the background", 15*time.Second, func() bool {
		sets, err := m.ruleSetStatuses(context.Background())
		nodes, nodesErr := m.proxyProviderStatuses(context.Background())
		return err == nil && nodesErr == nil && nodes[0].Nodes == 2 && !slices.ContainsFunc(sets, func(set ruleSetStatus) bool {
			return strings.HasPrefix(set.Name, "classical-text") && set.Rules != 2 || strings.HasSuffix(set.Name, "mrs") && set.Rules != 1
		})
	})
	if err := m.ruleSetCoreRequest(context.Background(), http.MethodPut, "/providers/rules/classical-text", nil); err != nil {
		t.Errorf("update: %v", err)
	}
}

// The sniffer finds the domain of a connection that was opened by address, and a
// rule set can match it.
func TestRealCoreSnifferAndDNS(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	port := target.Listener.Addr().(*net.TCPAddr).Port
	queries := make(chan string, 64)
	dns := testDNSServer(t, queries)
	m, client := proxyTestManager(t)
	m.mu.Lock()
	basics := effectiveMihomoBasics(m.state)
	basics.DNSEnabled, basics.DNSServers, basics.DNSPolicies = true, []string{dns}, []string{"other.test=" + dns}
	m.state.MihomoBasics = &basics
	m.mu.Unlock()
	if err := m.applyNow(); err != nil {
		t.Fatal(err)
	}
	app := &App{manager: m}
	request := httptest.NewRequest(http.MethodPost, "/api/mihomo/dns-test", strings.NewReader(`{"name":"name.test"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	app.handleMihomoDNSTest(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "127.0.0.1") {
		t.Errorf("DNS test: %d %s", recorder.Code, recorder.Body)
	}
	// A name only this DNS knows is reached through the inbound.
	response, err := client.Get(fmt.Sprintf("http://site.test:%d/", port))
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("name from the configured DNS: %v %v", response, err)
	}
	response.Body.Close()

	// Sniffing: only the Host header tells where a connection to an address goes.
	var web net.Listener
	for sniffed := 8080; sniffed <= 8880 && web == nil; sniffed++ {
		web, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", sniffed))
	}
	if web == nil {
		t.Skip("no free port the sniffer watches")
	}
	go func() {
		_ = http.Serve(web, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	}()
	defer web.Close()
	set := MihomoRuleSet{ID: "s", Name: "blocked", URL: target.URL, Behavior: "domain", Format: "text"}
	path := filepath.Join(m.dataDir, filepath.FromSlash(set.cachePath()))
	_ = os.MkdirAll(filepath.Dir(path), 0700)
	if err := os.WriteFile(path, []byte("+.blocked.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	apply := func(sniff bool, skip ...string) {
		t.Helper()
		m.mu.Lock()
		basics := basics
		basics.SniffEnabled, basics.SniffSkipDomains = sniff, skip
		m.state.MihomoBasics, m.state.RuleSets = &basics, []MihomoRuleSet{set}
		m.state.RoutingRules = []MihomoRoutingRule{{ID: "r", Type: "RULE-SET", Payload: "blocked", Target: "REJECT"}, {ID: "m", Type: "MATCH", Target: "DIRECT"}}
		m.mu.Unlock()
		if err := m.applyNow(); err != nil {
			t.Fatal(err)
		}
	}
	reaches := func(host string) bool {
		// CONNECT to the address, then HTTP inside, as a client with its own DNS does.
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", m.state.Inbounds[0].Port), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: x\r\nProxy-Authorization: Basic YWxpY2U6cHc=\r\n\r\n", web.Addr())
		buffer := make([]byte, 512)
		if n, err := conn.Read(buffer); err != nil || !strings.Contains(string(buffer[:n]), " 200 ") {
			return false
		}
		fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host)
		data, _ := io.ReadAll(conn)
		return strings.Contains(string(data), "ok")
	}
	apply(false)
	if !reaches("www.blocked.test") {
		t.Error("blocked although the sniffer is off")
	}
	apply(true)
	if reaches("www.blocked.test") || !reaches("www.allowed.test") {
		t.Error("the rule set does not see the sniffed domain")
	}
	apply(true, "blocked.test")
	if !reaches("www.blocked.test") {
		t.Error("a skipped domain is sniffed")
	}
	if err := m.fetchRuleSet(context.Background(), newSubTemplateClient(true), MihomoRuleSet{ID: "z", URL: target.URL, Behavior: "domain", Format: "mrs"}); err == nil {
		t.Error("a page is accepted as mrs")
	}

}

func testDNSServer(t *testing.T, queries chan string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			query := buffer[:n]
			end := 12
			for end < n && query[end] != 0 {
				end += int(query[end]) + 1
			}
			end += 5
			if end > n {
				continue
			}
			select {
			case queries <- string(query[12:end]):
			default:
			}
			answer := slices.Clone(query[:end])
			answer[2], answer[3] = 0x81, 0x80
			binary.BigEndian.PutUint32(answer[8:], 0)
			if binary.BigEndian.Uint16(query[end-4:]) == 1 {
				binary.BigEndian.PutUint16(answer[6:], 1)
				answer = append(answer, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 127, 0, 0, 1)
			}
			_, _ = conn.WriteTo(answer, from)
		}
	}()
	return conn.LocalAddr().String()
}

func TestMihomoDNSSettings(t *testing.T) {
	base := func() MihomoBasics {
		basics := defaultMihomoBasics()
		basics.DNSEnabled, basics.DNSServers, basics.DNSBootstrap = true, []string{"https://dns.example/dns-query", "1.1.1.1"}, []string{"9.9.9.9"}
		basics.DNSPolicies = []string{"geosite:cn=223.5.5.5", "example.com=tls://8.8.8.8", "example.com=1.0.0.1"}
		return basics
	}
	basics := base()
	if err := normalizeMihomoDNS(&basics); err != nil {
		t.Fatal(err)
	}
	config := mihomoDNSConfig(basics)
	if config["listen"] != nil || config["enhanced-mode"] == "fake-ip" {
		t.Errorf("the DNS must only serve the core: %v", config)
	}
	if got := fmt.Sprint(config["nameserver-policy"]); got != "map[+.example.com:[tls://8.8.8.8 1.0.0.1] geosite:cn:[223.5.5.5]]" {
		t.Errorf("policy: %s", got)
	}
	for name, change := range map[string]func(*MihomoBasics){
		"no server":           func(b *MihomoBasics) { b.DNSServers = nil },
		"no bootstrap":        func(b *MihomoBasics) { b.DNSBootstrap = nil },
		"bootstrap by name":   func(b *MihomoBasics) { b.DNSBootstrap = []string{"tls://dns.example"} },
		"outbound in the URL": func(b *MihomoBasics) { b.DNSServers = []string{"https://1.1.1.1/dns-query#proxy"} },
		"unknown scheme":      func(b *MihomoBasics) { b.DNSServers = []string{"rcode://success"} },
		"plain name":          func(b *MihomoBasics) { b.DNSServers = []string{"dns.example"} },
		"policy without =":    func(b *MihomoBasics) { b.DNSPolicies = []string{"example.com"} },
		"policy by keyword":   func(b *MihomoBasics) { b.DNSPolicies = []string{"keyword:x=1.1.1.1"} },
		"policy without name": func(b *MihomoBasics) { b.DNSPolicies = []string{"=1.1.1.1"} },
		"sniffer keyword":     func(b *MihomoBasics) { b.SniffSkipDomains = []string{"keyword:x"} },
	} {
		basics := base()
		change(&basics)
		if err := normalizeMihomoDNS(&basics); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	sniffer := mihomoSnifferConfig(MihomoBasics{SniffEnabled: true, SniffSkipDomains: []string{"geosite:cn", "full:a.test", "b.test"}})
	if got := fmt.Sprint(sniffer["skip-domain"]); got != "[geosite:cn a.test +.b.test]" {
		t.Errorf("skip-domain: %s", got)
	}
	if mihomoDNSConfig(defaultMihomoBasics()) != nil || mihomoSnifferConfig(defaultMihomoBasics()) != nil {
		t.Error("DNS and sniffer must be off by default")
	}
}
