package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIPLimitSlots(t *testing.T) {
	now := time.Now()
	seen := func(addresses ...string) []seenAddress {
		result := []seenAddress{}
		for _, address := range addresses {
			prefix, ok := ipLimitPrefix(address)
			if !ok {
				t.Fatal(address)
			}
			result = append(result, seenAddress{prefix: prefix})
		}
		return result
	}
	slots := &ipSlots{}
	step := func(after time.Duration, limit int, turnedAway, restricted bool, holders string, addresses ...string) {
		t.Helper()
		now = now.Add(after)
		if got := slots.update(seen(addresses...), limit, now); got != turnedAway || slots.restricted != restricted {
			t.Fatalf("turned away %v, restricted %v", got, slots.restricted)
		}
		held := []string{}
		for _, holder := range slots.holders {
			held = append(held, holder.prefix.String())
		}
		if strings.Join(held, " ") != holders {
			t.Fatalf("holders = %v, want %s", held, holders)
		}
	}
	step(0, 2, false, false, "192.0.2.1/32", "192.0.2.1")
	// Two addresses of one IPv6 network are one device.
	step(time.Second, 2, false, false, "192.0.2.1/32 2001:db8::/64", "192.0.2.1", "2001:db8::1", "2001:db8::2")
	step(time.Second, 2, true, true, "192.0.2.1/32 2001:db8::/64", "192.0.2.1", "2001:db8::1", "198.51.100.1")
	// The place stays taken for two minutes after its holder left.
	step(time.Minute, 2, false, true, "192.0.2.1/32 2001:db8::/64", "192.0.2.1")
	step(time.Minute, 2, false, false, "192.0.2.1/32", "192.0.2.1")
	step(time.Second, 2, false, false, "192.0.2.1/32 198.51.100.1/32", "192.0.2.1", "198.51.100.1")
	step(time.Second, 1, true, true, "192.0.2.1/32", "192.0.2.1", "198.51.100.1")
}

func ipConnection(id, user, source string) any {
	return map[string]any{"id": id, "start": id, "metadata": map[string]any{"inboundName": "vm", "inboundUser": user, "sourceIP": source}}
}

func TestIPLimitCountsConnections(t *testing.T) {
	m := newEmptyImportManager(t)
	m.state.Inbounds = reloadTestState().Inbounds
	m.state.Inbounds[0].Clients[0].LimitIP = 1
	m.state.Settings.IPLimitTrusted = "203.0.113.0/24"
	m.applied = newAppliedConfig(m.dataDir, compiled(t, m.state))
	snapshot := map[string]any{"connections": []any{
		ipConnection("2", "alice", "192.0.2.2"), ipConnection("1", "alice", "192.0.2.1"), // the older one wins
		ipConnection("3", "alice", "203.0.113.9"), ipConnection("4", "alice", "127.0.0.1"), ipConnection("5", "bob", "192.0.2.3")}}
	m.applyTrafficSnapshot(snapshot)
	m.trackClientIPs(snapshot, time.Now())
	refused := []string{}
	for _, value := range snapshot["connections"].([]any) {
		if connection := value.(map[string]any); m.ipRefusedLocked(connection, unlimitedAddresses(m.state.Settings)) {
			refused = append(refused, connection["id"].(string))
		}
	}
	if !slices.Equal(refused, []string{"2"}) {
		t.Fatalf("refused = %v", refused)
	}
	want := []string{"AND,((IN-NAME,vm),(IN-USER,alice),(NOT,((SRC-IP-CIDR,203.0.113.0/24))),(NOT,((SRC-IP-CIDR,127.0.0.1/32))),(NOT,((SRC-IP-CIDR,::1/128))),(NOT,((SRC-IP-CIDR,192.0.2.1/32)))),REJECT"}
	if rules := m.ipLimitRulesLocked(map[string]bool{"vm": true}); !slices.Equal(rules, want) {
		t.Fatalf("rules = %v", rules)
	}
	m.state.Inbounds[0].Clients[0].LimitIP = 0
	m.trackClientIPs(snapshot, time.Now())
	if len(m.ipSlots) != 0 || !m.ipRulesDirty && m.ipRulesApplied.IsZero() {
		t.Fatal("removing the limit does not lift the rule")
	}
}

func TestTrustedAddresses(t *testing.T) {
	if got, err := parseTrustedAddresses("192.0.2.1, 2001:db8::1/48\n10.0.0.0/8"); err != nil || fmt.Sprint(got) != "[192.0.2.1/32 2001:db8::/48 10.0.0.0/8]" {
		t.Fatalf("%v, %v", got, err)
	}
	if _, err := parseTrustedAddresses("example.com"); err == nil {
		t.Fatal("a host name was accepted")
	}
	if validateClientSchedule(Client{LimitIP: -1}) == nil || validateClientSchedule(Client{LimitIP: 3}) != nil {
		t.Fatal("the limit is not validated")
	}
}

func TestRealCoreLimitsIPs(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	m := newEmptyImportManager(t)
	port := compatPort(t)
	m.state.Settings.CorePath, m.state.Settings.APIAddress = core, fmt.Sprintf("127.0.0.1:%d", compatPort(t))
	m.state.Inbounds = []Inbound{{ID: "vm", Name: "vm", Type: "http", Listen: "0.0.0.0", Port: port, Enabled: true, SimpleAuthEnabled: true, SimpleAuthConfigured: true,
		Clients: []Client{{ID: "a", Name: "alice", Username: "alice", Password: "pw", Enabled: true, LimitIP: 1}}}}
	startRealManager(t, m)
	block := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Ok", "1")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/hold" {
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}
	}))
	defer server.Close()
	defer close(block)
	get := func(source, path string) (*http.Response, error) {
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}, Timeout: 3 * time.Second}
		transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port), User: url.UserPassword("alice", "pw")}), DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, address)
			}}
		response, err := (&http.Client{Transport: transport}).Get(server.URL + path)
		if err == nil && response.Header.Get("X-Ok") == "" {
			response.Body.Close()
			return nil, fmt.Errorf("status %d", response.StatusCode)
		}
		return response, err
	}
	sample := func() {
		snapshot, err := m.coreGet("/connections")
		if err != nil {
			t.Fatal(err)
		}
		m.applyTrafficSnapshot(snapshot)
		m.trackClientIPs(snapshot, time.Now())
		m.closeShutOut(snapshot)
	}
	// The controller answers before the listeners do.
	waitFor(t, "the listener", 10*time.Second, func() bool {
		response, err := get("127.0.0.1", "/")
		if err == nil {
			response.Body.Close()
		}
		return err == nil
	})
	first, err := get("127.0.0.2", "/hold")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Body.Close()
	sample()
	second, err := get("127.0.0.3", "/hold")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Body.Close()
	sample()
	waitFor(t, "the rule", 5*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return strings.Contains(string(m.applied.data), "SRC-IP-CIDR,127.0.0.2/32")
	})
	if response, err := get("127.0.0.3", "/"); err == nil {
		response.Body.Close()
		t.Fatal("a second address still gets in")
	}
	for _, source := range []string{"127.0.0.2", "127.0.0.1"} {
		response, err := get(source, "/")
		if err != nil {
			t.Fatalf("%s is refused: %v", source, err)
		}
		response.Body.Close()
	}
	m.mu.Lock()
	open := len(m.connectionStats)
	m.mu.Unlock()
	sample()
	if open < 2 || len(m.connectionStats) != 1 {
		t.Fatalf("the second address keeps its connection: %d before, %d now", open, len(m.connectionStats))
	}
}
