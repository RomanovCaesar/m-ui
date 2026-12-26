package app

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func sudokuV2TestInbound() Inbound {
	return Inbound{Name: "s2", Type: "sudoku", Listen: "0.0.0.0", Port: 20001, Enabled: true, Sudoku: SudokuSettings{Version: 2},
		Clients: []Client{{Name: "alice", Username: "alice", Enabled: true}, {Name: "bob", Username: "bob", Enabled: true}}}
}

func TestSudokuV2SeveralClients(t *testing.T) {
	m := newEmptyImportManager(t)
	if err := m.saveInbound(sudokuV2TestInbound()); err != nil {
		t.Fatal(err)
	}
	saved := m.state.Inbounds[0]
	if len(saved.Clients) != 2 || !validSudokuTestKey(saved.Clients[0].Password) || saved.Clients[0].Password == saved.Clients[1].Password {
		t.Fatalf("clients did not get keys of their own: %d", len(saved.Clients))
	}
	if saved.Sudoku.ServerPublicKey == "" || saved.Sudoku.ServerPublicKey == saved.Sudoku.ServerKey {
		t.Fatal("no server public key")
	}
	config, err := managedInboundConfig(saved)
	if err != nil {
		t.Fatal(err)
	}
	users := config["users"].([]map[string]any)
	if len(users) != 2 || users[1]["alias"] != "bob" || config["key"] != saved.Sudoku.ServerKey {
		t.Fatalf("unexpected listener: %v", config)
	}
	for _, user := range users {
		if user["key"] == saved.Clients[0].Password || user["key"] == saved.Clients[1].Password {
			t.Fatal("the listener holds a client's private key")
		}
	}
	for _, key := range []string{"aead-method", "table-type", "httpmask", "enable-pure-downlink"} {
		if _, ok := config[key]; ok {
			t.Errorf("v2 listener carries the v1 key %s", key)
		}
	}
	// A third client, saved from the client dialog, without a key.
	if err := m.saveClient(saved.ID, Client{Name: "carol", Username: "carol", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	saved = m.state.Inbounds[0]
	if len(saved.Clients) != 3 || !validSudokuTestKey(saved.Clients[2].Password) {
		t.Fatal("the new client has no key")
	}
	if err := m.saveClient(saved.ID, Client{Name: "dave", Username: "dave", Password: saved.Clients[0].Password, Enabled: true}); err == nil {
		t.Error("a duplicate key was accepted")
	}
	if err := m.deleteClient(saved.ID, saved.Clients[2].ID); err != nil {
		t.Fatal(err)
	}
	if soleClientOwnsTraffic(m.state.Inbounds[0]) {
		t.Error("v2 traffic is reported per user")
	}
	back := m.state.Inbounds[0]
	back.Sudoku.Version = 1
	if err := m.saveInbound(back); err == nil || len(m.state.Inbounds[0].Clients) != 2 {
		t.Errorf("switching two clients to v1 must be refused, not drop one: %v", err)
	}
}

func validSudokuTestKey(value string) bool {
	_, ok := sudokuPrivateKey(value)
	return ok
}

func TestSudokuV2Validation(t *testing.T) {
	for name, change := range map[string]func(*Inbound){
		"server key": func(in *Inbound) { in.Sudoku.ServerKey = "abc" },
		"client key": func(in *Inbound) { in.Clients[0].Password = "passphrase" },
		"table":      func(in *Inbound) { in.Sudoku.TableType = "up_ascii_down_entropy" },
		"udp mode":   func(in *Inbound) { in.Sudoku.UDPMode = "maybe" },
		"force mask": func(in *Inbound) { in.Sudoku.UDPMode, in.Sudoku.HTTPMask = "force", true },
		"padding":    func(in *Inbound) { in.Sudoku.PaddingEnabled, in.Sudoku.PaddingMax = true, 101 },
		"fallback":   func(in *Inbound) { in.Sudoku.Fallback = "nowhere" },
		"no clients": func(in *Inbound) { in.Clients = nil },
		"version":    func(in *Inbound) { in.Sudoku.Version = 3 },
	} {
		in := sudokuV2TestInbound()
		change(&in)
		if err := newEmptyImportManager(t).saveInbound(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// The core prints the credential for a private key; ours must be the same.
func TestSudokuCredentialMatchesCore(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	if coreVersionBefore(compatCoreVersion(t, core), newProtocolsMinCore) {
		t.Skip("needs " + newProtocolsMinCore)
	}
	output, err := exec.Command(core, "generate", "sudoku-v2-user").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	var private, credential string
	for _, value := range regexp.MustCompile(`[A-Za-z0-9_-]{43,}`).FindAllString(string(output), -1) {
		switch data, _ := base64.RawURLEncoding.DecodeString(value); len(data) {
		case 32:
			private = value
		case sudokuCredentialLength:
			credential = value
		}
	}
	if got, _ := sudokuCredential(private); credential == "" || got != credential {
		t.Fatal("the credential differs from the core's")
	}
}

func TestNewProtocolsNeedNewCore(t *testing.T) {
	naive := Inbound{Name: "n", Type: "naive"}
	for _, in := range []Inbound{naive, sudokuV2TestInbound()} {
		if err := checkCoreFeatures([]Inbound{in}, nil, "v1.19.35"); err == nil {
			t.Errorf("%s: old core accepted", in.Type)
		}
		if err := checkCoreFeatures([]Inbound{in}, nil, "v1.19.36"); err != nil {
			t.Error(err)
		}
	}
	if err := checkCoreFeatures(nil, []MihomoOutbound{{Name: "o", Kind: "proxy", Type: "naive"}}, "v1.19.35"); err == nil {
		t.Error("naive outbound on an old core accepted")
	}
	if err := checkCoreFeatures([]Inbound{{Type: "sudoku"}}, nil, "v1.19.30"); err != nil {
		t.Errorf("Sudoku v1 does not need the new core: %v", err)
	}
}

func naiveTestInbound(t *testing.T) Inbound {
	cert, key := xrayTestPEM(t)
	return Inbound{Name: "n", Type: "naive", Listen: "0.0.0.0", Port: 20002, Enabled: true, TLS: true, TLSServerName: "example.com",
		Certificate: cert, PrivateKey: key, CertificateMode: "content", Clients: []Client{{Name: "alice", Username: "alice", Password: "p@ss", Enabled: true}}}
}

func TestNaiveInbound(t *testing.T) {
	m := newEmptyImportManager(t)
	in := naiveTestInbound(t)
	in.Naive = TrustTunnelSettings{Network: "tcp,udp", CongestionController: "bbr"}
	if err := m.saveInbound(in); err != nil {
		t.Fatal(err)
	}
	saved := m.state.Inbounds[0]
	config, err := managedInboundConfig(saved)
	if err != nil {
		t.Fatal(err)
	}
	if config["type"] != "naive" || config["certificate"] == nil || config["congestion-controller"] != "bbr" {
		t.Fatalf("unexpected listener: %v", config)
	}
	for _, key := range []string{"allow-insecure", "mux-option"} {
		if _, ok := config[key]; ok {
			t.Errorf("naive has no %s", key)
		}
	}
	if err := m.saveClient(saved.ID, Client{Name: "a:b", Username: "a:b", Password: "x", Enabled: true}); err == nil {
		t.Error("a username with a colon stops the listener")
	}
	proxy := subscriptionProxy(saved, saved.Clients[0], "example.com")
	if proxy["protocol"] != "https" || proxy["udp"] != true || proxy["udp-over-tcp"] != true || proxy["sni"] != "example.com" {
		t.Errorf("unexpected node: %v", proxy)
	}
	if _, ok := proxy["skip-cert-verify"]; ok {
		t.Error("naive clients cannot skip the certificate check")
	}

	link := subscriptionShareURL(saved, saved.Clients[0], "example.com")
	items, err := parseMihomoShareLink(link)
	if err != nil || len(items) != 1 {
		t.Fatalf("%s: %v", link, err)
	}
	if got := items[0]; got.Type != "naive" || got.Username != "alice" || got.Password != "p@ss" || got.SNI != "example.com" || got.NaiveProtocol != "https" || !got.UDP || got.Port != 20002 {
		t.Errorf("the link does not survive a round trip: %+v", got)
	}
	saved.Naive.Network = "udp"
	if link := subscriptionShareURL(saved, saved.Clients[0], "example.com"); !strings.HasPrefix(link, "naive+quic://") {
		t.Error(link)
	}
}

func TestNaiveWithoutCertificate(t *testing.T) {
	in := naiveTestInbound(t)
	in.TLS, in.Certificate, in.PrivateKey, in.CertificateMode, in.TLSServerName = false, "", "", "", ""
	if err := newEmptyImportManager(t).saveInbound(in); err == nil {
		t.Error("credentials would cross the network in the clear")
	}
	in.Listen = "127.0.0.1"
	if err := newEmptyImportManager(t).saveInbound(in); err != nil {
		t.Errorf("behind a local reverse proxy: %v", err)
	}
	if !subscriptionUnsupported(in) {
		t.Error("clients cannot reach a loopback listener")
	}
	in.Naive.Network = "udp"
	if err := newEmptyImportManager(t).saveInbound(in); err == nil {
		t.Error("QUIC needs a certificate")
	}
}

func TestNaiveNodeSkippedForOldClients(t *testing.T) {
	for agent, skip := range map[string]bool{
		"clash.meta/v1.19.30": true, "mihomo/1.19.35": true, "clash.meta/v1.19.36": false, "clash-verge/v2.3.0": false, "m-ui-client/1": false, "": false,
		"ClashMetaForAndroid/2.11.0 clash.meta/1.18.5": true,
	} {
		if got := clientCoreLacksNaive(agent); got != skip {
			t.Errorf("%q: %v", agent, got)
		}
	}
	in := naiveTestInbound(t)
	snapshot := subscriptionSnapshot{Clients: []subscriptionClient{{Inbound: in, Client: in.Clients[0]}}}
	if len(subscriptionProxies(snapshot, "example.com")) != 1 {
		t.Fatal("no naive node")
	}
	snapshot.SkipNaive = true
	if len(subscriptionProxies(snapshot, "example.com")) != 0 {
		t.Error("the node was not left out")
	}
	if singboxOutbound(in, in.Clients[0], "example.com") != nil {
		t.Error("sing-box output has no naive support")
	}
}

func TestNewProtocolsImportFromYAML(t *testing.T) {
	m := newEmptyImportManager(t)
	source := sudokuV2TestInbound()
	source.Sudoku.UDPMode, source.Sudoku.PaddingEnabled, source.Sudoku.PaddingMax = "off", true, 25
	if err := m.saveInbound(source); err != nil {
		t.Fatal(err)
	}
	naive := naiveTestInbound(t)
	naive.Naive.Network = "tcp,udp"
	if err := m.saveInbound(naive); err != nil {
		t.Fatal(err)
	}
	for _, original := range m.state.Inbounds {
		listener, err := managedInboundConfig(original)
		if err != nil {
			t.Fatal(err)
		}
		data, err := marshalYAML(listener)
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseMihomoInboundYAML(string(data))
		if err != nil {
			t.Fatalf("%s: %v\n%s", original.Type, err, data)
		}
		if err := newEmptyImportManager(t).saveInbound(got); err != nil {
			t.Fatalf("%s: %v", original.Type, err)
		}
		if len(got.Clients) != len(original.Clients) || got.Clients[0].Username != "alice" {
			t.Fatalf("%s: clients %+v", original.Type, got.Clients)
		}
		if original.Type == "naive" {
			if got.Naive.Network != "tcp,udp" {
				t.Errorf("network %q", got.Naive.Network)
			}
			continue
		}
		if !sudokuV2(got) || got.Sudoku.UDPMode != "off" || got.Sudoku.PaddingMax != 25 || got.Sudoku.ServerKey != original.Sudoku.ServerKey {
			t.Errorf("sudoku settings lost: %+v", got.Sudoku)
		}
		want, _ := sudokuCredential(original.Clients[0].Password)
		if have, _ := sudokuCredential(got.Clients[0].Password); have != want {
			t.Error("the imported credential changed")
		}
		// The server never had the private key, so there is no node to offer.
		if subscriptionProxy(got, got.Clients[0], "example.com") != nil {
			t.Error("a node without a private key")
		}
	}
}

// Editing an inbound with several clients must not send only the first one:
// the server replaces the client list with what the form sends.
func TestInboundFormKeepsAllClients(t *testing.T) {
	page, err := os.ReadFile("web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "&&!(app.editing&&clients.length>1)") || !strings.Contains(string(page), "const draftClients=type==='snell'?") {
		t.Error("the inbound form cuts the client list while editing")
	}
}

func TestNaiveOutboundKeepsYAMLOnlyOptions(t *testing.T) {
	items, err := parseMihomoOutboundYAML("name: n\ntype: naive\nserver: example.com\nport: 443\nusername: u\npassword: p\nprotocol: quic\nudp: true\nudp-over-tcp: true\nca: test-ca\ninsecure-concurrency: 2\n")
	if err != nil || len(items) != 1 {
		t.Fatal(err)
	}
	config := mihomoProxyConfig(items[0])
	if config["ca"] != "test-ca" || config["protocol"] != "quic" || config["udp-over-tcp"] != true || fmt.Sprint(config["insecure-concurrency"]) != "2" {
		t.Errorf("%v", config)
	}
	// Edited in the form: the YAML-only options stay.
	edited := items[0]
	edited.NaiveProtocol, edited.UDP = "https", false
	merged, err := mergeOutboundForm(edited)
	if err != nil {
		t.Fatal(err)
	}
	if merged["protocol"] != "https" || merged["ca"] != "test-ca" || merged["udp-over-tcp"] == true {
		t.Errorf("%v", merged)
	}
	items[0].Native["protocol"] = "h2"
	if _, err := normalizeMihomoOutbounds(items); err == nil {
		t.Error("an unknown protocol was accepted")
	}
}
