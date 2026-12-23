package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestSwitchNodeOfSelectGroup(t *testing.T) {
	now, deleted, answer := "HK", []string{}, true
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(value any) { _ = json.NewEncoder(w).Encode(value) }
		pick := func() map[string]any {
			return map[string]any{"name": "Pick/1", "type": "Selector", "now": now, "all": []string{"HK", "SG", "HK", "JP"}}
		}
		auto := map[string]any{"name": "Auto", "type": "URLTest", "now": "HK", "all": []string{"HK", "SG"}}
		switch path := r.Method + " " + r.URL.EscapedPath(); path {
		case "GET /group":
			reply(map[string]any{"proxies": []any{pick(), auto, map[string]any{"name": "GLOBAL", "type": "Selector", "now": "DIRECT"}, map[string]any{"name": "Balance", "type": "LoadBalance"}}})
		case "GET /group/Pick%2F1":
			reply(pick())
		case "GET /group/Auto":
			reply(auto)
		case "GET /group/Pick%2F1/delay":
			if !answer {
				w.WriteHeader(http.StatusGatewayTimeout)
				reply(map[string]string{"message": "get delay: all proxies timeout"})
				return
			}
			reply(map[string]int{"SG": 30})
		case "GET /providers/proxies":
			reply(map[string]any{"providers": map[string]any{"A": map[string]any{"proxies": []any{map[string]any{"name": "HK", "extra": map[string]any{"u": map[string]any{"history": []any{map[string]int{"delay": 70}}}}}}}}})
		case "PUT /proxies/Pick%2F1":
			var body struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			now = body.Name
			w.WriteHeader(http.StatusNoContent)
		case "GET /connections":
			reply(map[string]any{"connections": []any{
				map[string]any{"id": "old", "chains": []string{"HK", "Pick/1", "Outer"}}, map[string]any{"id": "new", "chains": []string{"SG", "Pick/1"}},
				map[string]any{"id": "other", "chains": []string{"HK", "Auto"}}, map[string]any{"id": "direct", "chains": []string{"DIRECT"}}}})
		default:
			if r.Method == http.MethodDelete {
				deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/connections/"))
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer core.Close()
	state := defaultState()
	state.Settings.APIAddress = strings.TrimPrefix(core.URL, "http://")
	for _, name := range []string{"Pick/1", "Auto", "Balance", "Unapplied"} {
		state.Outbounds = append(state.Outbounds, MihomoOutbound{Kind: "group", Name: name})
	}
	app := &App{manager: &CoreManager{dataDir: t.TempDir(), state: state}}
	call := func(method, target, body string, data any) (int, string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/mihomo/groups"+target, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		app.handleMihomoGroups(recorder, request)
		response := struct {
			Message string
			Data    any
		}{Data: data}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return recorder.Code, response.Message
	}
	var list []proxyGroupStatus
	if code, _ := call(http.MethodGet, "", "", &list); code != http.StatusOK || len(list) != 0 {
		t.Fatalf("stopped core: %d %v", code, list)
	}
	app.manager.cmd = &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}
	call(http.MethodGet, "", "", &list)
	if want := []proxyGroupStatus{{"Auto", "HK", false}, {"Pick/1", "HK", true}}; !reflect.DeepEqual(list, want) {
		t.Fatalf("list %+v, want %+v", list, want)
	}
	var detail proxyGroupDetail
	call(http.MethodGet, "?name=Pick/1", "", &detail)
	if want := []proxyGroupNode{{"HK", 70, true}, {"SG", 0, false}, {"JP", 0, false}}; !reflect.DeepEqual(detail.Nodes, want) {
		t.Fatalf("nodes %+v", detail.Nodes)
	}
	detail = proxyGroupDetail{}
	call(http.MethodPost, "", `{"name":"Pick/1","action":"test"}`, &detail)
	if want := []proxyGroupNode{{"HK", 0, true}, {"SG", 30, true}, {"JP", 0, true}}; !reflect.DeepEqual(detail.Nodes, want) {
		t.Fatalf("tested nodes %+v", detail.Nodes)
	}
	answer = false
	if code, message := call(http.MethodPost, "", `{"name":"Pick/1","action":"test"}`, &detail); code != http.StatusOK {
		t.Fatalf("a test without any answer failed: %s", message)
	}
	detail = proxyGroupDetail{}
	if code, message := call(http.MethodPost, "", `{"name":"Pick/1","action":"select","node":"SG"}`, &detail); code != http.StatusOK || detail.Now != "SG" || len(deleted) != 0 {
		t.Fatalf("switch: %d %s %+v, closed %v", code, message, detail, deleted)
	}
	call(http.MethodPost, "", `{"name":"Pick/1","action":"select","node":"SG","closeConnections":true}`, &detail)
	if detail.Closed != 1 || !reflect.DeepEqual(deleted, []string{"old"}) {
		t.Fatalf("closed %d: %v", detail.Closed, deleted)
	}
	for _, body := range []string{
		`{"name":"Auto","action":"select","node":"SG"}`, `{"name":"Pick/1","action":"select","node":"Gone"}`,
		`{"name":"Unapplied","action":"test"}`, `{"name":"GLOBAL","action":"select","node":"DIRECT"}`,
	} {
		code, message := call(http.MethodPost, "", body, nil)
		if code == http.StatusOK || message == "" {
			t.Errorf("%s: accepted", body)
		}
		if translated := translateMessage(message, "es"); hasCJK(translated) {
			t.Errorf("not translated: %s", translated)
		}
	}
	if line := translateLogs(app.manager.logs, "en"); len(line) == 0 || hasCJK(strings.Join(line, "")) {
		t.Errorf("log: %q", line)
	}
}
