package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPeerStatusOverview(t *testing.T) {
	a, b := newMeshTestPanel(t, "a"), newMeshTestPanel(t, "b")
	connectMeshPanels(t, a, b)
	convergeMesh(a, b)
	b.app.manager.state.Inbounds = []Inbound{{ID: "i", Name: "private inbound", Type: "vless", Enabled: true, Clients: []Client{
		{ID: "1", Name: "PRIVATE-CLIENT", Username: "PRIVATE-CLIENT"}, {ID: "2", Name: "two", Username: "two"}}}}
	b.app.manager.connectionStats = map[string]connectionSample{
		"x": {InboundName: "private inbound", InboundUser: "two"}, "y": {InboundName: "private inbound", InboundUser: "two"}, "z": {InboundName: "other", InboundUser: "PRIVATE-CLIENT"}}
	b.app.manager.recordHistoryLocked("", 100, 200, time.Now())

	// What travels is encrypted, and says nothing about clients or the path.
	var seen bytes.Buffer
	node := b.network.view().Self
	spy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen.Write(body)
		recorder := httptest.NewRecorder()
		b.app.routes().ServeHTTP(recorder, httptest.NewRequest(r.Method, r.URL.Path, bytes.NewReader(body)))
		w.WriteHeader(recorder.Code)
		seen.Write(recorder.Body.Bytes())
		_, _ = w.Write(recorder.Body.Bytes())
	}))
	defer spy.Close()
	node.Endpoint = spy.URL
	status, err := a.app.fetchPeerStatus(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	if status.Clients != 2 || status.ClientsOnline != 1 || status.Inbounds != 1 || status.TodayUp != 100 || status.TodayDown != 200 || status.CoreRunning || status.MemoryTotal == 0 {
		t.Errorf("status: %+v", status)
	}
	plain, _ := json.Marshal(status)
	for _, secret := range []string{"PRIVATE-CLIENT", "private inbound", "hidden-panel"} {
		if strings.Contains(string(plain), secret) || strings.Contains(seen.String(), secret) {
			t.Errorf("the status tells %q", secret)
		}
	}
	if strings.Contains(seen.String(), "memoryTotal") {
		t.Error("the status is sent in the clear")
	}
	first, _, _ := strings.Cut(seen.String(), "\n")
	replay := httptest.NewRecorder()
	request, _, _ := strings.Cut(first, "}{")
	b.app.routes().ServeHTTP(replay, httptest.NewRequest(http.MethodPost, peerStatusWirePath, strings.NewReader(request+"}")))
	if replay.Code != http.StatusForbidden {
		t.Errorf("a repeated request is answered: %d", replay.Code)
	}

	rows := a.app.peerOverview(context.Background())
	if len(rows) != 2 || !rows[0].Self || rows[1].State != peerStateOnline || rows[1].Status == nil {
		t.Fatalf("overview: %+v", rows)
	}
	if err := b.app.manager.setPeerStatusHidden(true); err != nil {
		t.Fatal(err)
	}
	a.app.peerStatus.overviewAt = time.Time{}
	if rows = a.app.peerOverview(context.Background()); rows[1].State != peerStateHidden || rows[1].Status != nil {
		t.Errorf("sharing is off, but: %+v", rows[1])
	}
	if status, err = a.app.fetchPeerStatus(context.Background(), b.network.view().Self); err != nil || status.MemoryTotal != 0 || status.PanelVersion != "" {
		t.Errorf("sharing is off, but: %+v %v", status, err)
	}
	stranger := newMeshTestPanel(t, "stranger")
	if _, err := stranger.app.fetchPeerStatus(context.Background(), b.network.view().Self); err == nil {
		t.Error("a stranger got an answer")
	}
	// b no longer trusts a, whatever a still thinks.
	if err := b.network.disconnect(a.network.view().Self.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.app.fetchPeerStatus(context.Background(), b.network.view().Self); err == nil {
		t.Error("a disconnected panel got an answer")
	}
}

func TestPeerStatusOfOlderAndDeadPanels(t *testing.T) {
	a, b := newMeshTestPanel(t, "a"), newMeshTestPanel(t, "b")
	connectMeshPanels(t, a, b)
	node := b.network.view().Self
	for name, answer := range map[string]http.HandlerFunc{
		"404":      http.NotFound,
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", http.StatusFound) },
		"a page":   func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html></html>") },
	} {
		old := httptest.NewServer(answer)
		node.Endpoint = old.URL
		if _, err := a.app.fetchPeerStatus(context.Background(), node); err != errPeerStatusUnsupported {
			t.Errorf("%s: %v", name, err)
		}
		old.Close()
	}
	b.server.Close()
	rows := a.app.peerOverview(context.Background())
	if rows[1].State != peerStateOffline || rows[1].Error == "" || rows[0].State != peerStateOnline {
		t.Errorf("a panel that is down: %+v", rows)
	}
}

func TestMarkOutdated(t *testing.T) {
	rows := []peerOverviewRow{
		{Status: &peerPanelStatus{PanelVersion: "v0.4.3", CoreVersion: "v1.19.34"}},
		{Status: &peerPanelStatus{PanelVersion: "v0.4.2", CoreVersion: "v1.19.36"}},
		{Status: &peerPanelStatus{PanelVersion: "dev", CoreVersion: "Unknown"}},
		{},
	}
	markOutdated(rows)
	got := []bool{rows[0].PanelOutdated, rows[0].CoreOutdated, rows[1].PanelOutdated, rows[1].CoreOutdated, rows[2].PanelOutdated, rows[2].CoreOutdated, rows[3].PanelOutdated}
	for index, want := range []bool{false, true, true, false, false, false, false} {
		if got[index] != want {
			t.Fatalf("outdated: %v", got)
		}
	}
}

func TestCPULoadIsNotMeasuredTwiceAtOnce(t *testing.T) {
	var meter cpuMeter
	next := 40.0
	measure := func() float64 { value := next; next = 0; return value }
	now := time.Now()
	if first, second := meter.read(now, measure), meter.read(now.Add(10*time.Millisecond), measure); first != 40 || second != 40 {
		t.Errorf("load: %v, then %v", first, second)
	}
	if later := meter.read(now.Add(time.Second), measure); later != 0 {
		t.Errorf("a later reading is not fresh: %v", later)
	}
}

func TestSpeedIsPerSecond(t *testing.T) {
	m := &CoreManager{}
	start := time.Now()
	m.recordSpeedLocked(1<<40, 1<<40, start) // everything since the core started
	if m.speed.up != 0 {
		t.Errorf("first sample: %d", m.speed.up)
	}
	m.recordSpeedLocked(4000, 8000, start.Add(4*time.Second))
	if m.speed.up != 1000 || m.speed.down != 2000 {
		t.Errorf("speed: %+v", m.speed)
	}
}
