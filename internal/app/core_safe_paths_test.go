package app

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCoreSafePathsListsOnlyReferencedFiles(t *testing.T) {
	data, certs := t.TempDir(), t.TempDir()
	cert, key := filepath.Join(certs, "fullchain.pem"), filepath.Join(certs, "privkey.pem")
	missing := filepath.Join(certs, "missing.pem")
	inside := filepath.Join(data, "own.pem")
	config := fmt.Sprintf(`listeners:
  - {name: a, type: anytls, certificate: %q, private-key: %q}
  - {name: b, type: vless, certificate: %q, private-key: %q, client-auth-cert: %q, ech-key: %q}
  - name: c
    certificate: |
      -----BEGIN CERTIFICATE-----
      AAAA
      -----END CERTIFICATE-----
    reality-config: {private-key: "+Kabc/def0123456789"}
proxies:
  - {name: s, type: ssh, private-key: %q}
  - {name: d, type: ssh, private-key: %q}
  - {name: /etc/shadow, server: /etc/passwd}
`, cert, key, cert, key, missing, inside, filepath.Join(certs, "id"), certs)
	got := coreSafePaths(data, []byte(config))
	slices.Sort(got)
	want := []string{cert, key, missing, filepath.Join(certs, "id")}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCoreCommandKeepsConfiguredSafePaths(t *testing.T) {
	t.Setenv("SAFE_PATHS", "/opt/mine")
	dir, cert := t.TempDir(), filepath.Join(t.TempDir(), "c.pem")
	cmd := coreCommand("mihomo", dir, []byte(fmt.Sprintf("listeners: [{certificate: %q}]", cert)), "-t")
	want := "SAFE_PATHS=/opt/mine" + string(os.PathListSeparator) + cert
	if cmd.Env[len(cmd.Env)-1] != want || cmd.Dir != dir {
		t.Fatalf("env %q dir %q", cmd.Env[len(cmd.Env)-1], cmd.Dir)
	}
	if !slices.Equal(cmd.Args, []string{"mihomo", "-d", dir, "-t"}) {
		t.Fatalf("args %q", cmd.Args)
	}
}

// Every command that loads a configuration has to go through coreCommand.
func TestCoreIsOnlyStartedWithSafePaths(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	direct := regexp.MustCompile(`exec\.Command(Context)?\([^)]*"-d"`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "core_safe_paths.go" {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if direct.Match(data) {
			t.Errorf("%s starts Mihomo without coreCommand", name)
		}
	}
}

// With a real core: an inbound whose certificate lies outside the data
// directory works, and a renewed certificate is served without a restart.
func TestRealCoreServesOutsideCertificateAndRenewal(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	data, certs := t.TempDir(), t.TempDir()
	certPath, keyPath := filepath.Join(certs, "fullchain.pem"), filepath.Join(certs, "privkey.pem")
	write := func() []byte {
		cert, key := xrayTestPEM(t)
		if os.WriteFile(keyPath, []byte(key), 0600) != nil || os.WriteFile(certPath, []byte(cert), 0600) != nil {
			t.Fatal("cannot write certificate")
		}
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			t.Fatal(err)
		}
		return pair.Certificate[0]
	}
	first := write()
	var ports [2]int
	for i := range ports {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ports[i] = l.Addr().(*net.TCPAddr).Port
		l.Close()
	}
	config := []byte(fmt.Sprintf(`listeners:
  - {name: anytls, type: anytls, listen: 127.0.0.1, port: %d, users: {u: p}, certificate: %q, private-key: %q}
  - {name: xhttp, type: vless, listen: 127.0.0.1, port: %d, users: [{username: u, uuid: 8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c11}], certificate: %q, private-key: %q, xhttp-config: {path: /x}}
rules: ["MATCH,DIRECT"]
`, ports[0], certPath, keyPath, ports[1], certPath, keyPath))
	configPath := filepath.Join(data, "config.yaml")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := coreCommand(core, data, config, "-f", configPath)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	defer stop()
	serves := func(want []byte) {
		t.Helper()
		for _, port := range ports {
			ok := false
			for deadline := time.Now().Add(10 * time.Second); !ok && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
				conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2", "http/1.1"}})
				if err == nil {
					ok = bytes.Equal(conn.ConnectionState().PeerCertificates[0].Raw, want)
					conn.Close()
				}
			}
			if !ok {
				stop()
				t.Fatalf("port %d does not serve the expected certificate\n%s", port, output.String())
			}
		}
	}
	serves(first)
	serves(write())
}
