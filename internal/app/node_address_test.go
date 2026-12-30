package app

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNodeAddressIsAnIPOrADomain(t *testing.T) {
	for input, want := range map[string]string{"": "", " 1.1.1.1 ": "1.1.1.1", "jp.example.com": "jp.example.com", "[2001:DB8::1]": "2001:db8::1", "2001:db8::1": "2001:db8::1"} {
		if got, err := normalizeNodeAddress(input); err != nil || got != want {
			t.Fatalf("%q = %q, %v, want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"https://a.com", "a.com:443", "1.1.1.1:443", "a.com/x", "0.0.0.0", "::", "1.1.1", "1.1.1.1.1", "fe80::1%eth0", "[a.com]", "a\nb", "a, b"} {
		if got, err := normalizeNodeAddress(input); err == nil {
			t.Fatalf("%q was accepted as %q", input, got)
		}
	}
}

func nodeAddressApp(t *testing.T) (*App, string) {
	t.Helper()
	manager := &CoreManager{dataDir: t.TempDir(), state: State{Settings: Settings{SubscriptionPath: "/sub1234567890abcdef", ClashPath: "/clash"}}}
	client := Client{Name: "alice", Username: "alice", Password: "secret", Enabled: true}
	for _, inbound := range []Inbound{
		{Name: "plain", Type: "mixed", Port: 21001, Enabled: true, SimpleAuthEnabled: true, SimpleAuthConfigured: true, Clients: []Client{client}},
		{Name: "relay", Type: "mixed", Port: 21002, NodeAddress: "relay.example.com", NodePort: 40002, Enabled: true, SimpleAuthEnabled: true, SimpleAuthConfigured: true, Clients: []Client{client}},
	} {
		if err := manager.saveInbound(inbound); err != nil {
			t.Fatal(err)
		}
	}
	manager.mu.Lock()
	manager.state.SubscriptionTokens = map[string]string{"alice": "abcdefghijklmnop"}
	path := subscriptionPublicPath(manager.state.Settings, "abcdefghijklmnop")
	manager.mu.Unlock()
	return &App{manager: manager}, path
}

func nodeAddressLinks(t *testing.T, app *App, path string) string {
	t.Helper()
	snapshot, _, ok := app.subscriptionSnapshot(path)
	if !ok {
		t.Fatal("no subscription")
	}
	links := strings.Join(nodeURLs(subscriptionLinks(snapshot, "100.64.0.1")), "\n")
	clash, err := buildMihomoSubscription(snapshot, "100.64.0.1")
	if err != nil {
		t.Fatal(err)
	}
	outbounds, _ := singboxNodeOutbounds(snapshot, "100.64.0.1")
	for _, item := range outbounds {
		outbound := item.(map[string]any)
		if name := outbound["tag"].(string); strings.HasPrefix(name, "relay") && (outbound["server"] != "relay.example.com" || outbound["server_port"] != 40002) {
			t.Fatalf("sing-box: %v", outbound)
		}
	}
	return links + "\n" + string(clash)
}

func TestNodeAddressInSubscriptions(t *testing.T) {
	app, path := nodeAddressApp(t)
	out := nodeAddressLinks(t, app, path)
	for _, want := range []string{"@100.64.0.1:21001#", "@relay.example.com:40002#", `server: "100.64.0.1"`, `server: "relay.example.com"`, "port: 40002"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	app.manager.state.Settings.NodeAddress = "2001:db8::1"
	out = nodeAddressLinks(t, app, path)
	if strings.Contains(out, "100.64.0.1") || !strings.Contains(out, "@[2001:db8::1]:21001#") || !strings.Contains(out, "relay.example.com") {
		t.Fatalf("panel node address not used:\n%s", out)
	}
	if strings.Contains(out, `server: "[`) {
		t.Fatalf("a Mihomo server must not be in brackets:\n%s", out)
	}
}

// A paired panel sends its own address along; the panel that serves the merged
// subscription must not put its own in its place.
func TestPairedPanelKeepsItsNodeAddress(t *testing.T) {
	remote, _ := nodeAddressApp(t)
	remote.manager.state.Settings.NodeAddress = "2.2.2.2"
	inbounds, _, err := remote.crossPanelPullInbounds()
	if err != nil {
		t.Fatal(err)
	}
	if inbounds[0].NodeAddress != "2.2.2.2" || inbounds[1].NodeAddress != "relay.example.com" || inbounds[1].NodePort != 40002 {
		t.Fatalf("pulled inbounds: %+v", inbounds)
	}
	item := subscriptionClient{Inbound: inbounds[0], Client: inbounds[0].Clients[0], Server: "100.64.0.2"}
	if _, server := item.target("100.64.0.1"); server != "2.2.2.2" {
		t.Fatalf("server = %q", server)
	}
	// An older panel sends no address: the paired endpoint is used as before.
	item.Inbound.NodeAddress = ""
	if _, server := item.target("100.64.0.1"); server != "100.64.0.2" {
		t.Fatalf("server = %q", server)
	}
	item.Inbound.NodeAddress, item.Inbound.NodePort = "bad\nvalue", 70000
	if in, server := item.target("100.64.0.1"); server != "100.64.0.2" || in.Port != 21001 {
		t.Fatalf("invalid values were used: %q %d", server, in.Port)
	}
}

func TestInboundSyncLeavesNodeAddressBehind(t *testing.T) {
	source, _ := nodeAddressApp(t)
	in := source.manager.state.Inbounds[1]
	state := State{}
	if _, err := mergeSyncedInbound(&state, "peer", in); err != nil {
		t.Fatal(err)
	}
	if got := state.Inbounds[0]; got.NodeAddress != "" || got.NodePort != 0 {
		t.Fatalf("the address of the sending panel was copied: %+v", got)
	}
	state.Inbounds[0].NodeAddress, state.Inbounds[0].NodePort = "3.3.3.3", 50000
	if _, err := mergeSyncedInbound(&state, "peer", in); err != nil {
		t.Fatal(err)
	}
	if got := state.Inbounds[0]; got.NodeAddress != "3.3.3.3" || got.NodePort != 50000 {
		t.Fatalf("the target's own address was lost: %+v", got)
	}
}

func TestIPv6HostInShareLinksIsBracketed(t *testing.T) {
	inbound := Inbound{Name: "v6", Type: "vmess", Port: 443}
	client := Client{Name: "a", UUID: "u"}
	link := subscriptionShareURL(inbound, client, "2001:db8::1")
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, "vmess://"))
	if err != nil || !strings.Contains(string(data), `"add":"2001:db8::1"`) {
		t.Fatalf("%s %v", data, err)
	}
	inbound.Type = "vless"
	if link := subscriptionShareURL(inbound, client, "2001:db8::1"); !strings.Contains(link, "@[2001:db8::1]:443?") {
		t.Fatal(link)
	}
}

// The subscription page used to print US dates in every language.
func TestSubscriptionPageDatesFollowItsLanguage(t *testing.T) {
	app, path := nodeAddressApp(t)
	expiry := time.Now().Add(48 * time.Hour).UnixMilli()
	for i := range app.manager.state.Inbounds {
		app.manager.state.Inbounds[i].Clients[0].ExpiryTime = expiry
		app.manager.state.Inbounds[i].Clients[0].LastOnline = "2026-12-28T10:00:00Z"
	}
	request := httptest.NewRequest(http.MethodGet, "http://panel.example.com"+path, nil)
	snapshot, _, _ := app.subscriptionSnapshot(path)
	recorder := httptest.NewRecorder()
	if err := renderSubscriptionPage(recorder, request, snapshot, nil); err != nil {
		t.Fatal(err)
	}
	page := recorder.Body.String()
	for _, id := range []string{"last-online-value", "expiry-value"} {
		if !regexp.MustCompile(`id="` + id + `" data-time="\d{13}"`).MatchString(page) {
			t.Fatalf("%s has no timestamp", id)
		}
	}
	if !strings.Contains(page, "new Date(time).toLocaleString(") {
		t.Fatal("the page does not format its dates")
	}
	source, err := os.ReadFile("internal/app/subscription.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "1/2/2006") {
		t.Fatal("subscription.go formats US dates again")
	}
}
