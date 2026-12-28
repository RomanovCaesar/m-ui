package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTunnelInbound(t *testing.T) {
	m := newEmptyImportManager(t)
	in := Inbound{Name: "forward", Type: "tunnel", Port: 20001, Enabled: true, Tunnel: TunnelSettings{Target: "example.com:443"}}
	if err := m.saveInbound(in); err != nil {
		t.Fatal(err)
	}
	config, err := m.renderConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`type: "tunnel"`, "example.com:443", `- "tcp"`, `- "udp"`} {
		if !strings.Contains(string(config), want) {
			t.Errorf("%q is missing in\n%s", want, config)
		}
	}
	saved := m.state.Inbounds[0]
	if err := m.saveClient(saved.ID, Client{Name: "x", Password: "y", Enabled: true}); err == nil {
		t.Error("a tunnel accepted a client")
	}
	for target, ok := range map[string]bool{
		"[2001:db8::1]:53": true, "10.0.0.2:80": true, "127.0.0.1:20002": true, "example.com": false, ":443": false, "example.com:0": false,
		"example.com:http": false, "a b:1": false, "127.0.0.1:20001": false, "localhost:20001": false, "0.0.0.0:20001": false,
	} {
		saved.Tunnel.Target = target
		if err := validateInbound(saved); (err == nil) != ok {
			t.Errorf("%s: %v", target, err)
		}
	}
	saved.Tunnel = TunnelSettings{Target: "a:1", Network: "icmp"}
	if validateInbound(saved) == nil {
		t.Error("an unknown network was accepted")
	}

	// An imported listener keeps its options and can be edited.
	parsed, err := parseMihomoInboundYAML("{name: dns, type: tunnel, port: 5353, network: [udp], target: '1.1.1.1:53', proxy: PROXY}")
	if err != nil || parsed.Tunnel.Network != "udp" || parsed.Tunnel.Target != "1.1.1.1:53" {
		t.Fatalf("%+v, %v", parsed.Tunnel, err)
	}
	parsed.Tunnel.Target = "8.8.8.8:53"
	if err := m.saveInbound(parsed); err != nil {
		t.Fatal(err)
	}
	if native := m.state.Inbounds[1].Native; native["target"] != "8.8.8.8:53" || native["proxy"] != "PROXY" {
		t.Fatalf("native: %v", native)
	}
}

func TestXrayTunnelImport(t *testing.T) {
	convert := func(settings string) (map[string]any, xrayText) {
		in := xrayImportInbound{Tag: "t", Protocol: "dokodemo-door", Port: 8000, Settings: map[string]any{}}
		if err := json.Unmarshal([]byte(settings), &in.Settings); err != nil {
			t.Fatal(err)
		}
		return xrayListener(in, &xrayImportLog{})
	}
	for settings, want := range map[string]string{
		`{"address":"1.1.1.1","port":53,"network":"tcp,udp"}`:                     "1.1.1.1:53 [tcp udp]",
		`{"address":"example.com"}`:                                               "example.com:8000 [tcp]",
		`{"rewriteAddress":"2001:db8::1","rewritePort":1,"allowedNetwork":"udp"}`: "[2001:db8::1]:1 [udp]",
	} {
		listener, skip := convert(settings)
		if got := fmt.Sprint(listener["target"], " ", listener["network"]); skip.set() || got != want {
			t.Errorf("%s: %s, want %s", settings, got, want)
		}
		if _, err := inboundFromYAMLMap(listener); err != nil {
			t.Error(err)
		}
	}
	for _, settings := range []string{`{"network":"tcp"}`, `{"address":"1.1.1.1","followRedirect":true}`} {
		if _, skip := convert(settings); !skip.set() {
			t.Errorf("%s was imported", settings)
		}
	}
}

// A real core forwards TCP and UDP, counts the traffic for the inbound and
// refuses new connections once its limit is reached.
func TestRealCoreTunnel(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	body := bytes.Repeat([]byte("tunnel "), 5000)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer web.Close()
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buffer := make([]byte, 2048)
		for {
			n, from, err := echo.ReadFrom(buffer)
			if err != nil {
				return
			}
			_, _ = echo.WriteTo(buffer[:n], from)
		}
	}()
	t.Setenv("DISABLE_LOOPBACK_DETECTOR", "true")
	m := newEmptyImportManager(t)
	m.state.Settings.CorePath = core
	m.state.Settings.APIAddress = fmt.Sprintf("127.0.0.1:%d", compatPort(t))
	tcpPort, udpPort, endedPort := compatPort(t), compatPort(t), compatPort(t)
	for _, in := range []Inbound{
		{Name: "tcp", Port: tcpPort, Tunnel: TunnelSettings{Target: web.Listener.Addr().String(), Network: "tcp"}},
		{Name: "udp", Port: udpPort, Tunnel: TunnelSettings{Target: echo.LocalAddr().String()}},
		{Name: "ended", Port: endedPort, ExpiryTime: 1, Tunnel: TunnelSettings{Target: web.Listener.Addr().String()}},
	} {
		in.Type, in.Listen, in.Enabled = "tunnel", "127.0.0.1", true
		if err := m.saveInbound(in); err != nil {
			t.Fatal(err)
		}
	}
	config, err := m.renderConfig()
	if err != nil {
		t.Fatal(err)
	}
	coreLog := startCompatCore(t, core, config)
	time.Sleep(1200 * time.Millisecond)
	client := http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", tcpPort))
	if err != nil {
		t.Fatalf("%v\n%s", err, coreLog())
	}
	var got bytes.Buffer
	_, _ = got.ReadFrom(response.Body)
	if !bytes.Equal(got.Bytes(), body) {
		t.Errorf("received %d bytes, want %d", got.Len(), len(body))
	}
	conn, err := net.Dial("udp", fmt.Sprintf("127.0.0.1:%d", udpPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Write([]byte("ping"))
	answer := make([]byte, 16)
	if n, err := conn.Read(answer); err != nil || string(answer[:n]) != "ping" {
		t.Errorf("UDP: %q, %v\n%s", answer[:n], err, coreLog())
	}
	snapshot, err := m.coreGet("/connections")
	if err != nil {
		t.Fatal(err)
	}
	m.applyTrafficSnapshot(snapshot)
	if traffic := m.state.Inbounds[0].Traffic; traffic.Down < uint64(len(body)) {
		t.Errorf("counted %+v for the TCP tunnel", traffic)
	}
	if response, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", endedPort)); err == nil {
		response.Body.Close()
		t.Error("an expired tunnel still forwards")
	}
}

func TestTrafficHistory(t *testing.T) {
	m := newEmptyImportManager(t)
	m.state.Settings.TimeLocation = "Asia/Shanghai"
	at := func(text string) time.Time {
		value, err := time.Parse(time.RFC3339, text)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	old := filepath.Join(m.dataDir, trafficHistoryDir, "2029-01-01.json")
	if err := os.MkdirAll(filepath.Dir(old), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	// 23:30 and 00:30 in Shanghai: two days.
	m.recordHistoryLocked("i:c", 10, 100, at("2030-01-01T15:30:00Z"))
	m.recordHistoryLocked("", 10, 100, at("2030-01-01T15:30:00Z"))
	m.recordHistoryLocked("i:c", 1, 2, at("2030-01-01T16:30:00Z"))
	m.recordHistoryLocked("i:c", 1, 2, at("2030-01-01T16:40:00Z"))
	m.flushHistoryLocked(at("2030-01-01T16:41:00Z"), true)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("the day before the kept range is still there")
	}
	// A restarted panel continues the day.
	m.history = trafficHistory{}
	m.recordHistoryLocked("i:c", 1, 1, at("2030-01-01T16:50:00Z"))
	now := at("2030-01-01T17:10:00Z")
	day := m.trafficHistoryView("i:c", 1, false, now)
	if len(day.Points) != 24 || day.Up != 13 || day.Down != 105 || day.Usage != nil {
		t.Fatalf("24 hours: %+v", day)
	}
	if last := day.Points[23]; last.Date != "2030-01-02" || last.Hour != 1 || day.Points[22] != (historyPoint{"2030-01-02", 0, 3, 5}) || day.Points[21] != (historyPoint{"2030-01-01", 23, 10, 100}) {
		t.Fatalf("hours: %+v", day.Points[20:])
	}
	week := m.trafficHistoryView("", 7, true, now)
	if len(week.Points) != 7 || week.Points[5] != (historyPoint{"2030-01-01", -1, 10, 100}) || week.Usage["i:c"] != (hourTraffic{13, 105}) {
		t.Fatalf("7 days: %+v", week)
	}
	if _, ok := week.Usage[""]; ok {
		t.Error("the total is listed as a client")
	}
	// A file cut short does not stop anything.
	if err := os.WriteFile(m.historyFile("2030-01-01"), []byte(`{"i:c":{"2`), 0600); err != nil {
		t.Fatal(err)
	}
	if view := m.trafficHistoryView("i:c", 7, false, now); view.Up != 3 {
		t.Fatalf("damaged file: %+v", view)
	}
}

func TestTrafficReachesTheHistory(t *testing.T) {
	m := newEmptyImportManager(t)
	m.state.Inbounds = []Inbound{{ID: "i", Name: "test", Type: "vless", Clients: []Client{{ID: "c", Name: "alice", Username: "alice"}}}}
	m.applyTrafficSnapshot(map[string]any{"uploadTotal": 7.0, "downloadTotal": 50.0, "connections": []any{map[string]any{
		"id": "x", "upload": 5.0, "download": 40.0, "metadata": map[string]any{"inboundName": "test", "inboundUser": "alice"}}}})
	if err := m.killCoreLocked(); err != nil { // what the panel does when it exits
		t.Fatal(err)
	}
	m.history = trafficHistory{}
	for key, want := range map[string]uint64{"": 50, "i": 40, "i:c": 40} {
		if got := m.trafficHistoryView(key, 1, false, time.Now()).Down; got != want {
			t.Errorf("%q: %d, want %d", key, got, want)
		}
	}
}

func TestBulkClientChanges(t *testing.T) {
	m := newEmptyImportManager(t)
	now := time.Now()
	day := int64(86400000)
	client := func(id string, change func(*Client)) Client {
		value := Client{ID: id, Name: id, Username: id, UUID: "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c1" + id, Enabled: true}
		if change != nil {
			change(&value)
		}
		return value
	}
	m.state.Inbounds = []Inbound{
		{ID: "v", Name: "v", Type: "vless", Port: 1000, Enabled: true, Clients: []Client{
			client("1", func(c *Client) { c.ExpiryTime, c.Total = now.UnixMilli()+5*day, 1<<30 }),
			client("2", func(c *Client) { c.ExpiryTime = now.UnixMilli() - 5*day }),
			client("3", nil),
			client("4", func(c *Client) { c.ExpireAfterDays = 30 }),
		}},
		{ID: "s", Name: "s", Type: "snell", Port: 1001, Enabled: true, Clients: []Client{{ID: "5", Name: "5", Password: "x", Enabled: true}}},
	}
	m.state.SubscriptionTokens = map[string]string{}
	if err := m.ensureSubscriptionTokensLocked(m.state.Inbounds[0].Clients); err != nil {
		t.Fatal(err)
	}
	all := []clientRef{{"v", "1"}, {"v", "2"}, {"v", "3"}, {"v", "4"}, {"v", "4"}, {"v", "gone"}}
	run := func(request bulkRequest) bulkResult {
		t.Helper()
		result, err := m.changeClients(request, now)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	clients := func() []Client { return m.state.Inbounds[0].Clients }
	if result := run(bulkRequest{Action: "extend", Clients: all, Days: 10}); result.Done != 3 || len(result.Skipped) != 2 || result.Skipped[0] != (bulkSkipped{"v/3", errBulkNoExpiry.Error()}) {
		t.Fatalf("extend: %+v", result)
	}
	if clients()[0].ExpiryTime != now.UnixMilli()+15*day || clients()[1].ExpiryTime != now.UnixMilli()+10*day || clients()[2].ExpiryTime != 0 || clients()[3].ExpireAfterDays != 40 {
		t.Fatalf("extended: %+v", clients())
	}
	if result := run(bulkRequest{Action: "add-traffic", Clients: all[:3], GB: 1.5}); result.Done != 1 || clients()[0].Total != 5<<29 {
		t.Fatalf("add traffic: %+v, %d", result, clients()[0].Total)
	}
	run(bulkRequest{Action: "disable", Clients: all[:2]})
	if clients()[0].Enabled || clients()[1].Enabled || !clients()[2].Enabled {
		t.Fatal("disable")
	}
	result := run(bulkRequest{Action: "delete", Clients: []clientRef{{"v", "1"}, {"s", "5"}, {"v", "3"}}})
	if result.Done != 2 || len(result.Skipped) != 1 || len(clients()) != 2 || clients()[0].ID != "2" || len(m.state.Inbounds[1].Clients) != 1 {
		t.Fatalf("delete: %+v, %+v", result, clients())
	}
	if _, ok := m.state.SubscriptionTokens["1"]; ok {
		t.Error("the subscription of a deleted client is still there")
	}
	for _, request := range []bulkRequest{
		{Action: "extend", Clients: all}, {Action: "add-traffic", Clients: all, GB: -1}, {Action: "drop", Clients: all}, {Action: "enable"},
	} {
		if _, err := m.changeClients(request, now); err == nil {
			t.Errorf("%+v was accepted", request)
		}
	}
}

func TestAPITokens(t *testing.T) {
	a := twoFactorTestApp(t)
	m := a.manager
	m.state.Settings.Language = "en"
	m.state.Settings.APISecret = "core-secret"
	m.state.Outbounds = []MihomoOutbound{{ID: "up", Name: "up", Kind: "proxy", Type: "http", Server: "192.0.2.1", Port: 80, Username: "u", Password: "upstream-secret"}}
	m.state.Inbounds = []Inbound{{ID: "i", Name: "in", Type: "vless", Port: 1000, Enabled: true, Reality: RealitySettings{Enabled: true, PrivateKey: "reality-secret", PublicKey: "public"},
		Clients: []Client{{ID: "c", Name: "alice", Username: "alice", UUID: "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c11", Enabled: true}}}}
	handler := a.routes()
	call := func(token, method, path, body string) (int, string) {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder.Code, recorder.Body.String()
	}
	tokens := map[string]string{}
	for _, scope := range []string{apiTokenRead, apiTokenClients, apiTokenFull} {
		token, err := m.createAPIToken("bot "+scope, scope, 0, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tokens[scope] = token
	}
	saved, err := os.ReadFile(filepath.Join(m.dataDir, stateFileName))
	if err != nil || bytes.Contains(saved, []byte(tokens[apiTokenFull])) || !bytes.Contains(saved, []byte(apiTokenHash(tokens[apiTokenFull]))) {
		t.Fatalf("stored tokens: %v", err)
	}
	const bulk = `{"action":"disable","clients":[{"inboundId":"i","clientId":"c"}]}`
	for _, c := range []struct {
		method, path, body  string
		read, clients, full int
	}{
		{"GET", "/api/state", "", 200, 200, 200},
		{"GET", "/api/inbounds", "", 200, 200, 200},
		{"GET", "/api/traffic/history?days=7", "", 200, 200, 200},
		{"POST", "/api/clients/bulk", bulk, 403, 200, 200},
		{"POST", "/api/tools/uuid", "", 403, 200, 200},
		{"GET", "/api/raw-config", "", 403, 403, 200},
		{"GET", "/api/config", "", 403, 403, 200},
		{"PUT", "/api/config", "{}", 403, 403, 403},
		{"DELETE", "/api/inbounds?id=none", "", 403, 403, 400},
		{"GET", "/api/backup", "", 403, 403, 403},
		{"GET", "/api/telegram", "", 403, 403, 403},
		{"GET", "/api/api-tokens", "", 403, 403, 403},
		{"POST", "/api/api-tokens", "{}", 403, 403, 403},
		{"GET", "/api/auth/two-factor", "", 403, 403, 403},
		{"POST", "/api/auth/credentials", "{}", 403, 403, 403},
		{"GET", "/api/multi-control", "", 403, 403, 403},
	} {
		for scope, want := range map[string]int{apiTokenRead: c.read, apiTokenClients: c.clients, apiTokenFull: c.full} {
			if got, body := call(tokens[scope], c.method, c.path, c.body); got != want {
				t.Errorf("%s %s with %s: %d, want %d: %.200s", c.method, c.path, scope, got, want, body)
			}
		}
	}
	for scope, hidden := range map[string][]string{
		apiTokenRead: {"core-secret", "upstream-secret", "reality-secret"}, apiTokenClients: {"core-secret", "upstream-secret", "reality-secret"}, apiTokenFull: {"core-secret"},
	} {
		for _, path := range []string{"/api/state", "/api/inbounds"} {
			_, body := call(tokens[scope], "GET", path, "")
			for _, secret := range append(hidden, apiTokenHash(tokens[scope])) {
				if strings.Contains(body, secret) {
					t.Errorf("%s shows %s to %s", path, secret, scope)
				}
			}
			if !strings.Contains(body, "alice") {
				t.Errorf("%s has no clients for %s", path, scope)
			}
		}
	}
	if m.state.Inbounds[0].Reality.PrivateKey != "reality-secret" {
		t.Fatal("redacting changed the state")
	}
	for _, token := range []string{"", "mui_wrong", tokens[apiTokenRead] + "x"} {
		if got, _ := call(token, "GET", "/api/state", ""); got != 401 {
			t.Errorf("token %q: %d", token, got)
		}
	}
	// Saving the panel settings keeps them, expiry and revoking end them.
	settings := m.settingsSnapshot().maskSecrets()
	if settings.APITokens != nil {
		t.Error("the settings show the tokens")
	}
	if err := m.updateSettings(settings); err != nil {
		t.Fatal(err)
	}
	if len(m.state.Settings.APITokens) != 3 || m.state.Settings.APITokens[0].LastUsed == 0 {
		t.Fatalf("tokens: %+v", m.state.Settings.APITokens)
	}
	expired, err := m.createAPIToken("old", apiTokenFull, 1, time.Now().AddDate(0, 0, -2))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := call(expired, "GET", "/api/state", ""); got != 401 {
		t.Errorf("expired token: %d", got)
	}
	for _, item := range a.apiTokenList() {
		if item.Hash != "" {
			t.Error("the list shows a hash")
		}
	}
	first := m.state.Settings.APITokens[0].ID
	if err := m.setAPITokens(func(list []APIToken) ([]APIToken, error) {
		return slices.DeleteFunc(list, func(item APIToken) bool { return item.ID == first }), nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := call(tokens[apiTokenRead], "GET", "/api/state", ""); got != 401 {
		t.Errorf("revoked token: %d", got)
	}
}
