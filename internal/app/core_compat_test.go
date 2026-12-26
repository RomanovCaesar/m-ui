package app

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// compatCase is one inbound the panel can create and the client that uses it.
// client nil means the node from the panel's own subscription.
type compatCase struct {
	name    string
	inbound Inbound
	client  map[string]any
	noUDP   bool
	// keepAlive leaves closing to the client: when the target closes first,
	// tlsmirror drops data it already received (a race in the core's Conn.Read,
	// the same in v1.19.34 and v1.19.36).
	keepAlive bool
	// edit completes the subscription node.
	edit func(map[string]any)
	// since is the first core with the protocol.
	since string
}

// compatBench holds one inbound of every kind in a manager, a client core
// configuration with one local mixed port per inbound, and the test targets.
type compatBench struct {
	m            *CoreManager
	cases        []compatCase
	local        map[string]int // case name -> local port of the client core; 0 is not supported by the cores
	clientConfig []byte
	body         []byte
	plain        string // HTTP server that sends body
	echo         *net.UDPAddr
}

func newCompatBench(t *testing.T, core, clientCore string) *compatBench {
	t.Helper()
	// Both cores run on 127.0.0.1. The core's loopback check compares ports without
	// telling TCP from UDP, so a QUIC client whose UDP port happens to equal one of
	// the server's outbound TCP ports would be refused.
	t.Setenv("DISABLE_LOOPBACK_DETECTOR", "true")

	certPEM, keyPEM := xrayTestPEM(t)
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("m-ui compat "), 40000)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
	plain, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { plain.Close() })
	go func() { _ = http.Serve(plain, handler) }()
	// The site Reality, ShadowTLS, RestTLS, JLS and tlsmirror hide behind.
	cover, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}, NextProtos: []string{"h2", "http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cover.Close() })
	go func() { _ = http.Serve(cover, handler) }()
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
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
	dest := cover.Addr().String()

	realityKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	reality := RealitySettings{Enabled: true, Dest: dest, ServerNames: "example.com", ShortIDs: "0123456789abcdef",
		PrivateKey: base64.RawURLEncoding.EncodeToString(realityKey.Bytes()), PublicKey: base64.RawURLEncoding.EncodeToString(realityKey.PublicKey().Bytes())}
	const uuid, password = "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c11", "compat-password"
	psk := func(n int, fill byte) string {
		return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, n))
	}
	withTLS := func(in Inbound) Inbound {
		in.TLS, in.Certificate, in.PrivateKey, in.CertificateMode = true, certPEM, keyPEM, "content"
		in.TLSServerName, in.AllowInsecure = "example.com", true
		return in
	}
	noInsecure := func(in Inbound) Inbound { in.AllowInsecure = false; return in }
	trustCA := func(proxy map[string]any) { proxy["ca"] = certPEM }
	mkcp := MKCPSettings{Enabled: true, MTU: 1350, TTI: 50, UplinkCapacity: 20, DownlinkCapacity: 50, ReadBuffer: 2, WriteBuffer: 2, Header: "none"}
	ssClient := func(plugin string, opts map[string]any) map[string]any {
		return map[string]any{"type": "ss", "cipher": "aes-128-gcm", "password": password, "udp": plugin == "kcptun", "plugin": plugin, "plugin-opts": opts, "client-fingerprint": "chrome"}
	}
	sudoku := func(table string) map[string]any {
		return map[string]any{"type": "sudoku", "key": uuid, "aead-method": "chacha20-poly1305", "table-type": table, "enable-pure-downlink": true}
	}
	cases := []compatCase{
		{name: "mixed", inbound: Inbound{Type: "mixed", UDP: true, SimpleAuthEnabled: true, SimpleAuthConfigured: true}},
		{name: "socks", inbound: Inbound{Type: "socks", UDP: true, SimpleAuthEnabled: true, SimpleAuthConfigured: true}},
		{name: "http", inbound: Inbound{Type: "http", SimpleAuthEnabled: true, SimpleAuthConfigured: true}, noUDP: true},
		{name: "ss-aead", inbound: Inbound{Type: "shadowsocks", Cipher: "aes-128-gcm", UDP: true}},
		{name: "ss-2022", inbound: Inbound{Type: "shadowsocks", Cipher: "2022-blake3-aes-256-gcm", UDP: true, Password: psk(32, 1),
			Clients: []Client{{Name: "a", Username: "a", Password: psk(32, 2), Enabled: true}, {Name: "b", Username: "b", Password: psk(32, 3), Enabled: true}}}},
		{name: "ss-obfs", inbound: Inbound{Type: "shadowsocks", Cipher: "aes-128-gcm", UDP: true, Host: "example.com", SimpleObfs: SimpleObfsSettings{Enabled: true, Mode: "http"}}},
		{name: "ss-shadowtls", inbound: Inbound{Type: "shadowsocks", Cipher: "aes-128-gcm", ShadowTLS: ShadowTLSSettings{Enabled: true, Version: 3, Password: password, Dest: dest}}, noUDP: true,
			client: ssClient("shadow-tls", map[string]any{"host": "example.com", "password": password, "version": 3, "skip-cert-verify": true})},
		{name: "ss-jls", inbound: Inbound{Type: "shadowsocks", Cipher: "aes-128-gcm", JLS: JLSSettings{Enabled: true, Username: "u", Password: password, Dest: dest, SNI: "example.com"}}, noUDP: true,
			client: ssClient("jls", map[string]any{"host": "example.com", "username": "u", "password": password})},
		{name: "ss-kcptun", inbound: Inbound{Type: "shadowsocks", Cipher: "aes-128-gcm", UDP: true, KcpTun: KcpTunSettings{Enabled: true, Key: password, Crypt: "aes", Mode: "fast"}}, noUDP: true,
			client: ssClient("kcptun", map[string]any{"key": password, "crypt": "aes", "mode": "fast"})},
		{name: "snell-4", inbound: Inbound{Type: "snell", UDP: true, Snell: SnellSettings{Version: 4}},
			client: map[string]any{"type": "snell", "psk": password, "version": 4, "udp": true}},
		{name: "snell-obfs", inbound: Inbound{Type: "snell", UDP: true, Snell: SnellSettings{Version: 3, ObfsMode: "http"}},
			client: map[string]any{"type": "snell", "psk": password, "version": 3, "udp": true, "obfs-opts": map[string]any{"mode": "http", "host": "example.com"}}},
		{name: "vmess-tcp", inbound: Inbound{Type: "vmess"}},
		{name: "vmess-ws-tls", inbound: withTLS(Inbound{Type: "vmess", Network: "ws", WSPath: "/ws", Host: "example.com"})},
		{name: "vmess-grpc-tls", inbound: withTLS(Inbound{Type: "vmess", Network: "grpc", GRPCServiceName: "svc"})},
		{name: "vmess-mkcp", inbound: Inbound{Type: "vmess", Network: "mkcp", MKCP: mkcp}},
		{name: "vmess-tlsmirror", inbound: Inbound{Type: "vmess", TLSMirror: TLSMirrorSettings{Enabled: true, PrimaryKey: psk(32, 7), Dest: dest}}, keepAlive: true,
			client: map[string]any{"type": "vmess", "uuid": uuid, "alterId": 0, "cipher": "auto", "udp": true, "tls": true, "servername": "example.com", "skip-cert-verify": true, "client-fingerprint": "chrome",
				"tlsmirror-opts": map[string]any{"primary-key": psk(32, 7)}}},
		{name: "vless-tls-vision", inbound: withTLS(Inbound{Type: "vless", Clients: []Client{{Name: "c", Username: "c", UUID: uuid, Flow: "xtls-rprx-vision", Enabled: true}}})},
		{name: "vless-reality-vision", inbound: Inbound{Type: "vless", Reality: reality, Clients: []Client{{Name: "c", Username: "c", UUID: uuid, Flow: "xtls-rprx-vision", Enabled: true}}}},
		{name: "vless-reality-grpc", inbound: Inbound{Type: "vless", Network: "grpc", GRPCServiceName: "svc", Reality: reality}},
		{name: "vless-ws-tls", inbound: withTLS(Inbound{Type: "vless", Network: "ws", WSPath: "/ws"})},
		{name: "vless-xhttp-tls", inbound: withTLS(Inbound{Type: "vless", Network: "xhttp", XHTTP: XHTTPSettings{Enabled: true, Path: "/x", Mode: "auto", XPaddingBytes: "100-1000", ScMaxEachPostBytes: "1000000", ScStreamUpServerSecs: "20-80", ScMaxBufferedPosts: "30"}})},
		{name: "vless-xhttp-reality", inbound: Inbound{Type: "vless", Network: "xhttp", Reality: reality, XHTTP: XHTTPSettings{Enabled: true, Path: "/x", Mode: "packet-up"}}},
		{name: "vless-shadowtls", inbound: Inbound{Type: "vless", ShadowTLS: ShadowTLSSettings{Enabled: true, Version: 3, Password: password, Dest: dest}},
			client: map[string]any{"type": "vless", "uuid": uuid, "udp": true, "tls": true, "servername": "example.com", "skip-cert-verify": true, "client-fingerprint": "chrome", "shadow-tls-opts": map[string]any{"version": 3, "password": password}}},
		{name: "vless-restls", inbound: Inbound{Type: "vless", RestTLS: RestTLSSettings{Enabled: true, Password: password, Dest: dest}},
			client: map[string]any{"type": "vless", "uuid": uuid, "udp": true, "tls": true, "servername": "example.com", "skip-cert-verify": true, "client-fingerprint": "chrome", "restls-opts": map[string]any{"password": password, "version-hint": "tls13"}}},
		{name: "trojan-tls", inbound: withTLS(Inbound{Type: "trojan"})},
		{name: "trojan-ws-tls", inbound: withTLS(Inbound{Type: "trojan", Network: "ws", WSPath: "/ws"})},
		{name: "trojan-reality", inbound: Inbound{Type: "trojan", Reality: reality}},
		{name: "trojan-ss", inbound: withTLS(Inbound{Type: "trojan", TrojanSS: TrojanSSSettings{Enabled: true, Method: "aes-128-gcm", Password: "ss-layer"}}),
			client: map[string]any{"type": "trojan", "password": password, "udp": true, "sni": "example.com", "skip-cert-verify": true, "ss-opts": map[string]any{"enabled": true, "method": "aes-128-gcm", "password": "ss-layer"}}},
		{name: "hysteria2", inbound: withTLS(Inbound{Type: "hysteria2", Hysteria: HysteriaSettings{Obfs: "salamander", ObfsPassword: password}})},
		{name: "tuic", inbound: withTLS(Inbound{Type: "tuic", TUIC: TUICSettings{CongestionController: "bbr", ALPN: "h3"}})},
		{name: "anytls", inbound: withTLS(Inbound{Type: "anytls"})},
		{name: "mieru-tcp", inbound: Inbound{Type: "mieru", Mieru: MieruSettings{Transport: "TCP"}}},
		{name: "mieru-udp", inbound: Inbound{Type: "mieru", Mieru: MieruSettings{Transport: "UDP", UserHintIsMandatory: true}}},
		{name: "sudoku-default", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{EnablePureDownlink: true}}, client: sudoku("prefer_entropy")},
		{name: "sudoku-padding", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{EnablePureDownlink: true, TableType: "prefer_ascii", PaddingEnabled: true, PaddingMin: 5, PaddingMax: 40}}, client: sudoku("prefer_ascii")},
		{name: "shadowquic", inbound: Inbound{Type: "shadowquic", ShadowQuic: ShadowQuicSettings{JLSAddr: dest, JLSSNI: "example.com", ALPN: "h3"}},
			client: map[string]any{"type": "shadowquic", "username": "c", "password": password, "sni": "example.com", "alpn": []string{"h3"}, "udp": true}},
		{name: "trusttunnel-h2", inbound: noInsecure(withTLS(Inbound{Type: "trusttunnel", TrustTunnel: TrustTunnelSettings{Network: "tcp,udp", CongestionController: "bbr"}})),
			client: map[string]any{"type": "trusttunnel", "username": "c", "password": password, "sni": "example.com", "skip-cert-verify": true, "udp": true}},
		{name: "trusttunnel-quic", inbound: noInsecure(withTLS(Inbound{Type: "trusttunnel", TrustTunnel: TrustTunnelSettings{Network: "tcp,udp"}})),
			client: map[string]any{"type": "trusttunnel", "username": "c", "password": password, "sni": "example.com", "skip-cert-verify": true, "udp": true, "quic": true, "alpn": []string{"h3"}}},
		{name: "naive-h2", inbound: noInsecure(withTLS(Inbound{Type: "naive", Naive: TrustTunnelSettings{Network: "tcp,udp", CongestionController: "bbr"}})), edit: trustCA, since: newProtocolsMinCore},
		{name: "naive-quic", inbound: noInsecure(withTLS(Inbound{Type: "naive", Naive: TrustTunnelSettings{Network: "udp"}})), edit: trustCA, since: newProtocolsMinCore},
		{name: "sudoku2-default", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{Version: 2}}, since: newProtocolsMinCore},
		{name: "sudoku2-udp-off", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{Version: 2, UDPMode: "off", TableType: "prefer_entropy", PaddingEnabled: true, PaddingMax: 40, Fallback: dest}}, since: newProtocolsMinCore},
		{name: "sudoku2-force", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{Version: 2, UDPMode: "force"}}, since: newProtocolsMinCore},
		{name: "sudoku2-httpmask", inbound: Inbound{Type: "sudoku", Sudoku: SudokuSettings{Version: 2, HTTPMask: true}}, since: newProtocolsMinCore},
	}

	m := newEmptyImportManager(t)
	m.state.Settings.CorePath = core
	serverVersion, clientVersion := compatCoreVersion(t, core), compatCoreVersion(t, clientCore)
	proxies, listeners := make([]any, 0), make([]any, 0)
	local := map[string]int{}
	for index := range cases {
		c := &cases[index]
		if since := c.since; coreVersionBefore(serverVersion, since) || coreVersionBefore(clientVersion, since) {
			t.Logf("%s: needs %s on both ends", c.name, since)
			continue
		}
		in := c.inbound
		in.Name, in.Listen, in.Port, in.Enabled = c.name, "127.0.0.1", compatPort(t), true
		if in.Clients == nil {
			in.Clients = []Client{{Name: "c", Username: "c", Password: password, UUID: uuid, Enabled: true}}
			if in.Type == "sudoku" && in.Sudoku.Version != 2 {
				in.Clients[0].Password = uuid
			}
			if in.Sudoku.Version == 2 {
				in.Clients[0].Password = ""
			}
		}
		if err := m.saveInbound(in); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		saved := m.state.Inbounds[len(m.state.Inbounds)-1]
		proxy := c.client
		if proxy == nil {
			proxy = subscriptionProxy(saved, saved.Clients[0], "127.0.0.1")
			// Rules skip a node without udp, so its UDP traffic would go elsewhere.
			if udp, listed := proxy["udp"]; !c.noUDP && proxy["type"] != "hysteria2" && proxy["type"] != "tuic" && proxy["type"] != "sudoku" && (!listed || udp != true) {
				t.Errorf("%s: the subscription node does not offer UDP", c.name)
			}
		}
		if proxy != nil && c.edit != nil {
			c.edit(proxy)
		}
		if proxy == nil {
			t.Fatalf("%s: no client", c.name)
		}
		proxy["name"], proxy["server"], proxy["port"] = c.name, "127.0.0.1", saved.Port
		proxies = append(proxies, proxy)
		local[c.name] = compatPort(t)
		listeners = append(listeners, map[string]any{"name": c.name, "type": "mixed", "listen": "127.0.0.1", "port": local[c.name], "udp": true, "proxy": c.name})
	}
	m.state.Settings.APIAddress = fmt.Sprintf("127.0.0.1:%d", compatPort(t))
	clientConfig, err := marshalYAML(map[string]any{"mode": "rule", "log-level": "warning", "ipv6": false, "proxies": proxies, "listeners": listeners, "rules": []any{"MATCH,DIRECT"}})
	if err != nil {
		t.Fatal(err)
	}
	return &compatBench{m: m, cases: cases, local: local, clientConfig: clientConfig, body: body, plain: plain.Addr().String(), echo: echo.LocalAddr().(*net.UDPAddr)}
}

// TestRealCoreCarriesEveryInbound starts a real core with one inbound of every
// kind the panel can create and sends TCP and UDP data through each of them.
// `mihomo -t` is no substitute: it accepts listeners that then fail to start
// and fields the core no longer reads.
//
//	MUI_TEST_CORE         the server's core
//	MUI_TEST_CLIENT_CORE  the client's core, default the same; set it to an
//	                      older release to check that existing clients still work
func TestRealCoreCarriesEveryInbound(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	clientCore := valueOr(os.Getenv("MUI_TEST_CLIENT_CORE"), core)
	bench := newCompatBench(t, core, clientCore)
	serverConfig, err := bench.m.renderConfig()
	if err != nil {
		t.Fatal(err)
	}
	serverLog := startCompatCore(t, core, serverConfig)
	clientLog := startCompatCore(t, clientCore, bench.clientConfig)
	time.Sleep(1500 * time.Millisecond)
	for _, line := range strings.Split(serverLog(), "\n") {
		if strings.Contains(line, "listen err") || strings.Contains(line, "level=fatal") {
			t.Errorf("server: %s", line)
		}
	}

	var wait sync.WaitGroup
	for _, c := range bench.cases {
		if bench.local[c.name] == 0 {
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			address := fmt.Sprintf("127.0.0.1:%d", bench.local[c.name])
			if err := compatFetch(address, "http://"+bench.plain+"/", bench.body, c.keepAlive); err != nil {
				t.Errorf("%s TCP: %v", c.name, err)
			}
			if c.noUDP {
				return
			}
			if err := compatUDP(address, bench.echo); err != nil {
				t.Errorf("%s UDP: %v", c.name, err)
			}
		}()
	}
	wait.Wait()
	if t.Failed() {
		t.Logf("client log:\n%s\nserver log:\n%s", clientLog(), serverLog())
	}
}

func compatCoreVersion(t *testing.T, core string) string {
	t.Helper()
	output, err := exec.Command(core, "-v").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range strings.Fields(string(output)) {
		if _, ok := parseCoreVersion(field); ok {
			return field
		}
	}
	return ""
}

// compatPort returns a port free for both TCP and UDP.
func compatPort(t *testing.T) int {
	t.Helper()
	for range 50 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		p, err := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", port))
		l.Close()
		if err != nil {
			continue
		}
		p.Close()
		compatPorts.Lock()
		used := compatPorts.seen[port]
		compatPorts.seen[port] = true
		compatPorts.Unlock()
		if !used {
			return port
		}
	}
	t.Fatal("no free port")
	return 0
}

var compatPorts = struct {
	sync.Mutex
	seen map[int]bool
}{seen: map[int]bool{}}

func startCompatCore(t *testing.T, core string, config []byte) func() string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := coreCommand(core, dir, config, "-t", "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("mihomo -t: %v\n%s\n%s", err, output, config)
	}
	logPath := filepath.Join(dir, "core.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var cmd *exec.Cmd = coreCommand(core, dir, config, "-f", path)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = logFile.Close()
	})
	return func() string {
		data, _ := os.ReadFile(logPath)
		return string(data)
	}
}

func compatFetch(proxy, target string, want []byte, keepAlive bool) error {
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxy}), DisableKeepAlives: !keepAlive}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 15 * time.Second}
	var last error
	for range 2 { // the first packet of a UDP transport may be lost
		response, err := client.Get(target)
		if err != nil {
			last = err
			continue
		}
		got, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err == nil && response.StatusCode == http.StatusOK && bytes.Equal(got, want) {
			return nil
		}
		last = fmt.Errorf("status %d, %d of %d bytes, %v", response.StatusCode, len(got), len(want), err)
	}
	return last
}

func compatUDP(proxy string, target *net.UDPAddr) error {
	control, err := net.DialTimeout("tcp", proxy, 5*time.Second)
	if err != nil {
		return err
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(15 * time.Second))
	reply := make([]byte, 10)
	if _, err := control.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	if _, err := io.ReadFull(control, reply[:2]); err != nil {
		return err
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	if _, err := io.ReadFull(control, reply); err != nil {
		return err
	}
	if reply[1] != 0 {
		return fmt.Errorf("SOCKS reply %d", reply[1])
	}
	conn, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(binary.BigEndian.Uint16(reply[8:])))))
	if err != nil {
		return err
	}
	defer conn.Close()
	payload := bytes.Repeat([]byte("udp!"), 200)
	packet := append([]byte{0, 0, 0, 1}, target.IP.To4()...)
	packet = binary.BigEndian.AppendUint16(packet, uint16(target.Port))
	packet = append(packet, payload...)
	buffer := make([]byte, 2048)
	for range 6 {
		if _, err := conn.Write(packet); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
		n, err := conn.Read(buffer)
		if err == nil && n > 10 && bytes.Equal(buffer[10:n], payload) {
			return nil
		}
	}
	return fmt.Errorf("no echo")
}

func TestShadowTLSPasswordKey(t *testing.T) {
	for version, key := range map[int]string{1: "password", 2: "password", 3: "users"} {
		config, err := inboundConfig(Inbound{Name: "s", Type: "vless", Port: 1, ShadowTLS: ShadowTLSSettings{Enabled: true, Version: version, Password: "pw", Dest: "example.com:443"}})
		if err != nil {
			t.Fatal(err)
		}
		shadow := config["shadow-tls"].(map[string]any)
		if _, ok := shadow[key]; !ok || (shadow["users"] != nil) != (version == 3) {
			t.Errorf("v%d: %#v", version, shadow)
		}
	}
	imported, err := inboundFromYAMLMap(map[string]any{"name": "s", "type": "vless", "port": 1, "users": []any{map[string]any{"username": "u", "uuid": "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c11"}},
		"shadow-tls": map[string]any{"enable": true, "version": 3, "users": []any{map[string]any{"name": "x", "password": "pw"}}, "handshake": map[string]any{"dest": "example.com:443"}}})
	if err != nil || imported.ShadowTLS.Password != "pw" {
		t.Fatalf("password %q, %v", imported.ShadowTLS.Password, err)
	}
}

func TestTrojanSubscriptionUsesSNI(t *testing.T) {
	proxy := subscriptionProxy(Inbound{Name: "t", Type: "trojan", Port: 443, Reality: RealitySettings{Enabled: true, ServerNames: "example.com"}}, Client{Name: "c", Password: "p"}, "192.0.2.1")
	if proxy["sni"] != "example.com" || proxy["servername"] != nil {
		t.Fatalf("%#v", proxy)
	}
}

func TestSnellObfsAlwaysHasHost(t *testing.T) {
	config, err := inboundConfig(Inbound{Name: "s", Type: "snell", Port: 1, Clients: []Client{{Password: "p", Enabled: true}}, Snell: SnellSettings{Version: 3, ObfsMode: "http"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := config["obfs-opts"].(map[string]any)["host"]; !ok {
		t.Fatalf("%#v", config)
	}
}
