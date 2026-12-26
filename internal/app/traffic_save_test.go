package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The end of a connection must reach the disk without waiting for new traffic.
func TestLastTrafficIsSavedWhenIdle(t *testing.T) {
	m := newEmptyImportManager(t)
	m.state.Inbounds = []Inbound{{ID: "i", Name: "test", Type: "vless", Clients: []Client{{ID: "c", Name: "alice", Username: "alice"}}}}
	snapshot := func(down int) map[string]any {
		return map[string]any{"uploadTotal": 0.0, "downloadTotal": float64(down), "connections": []any{map[string]any{
			"id": "x", "upload": 0.0, "download": float64(down), "metadata": map[string]any{"inboundName": "test", "inboundUser": "alice"}}}}
	}
	saved := func() uint64 {
		var state State
		data, err := os.ReadFile(filepath.Join(m.dataDir, stateFileName))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		return state.Inbounds[0].Clients[0].Traffic.Down
	}
	m.applyTrafficSnapshot(snapshot(100))
	m.applyTrafficSnapshot(snapshot(5000))
	if got := saved(); got != 100 {
		t.Fatalf("saved %d within the interval, want 100", got)
	}
	idle := map[string]any{"uploadTotal": 0.0, "downloadTotal": 5000.0, "connections": []any{}}
	m.lastTrafficSave = time.Now().Add(-time.Hour)
	m.applyTrafficSnapshot(idle)
	if got := saved(); got != 5000 {
		t.Fatalf("saved %d after the interval, want 5000", got)
	}
	// Nothing new: an idle panel does not keep writing.
	before := time.Now().Add(-time.Hour)
	m.lastTrafficSave = before
	m.applyTrafficSnapshot(idle)
	if !m.lastTrafficSave.Equal(before) {
		t.Error("an idle panel wrote the state again")
	}
	// Exiting right after new traffic saves it, even if the core is already gone.
	m.lastTrafficSave = time.Now()
	m.applyTrafficSnapshot(snapshot(9000))
	if err := m.stopCore(); err != nil {
		t.Fatal(err)
	}
	if got := saved(); got != 14000 {
		t.Fatalf("saved %d on exit, want 14000", got)
	}
}
