package app

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func reloadTestState() State {
	state := defaultState()
	state.Inbounds = []Inbound{
		{ID: "a", Name: "vm", Type: "vmess", Listen: "127.0.0.1", Port: 21001, Enabled: true, Clients: []Client{
			{ID: "1", Name: "alice", Username: "alice", UUID: "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c11", Enabled: true},
			{ID: "2", Name: "bob", Username: "bob", UUID: "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c12", Enabled: true}}},
		{ID: "b", Name: "mi", Type: "mieru", Listen: "127.0.0.1", Port: 21002, Enabled: true, Mieru: MieruSettings{Transport: "TCP"}, Clients: []Client{
			{ID: "3", Name: "carol", Username: "carol", Password: "pw", Enabled: true}}},
	}
	return state
}

func compiled(t *testing.T, state State) *coreConfig {
	t.Helper()
	config, err := compileCoreConfig(state)
	if err == nil {
		err = config.finish(nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func usedUp(client *Client) { client.Total, client.Traffic.Up = 10, 10 }

func TestLimitsAreEnforcedByRules(t *testing.T) {
	state := reloadTestState()
	before := compiled(t, state)
	usedUp(&state.Inbounds[0].Clients[0])
	after := compiled(t, state)
	if want := []string{"AND,((IN-NAME,vm),(IN-USER,alice)),REJECT"}; !slices.Equal(after.rules, want) {
		t.Fatalf("rules = %v", after.rules)
	}
	if plan := planReload(t.TempDir(), newAppliedConfig(t.TempDir(), before), after); plan.restart || len(plan.drops) > 0 || len(plan.rules) > 0 {
		t.Fatalf("a used-up client changes a listener: %+v", plan)
	}
	state = reloadTestState()
	state.Inbounds[1].ExpiryTime = 1
	if after = compiled(t, state); !slices.Equal(after.rules, []string{"IN-NAME,mi,REJECT"}) || after.listeners["mi"] == nil {
		t.Fatalf("expired inbound: rules = %v", after.rules)
	}
	// Rules do not run in these cases, so whoever is over a limit leaves the listener.
	for name, change := range map[string]func(*State){
		"global mode": func(s *State) { s.Settings.Mode = "global" },
		"unsafe name": func(s *State) { s.Inbounds[0].Clients[0].Username = "a,b" },
	} {
		state = reloadTestState()
		change(&state)
		usedUp(&state.Inbounds[0].Clients[0])
		after = compiled(t, state)
		if len(after.rules) > 0 || len(after.listeners["vm"]["users"].([]any)) != 1 {
			t.Errorf("%s: rules %v, listener %v", name, after.rules, after.listeners["vm"])
		}
	}
}

func TestReloadPlan(t *testing.T) {
	for name, test := range map[string]struct {
		change  func(*State)
		restart bool
		drops   []string
		rules   []string
	}{
		"nothing": {change: func(*State) {}},
		"client added": {change: func(s *State) {
			s.Inbounds[0].Clients = append(s.Inbounds[0].Clients, Client{ID: "9", Name: "dave", Username: "dave", UUID: "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c19", Enabled: true})
		}},
		"client removed":      {change: func(s *State) { s.Inbounds[0].Clients = s.Inbounds[0].Clients[:1] }, rules: []string{refuseUserRule("vm", "bob")}},
		"client disabled":     {change: func(s *State) { s.Inbounds[0].Clients[0].Enabled = false }, rules: []string{refuseUserRule("vm", "alice")}},
		"client renamed":      {change: func(s *State) { s.Inbounds[0].Clients[0].Username = "al" }, restart: true},
		"credential changed":  {change: func(s *State) { s.Inbounds[0].Clients[0].UUID = "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2c18" }, restart: true},
		"dropping credential": {change: func(s *State) { s.Inbounds[1].Clients[0].Password = "new" }, drops: []string{"mi"}},
		"inbound removed":     {change: func(s *State) { s.Inbounds = s.Inbounds[1:] }, rules: []string{refuseInboundRule("vm")}},
		"inbound renamed":     {change: func(s *State) { s.Inbounds[0].Name = "vm2" }, restart: true},
		"API secret":          {change: func(s *State) { s.Settings.APISecret = "other" }, restart: true},
	} {
		state := reloadTestState()
		dir := t.TempDir()
		applied := newAppliedConfig(dir, compiled(t, state))
		test.change(&state)
		config := compiled(t, state)
		plan := planReload(dir, applied, config)
		if plan.restart != test.restart || !slices.Equal(plan.drops, test.drops) || !test.restart && !slices.Equal(plan.rules, test.rules) {
			t.Errorf("%s: %+v", name, plan)
		}
		if test.restart {
			continue
		}
		// Whoever left keeps being refused by later reloads, until they return.
		applied = applied.next(dir, config, nil)
		if plan = planReload(dir, applied, compiled(t, state)); !slices.Equal(plan.rules, test.rules) {
			t.Errorf("%s: the next reload forgets the refusals: %+v", name, plan)
		}
		if plan = planReload(dir, applied, compiled(t, reloadTestState())); len(plan.rules) != 0 && name != "client added" {
			t.Errorf("%s: undone, but still refused: %+v", name, plan)
		}
	}
}

func TestAdmission(t *testing.T) {
	state := reloadTestState()
	dir := t.TempDir()
	applied := newAppliedConfig(dir, compiled(t, state))
	state.Inbounds[0].Clients = state.Inbounds[0].Clients[:1]
	applied = applied.next(dir, compiled(t, state), nil)
	usedUp(&state.Inbounds[1].Clients[0])
	admission := currentAdmission(state, applied)
	for _, test := range []struct {
		inbound, user string
		want          bool
	}{{"vm", "alice", true}, {"vm", "bob", false}, {"vm", "", true}, {"mi", "carol", false}, {"", "", true}, {"other", "x", true}} {
		if got := admission.allows(test.inbound, test.user); got != test.want {
			t.Errorf("%s/%s: allowed = %v", test.inbound, test.user, got)
		}
	}
}

func TestBusyPortsAreReported(t *testing.T) {
	other, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	state := reloadTestState()
	state.Inbounds = state.Inbounds[:1]
	state.Inbounds[0].Port = other.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	config := compiled(t, state)
	busy := portsInUse(newAppliedConfig(dir, compiled(t, defaultState())), config)
	if want := []string{fmt.Sprint(state.Inbounds[0].Port)}; !slices.Equal(busy, want) {
		t.Fatalf("busy = %v, want %v", busy, want)
	}
	if busy = portsInUse(newAppliedConfig(dir, config), config); len(busy) > 0 {
		t.Fatalf("the core's own port is reported: %v", busy)
	}
}

func startRealManager(t *testing.T, m *CoreManager) {
	t.Helper()
	if err := m.startCore(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.stopCore() })
	waitFor(t, "the controller", 10*time.Second, func() bool { _, err := m.coreGet("/version"); return err == nil })
}

func waitFor(t *testing.T, what string, limit time.Duration, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// A core that dies is started again; one the operator stopped is not, and a
// configuration the core refuses never replaces a running one.
func TestRealCoreIsKeptRunning(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	delays := coreCrashDelays
	coreCrashDelays = []time.Duration{300 * time.Millisecond}
	defer func() { coreCrashDelays = delays }()
	m := newEmptyImportManager(t)
	m.state.Settings.CorePath, m.state.Settings.APIAddress = core, fmt.Sprintf("127.0.0.1:%d", compatPort(t))
	startRealManager(t, m)
	pid := func() int {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.runningLocked() {
			return 0
		}
		return m.cmd.Process.Pid
	}
	first := pid()
	m.mu.Lock()
	_ = m.cmd.Process.Kill()
	m.mu.Unlock()
	waitFor(t, "the core to come back", 15*time.Second, func() bool { return pid() != 0 && pid() != first })
	second := pid()

	m.mu.Lock()
	m.state.Settings.Mode = "nonsense"
	m.mu.Unlock()
	if err := m.restartCore(); err == nil {
		t.Fatal("a broken configuration was accepted")
	}
	if pid() != second {
		t.Fatal("a refused configuration stopped the running core")
	}
	if err := m.stopCore(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if pid() != 0 {
		t.Fatal("a stopped core came back")
	}
}

// TestRealCoreHotReload applies changes to a running core with one inbound of
// every kind: a used-up client is cut off, everyone else's connection survives,
// and the client returns after a reset.
func TestRealCoreHotReload(t *testing.T) {
	core := os.Getenv("MUI_TEST_CORE")
	if core == "" {
		t.Skip("MUI_TEST_CORE is not set")
	}
	bench := newCompatBench(t, core, valueOr(os.Getenv("MUI_TEST_CLIENT_CORE"), core))
	m := bench.m
	startRealManager(t, m)
	startCompatCore(t, valueOr(os.Getenv("MUI_TEST_CLIENT_CORE"), core), bench.clientConfig)
	time.Sleep(1500 * time.Millisecond)

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	names := []string{}
	for _, c := range bench.cases {
		if bench.local[c.name] != 0 {
			names = append(names, c.name)
		}
	}
	each := func(work func(index int, name string)) {
		var wait sync.WaitGroup
		for index, name := range names {
			wait.Add(1)
			go func() { defer wait.Done(); work(index, name) }()
		}
		wait.Wait()
	}
	dial := func(name string) net.Conn {
		for range 3 {
			conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", bench.local[name]), 5*time.Second)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target.Addr(), target.Addr())
			if echoes(conn, true) {
				return conn
			}
			conn.Close()
		}
		return nil
	}
	conns := make([]net.Conn, len(names))
	each(func(index int, name string) {
		if conns[index] = dial(name); conns[index] == nil {
			t.Errorf("%s: no connection before the change", name)
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	defer each(func(index int, _ string) {
		if conns[index] != nil {
			conns[index].Close()
		}
	})
	m.mu.Lock()
	process := m.cmd
	setLimits := func(total uint64) {
		for index := range m.state.Inbounds {
			if index%2 == 0 {
				for client := range m.state.Inbounds[index].Clients {
					m.state.Inbounds[index].Clients[client].Total, m.state.Inbounds[index].Clients[client].Traffic.Up = total, 10
				}
			}
		}
	}
	setLimits(10)
	m.mu.Unlock()
	apply := func() {
		t.Helper()
		start := time.Now()
		if err := m.applyNow(); err != nil {
			t.Fatal(err)
		}
		t.Logf("applied in %v", time.Since(start).Round(time.Millisecond))
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd != process {
			t.Fatal("the core was restarted")
		}
	}
	apply()
	each(func(index int, name string) {
		if alive := echoes(conns[index], false); alive != (index%2 == 1) {
			t.Errorf("%s: open connection alive = %v", name, alive)
		}
		if index%2 == 0 {
			if err := compatFetch(fmt.Sprintf("127.0.0.1:%d", bench.local[name]), "http://"+bench.plain+"/", bench.body, false); err == nil {
				t.Errorf("%s: a used-up client still gets through", name)
			}
		}
	})
	m.mu.Lock()
	setLimits(0)
	m.mu.Unlock()
	apply()
	each(func(index int, name string) {
		if index%2 == 0 {
			conns[index].Close()
			if conns[index] = dial(name); conns[index] == nil {
				t.Errorf("%s: no connection after the reset", name)
			}
		} else if !echoes(conns[index], false) {
			t.Errorf("%s: lost its connection to someone else's reset", name)
		}
	})
	// A new client in every even inbound that takes several.
	m.mu.Lock()
	touched := map[string]bool{}
	for index := range m.state.Inbounds {
		inbound := &m.state.Inbounds[index]
		if index%2 != 0 || singleSecretInbound(*inbound) || inbound.Type == "shadowsocks" {
			continue
		}
		extra := inbound.Clients[0]
		extra.ID, extra.Name, extra.Username, extra.UUID = "extra", "extra", "extra", "8a4f5d7e-5b8e-4f0c-9b0e-0f7a1f6d2cff"
		if inbound.Type == "sudoku" {
			key, err := ecdh.X25519().GenerateKey(rand.Reader)
			if err != nil {
				t.Error(err)
				continue
			}
			extra.Password = base64.RawURLEncoding.EncodeToString(key.Bytes())
		}
		inbound.Clients = append(inbound.Clients, extra)
		touched[inbound.Name] = true
	}
	drops := map[string]bool{}
	for name, listener := range m.applied.listeners {
		drops[name] = touched[name] && sessionsEndWithListener(listener)
	}
	m.mu.Unlock()
	apply()
	each(func(index int, name string) {
		if alive := conns[index] != nil && echoes(conns[index], false); !alive && !drops[name] && name != "vmess-tlsmirror" { // tlsmirror ends idle sessions within seconds on its own
			t.Errorf("%s: adding a client dropped a connection it should keep", name)
		} else if alive && drops[name] {
			t.Logf("%s: kept its connection although it is listed as dropping", name)
		}
	})
}

func echoes(conn net.Conn, first bool) bool {
	message := []byte("ping-" + fmt.Sprint(time.Now().UnixNano()))
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	if first {
		buffer := make([]byte, 1)
		header := []byte{}
		for !strings.HasSuffix(string(header), "\r\n\r\n") {
			if _, err := io.ReadFull(conn, buffer); err != nil {
				return false
			}
			header = append(header, buffer[0])
		}
		if !strings.Contains(string(header), fmt.Sprint(http.StatusOK)) {
			return false
		}
	}
	if _, err := conn.Write(message); err != nil {
		return false
	}
	answer := make([]byte, len(message))
	_, err := io.ReadFull(conn, answer)
	return err == nil && string(answer) == string(message)
}
