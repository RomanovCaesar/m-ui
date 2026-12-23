package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const providerTestURL = "https://sub.example.com/api?token=SECRET"

func providerTestState(provider MihomoProvider, group MihomoOutbound) State {
	state := defaultState()
	state.ProxyProviders, state.Outbounds = []MihomoProvider{provider}, []MihomoOutbound{group}
	state.RoutingRules = []MihomoRoutingRule{{ID: "r", Type: "MATCH", Target: group.Name}}
	return state
}

func renderedConfig(t *testing.T, state State) map[string]any {
	t.Helper()
	data, err := renderStateConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := yaml.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestProxyProviderConfig(t *testing.T) {
	provider := MihomoProvider{ID: "p1", Name: "Airport", URL: providerTestURL, Filter: "HK", ExcludeFilter: "(?i)expire", Prefix: "[A] "}
	state := providerTestState(provider, MihomoOutbound{ID: "g", Kind: "group", Name: "Auto", Type: "url-test", Use: []string{"Airport"}})
	config := renderedConfig(t, state)
	got := mapValue(mapValue(config["proxy-providers"])["Airport"])
	for key, want := range map[string]any{
		"type": "http", "url": providerTestURL, "interval": 86400, "proxy": "DIRECT", "filter": "HK", "exclude-filter": "(?i)expire", "size-limit": proxyProviderSizeLimit,
	} {
		if !reflect.DeepEqual(got[key], want) {
			t.Errorf("%s = %v, want %v", key, got[key], want)
		}
	}
	if !strings.Contains(stringValue(got["exclude-type"]), "direct") {
		t.Error("direct nodes of a subscription are kept")
	}
	if mapValue(got["override"])["additional-prefix"] != "[A] " {
		t.Errorf("prefix: %v", got["override"])
	}
	group := mapValue(config["proxy-groups"].([]any)[0])
	if !reflect.DeepEqual(stringList(group["use"]), []string{"Airport"}) || group["empty-fallback"] != "REJECT" {
		t.Errorf("group: %v", group)
	}
	if _, exists := group["proxies"]; exists {
		t.Error("a group with only providers has an empty proxies list")
	}

	basics := defaultMihomoBasics()
	basics.DirectIPVersion = "ipv4"
	state.MihomoBasics = &basics
	if got := mapValue(mapValue(renderedConfig(t, state)["proxy-providers"])["Airport"])["proxy"]; got != basicsDirectName {
		t.Errorf("the download ignores the IP version of direct connections: %v", got)
	}
}

// Without empty-fallback Mihomo sends the traffic of an empty group out directly.
func TestEveryProviderGroupRefusesWhenEmpty(t *testing.T) {
	groups := []map[string]any{
		{"name": "a", "use": []any{"p"}},
		{"name": "b", "include-all-providers": true},
		{"name": "c", "include-all": true},
		{"name": "d", "proxies": []any{"DIRECT"}},
		{"name": "e", "use": []any{"p"}, "empty-fallback": "Backup"},
	}
	source := groups[0]
	guardProviderGroups(groups)
	for index, want := range []any{"REJECT", "REJECT", "REJECT", nil, "Backup"} {
		if groups[index]["empty-fallback"] != want {
			t.Errorf("group %v: %v, want %v", groups[index]["name"], groups[index]["empty-fallback"], want)
		}
	}
	if _, changed := source["empty-fallback"]; changed {
		t.Error("the saved group was changed")
	}
}

func TestProxyProviderValidation(t *testing.T) {
	group := MihomoOutbound{Kind: "group", Name: "Auto", Type: "url-test", Use: []string{"Airport"}}
	relay := MihomoOutbound{Kind: "proxy", Name: "Relay", Type: "ss", DialerProxy: "Auto"}
	plain := MihomoOutbound{Kind: "proxy", Name: "Plain", Type: "ss"}
	outbounds := []MihomoOutbound{group, relay, plain}
	valid := MihomoProvider{ID: "p1", Name: "Airport", URL: providerTestURL}
	for name, change := range map[string]func(*MihomoProvider){
		"reserved": func(p *MihomoProvider) { p.Name = "Default" }, "group name": func(p *MihomoProvider) { p.Name = "Auto" },
		"missing for group": func(p *MihomoProvider) { p.Name = "Other" }, "file": func(p *MihomoProvider) { p.URL = "file:///etc/passwd" },
		"no link": func(p *MihomoProvider) { p.URL = "" }, "interval": func(p *MihomoProvider) { p.UpdateHours = 721 },
		"filter": func(p *MihomoProvider) { p.Filter = "(HK" }, "path": func(p *MihomoProvider) { p.ID = "../x" },
		"unknown outbound": func(p *MihomoProvider) { p.Proxy = "Gone" },
		"own group":        func(p *MihomoProvider) { p.Proxy = "Auto" }, "own node behind a relay": func(p *MihomoProvider) { p.Proxy = "Relay" },
	} {
		item := valid
		change(&item)
		_, err := normalizeMihomoProviders([]MihomoProvider{item}, outbounds)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the error shows the link: %v", name, err)
		} else if translated := translateMessage(err.Error(), "en"); hasCJK(translated) {
			t.Errorf("%s: not translated: %s", name, translated)
		}
	}
	valid.Proxy, valid.ExcludeFilter = "Plain", "^(?!.*HK)"
	got, err := normalizeMihomoProviders([]MihomoProvider{valid}, outbounds)
	if err != nil || got[0].UpdateHours != proxyProviderDefaultHours {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := normalizeMihomoProviders([]MihomoProvider{valid, valid}, outbounds); err == nil {
		t.Error("duplicate source accepted")
	}
}

func TestProxyProviderNeedsCoreWithEmptyFallback(t *testing.T) {
	providers := []MihomoProvider{{Name: "p"}}
	for version, ok := range map[string]bool{"v1.19.26": false, "v1.19.27": true, "v1.19.34": true, "Unknown": true} {
		err := checkProxyProvidersCore(providers, version)
		if (err == nil) != ok {
			t.Errorf("%s: %v", version, err)
		}
		if err != nil && hasCJK(translateMessage(err.Error(), "ru")) {
			t.Errorf("not translated: %v", err)
		}
	}
	if err := checkProxyProvidersCore(nil, "v1.19.0"); err != nil {
		t.Error(err)
	}
}

func TestProviderLinksStayOutOfTheLog(t *testing.T) {
	manager := &CoreManager{dataDir: t.TempDir(), state: defaultState()}
	manager.state.ProxyProviders = []MihomoProvider{{Name: "A", URL: providerTestURL}}
	manager.addLog(`level=error msg="initial proxy provider A error: Get \"` + providerTestURL + `\": EOF"`)
	manager.addLog(`level=error msg="[Provider] A pull error: Get \"https://user:pw@cdn.example.net/SECRET/x\": EOF"`)
	manager.addLog("retry " + providerTestURL)
	manager.addLog("see https://wiki.example.org/page")
	logs := strings.Join(manager.logs, "\n")
	if strings.Contains(logs, "SECRET") || strings.Contains(logs, "pw@") {
		t.Fatalf("the log shows the link:\n%s", logs)
	}
	for _, want := range []string{`https://sub.example.com/***\": EOF`, "https://cdn.example.net/***", "https://wiki.example.org/page", "EOF"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log lost %q:\n%s", want, logs)
		}
	}
}

func TestProviderSettingsKeepAndRestore(t *testing.T) {
	manager := &CoreManager{dataDir: t.TempDir(), state: defaultState()}
	group := MihomoOutbound{ID: "g", Kind: "group", Name: "Auto", Type: "select", Use: []string{"Airport"}}
	providers := []MihomoProvider{{Name: "Airport", URL: providerTestURL}}
	if err := manager.updateMihomoSettings(mihomoSettingsPayload{Outbounds: []MihomoOutbound{group}, ProxyProviders: &providers}); err != nil {
		t.Fatal(err)
	}
	if len(manager.state.ProxyProviders) != 1 || manager.state.ProxyProviders[0].ID == "" {
		t.Fatalf("providers: %+v", manager.state.ProxyProviders)
	}
	// Callers that do not know providers, such as the 3x-ui import, keep them.
	if err := manager.updateMihomoSettings(mihomoSettingsPayload{Outbounds: []MihomoOutbound{group}}); err != nil || len(manager.state.ProxyProviders) != 1 {
		t.Fatalf("providers were lost: %v", err)
	}
	none := []MihomoProvider{}
	if err := manager.updateMihomoSettings(mihomoSettingsPayload{Outbounds: []MihomoOutbound{group}, ProxyProviders: &none}); err == nil {
		t.Fatal("removed a source that a group uses")
	}
	if err := manager.updateMihomoSettings(mihomoSettingsPayload{ProxyProviders: &none}); err != nil || len(manager.state.ProxyProviders) != 0 {
		t.Fatalf("remove: %v", err)
	}
}

func TestProviderGroupFormAndYAML(t *testing.T) {
	items, data, err := convertOutboundInput(mihomoYAMLParseRequest{YAML: "name: Auto\ntype: url-test\nuse: [Airport]\nurl: https://example.com\ninterval: 60\nfilter: HK\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(items[0].Use, []string{"Airport"}) || !strings.Contains(string(data), "use:") {
		t.Fatalf("%+v\n%s", items[0], data)
	}
	// Changing the type in the form keeps the rest of the YAML.
	item := items[0]
	item.Type, item.Use = "select", []string{"Airport", "Second"}
	_, data, err = convertOutboundInput(mihomoYAMLParseRequest{Outbound: &item})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`type: "select"`, "Second", `filter: "HK"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q:\n%s", want, data)
		}
	}
	if _, _, err := convertOutboundInput(mihomoYAMLParseRequest{YAML: "name: Auto\ntype: select\nuse: Airport\n"}); err == nil {
		t.Error("use must be a list")
	}
}

func TestProviderCacheFollowsTheLink(t *testing.T) {
	dir := t.TempDir()
	current := MihomoProvider{ID: "p1", URL: providerTestURL}
	old := MihomoProvider{ID: "p1", URL: providerTestURL + "2"}
	if current.cachePath() == old.cachePath() {
		t.Fatal("a new link would keep the old nodes")
	}
	other := filepath.Join(dir, proxyProviderCacheDir, "custom.yaml")
	for _, path := range []string{filepath.Join(dir, current.cachePath()), filepath.Join(dir, old.cachePath()), other} {
		_ = os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	removeStaleProviderCaches(dir, []MihomoProvider{current})
	for path, want := range map[string]bool{filepath.Join(dir, current.cachePath()): true, filepath.Join(dir, old.cachePath()): false, other: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", filepath.Base(path), err == nil, want)
		}
	}
}

func TestProviderNodesDoNotFillTrafficStatistics(t *testing.T) {
	basics := defaultMihomoBasics()
	basics.OutboundUploadStatistics = true
	state := defaultState()
	state.MihomoBasics, state.ProxyProviders = &basics, []MihomoProvider{{Name: "Airport"}}
	manager := &CoreManager{dataDir: t.TempDir(), state: state}
	manager.applyTrafficSnapshot(map[string]any{"uploadTotal": 9, "downloadTotal": 9, "connections": []any{map[string]any{
		"id": "c", "upload": 9, "download": 9, "chains": []any{"HK 01", "Auto"}, "providerChains": []any{"Airport", ""}, "metadata": map[string]any{}}}})
	if _, counted := manager.state.OutboundTraffic["HK 01"]; counted || manager.state.OutboundTraffic["Auto"].Up != 9 {
		t.Fatalf("%v", manager.state.OutboundTraffic)
	}
}

func TestProviderStatusAndUpdate(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer s":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodPut && r.URL.Path == "/providers/proxies/My Airport":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": `Get "` + providerTestURL + `": EOF`})
		default:
			_, _ = w.Write([]byte(`{"providers":{"My Airport":{"updatedAt":"2026-12-23T01:02:03Z","subscriptionInfo":{"Upload":1,"Download":2,"Total":10,"Expire":1800000000},"proxies":[
				{"history":[],"extra":{"u":{"history":[{"delay":80},{"delay":50}]}}},{"history":[],"extra":{"u":{"history":[{"delay":0}]}}},{"history":[],"extra":{}}]}}}`))
		}
	}))
	defer core.Close()
	state := defaultState()
	state.Settings.APIAddress, state.Settings.APISecret = strings.TrimPrefix(core.URL, "http://"), "s"
	state.ProxyProviders = []MihomoProvider{{Name: "My Airport", URL: providerTestURL}, {Name: "New", URL: providerTestURL}}
	app := &App{manager: &CoreManager{dataDir: t.TempDir(), state: state}}
	call := func(method, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/mihomo/providers", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		app.handleMihomoProviders(recorder, request)
		return recorder
	}
	// With the core stopped the page still opens.
	if got := call(http.MethodGet, ""); got.Code != http.StatusOK {
		t.Fatalf("stopped core: %d %s", got.Code, got.Body)
	}
	app.manager.cmd = &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}
	var list struct{ Data []proxyProviderStatus }
	if err := json.Unmarshal(call(http.MethodGet, "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := list.Data[0]
	if !got.Loaded || got.Nodes != 3 || got.Tested != 2 || got.Alive != 1 || got.BestDelay != 50 || got.Used != 3 || got.Total != 10 || got.Expire != 1800000000 || got.UpdatedAt.IsZero() {
		t.Errorf("status: %+v", got)
	}
	if list.Data[1].Loaded {
		t.Error("a source the core does not know is shown as loaded")
	}
	failed := call(http.MethodPost, `{"name":"My Airport","action":"update"}`)
	if failed.Code != http.StatusBadGateway || strings.Contains(failed.Body.String(), "SECRET") || !strings.Contains(failed.Body.String(), "EOF") {
		t.Errorf("failed update: %d %s", failed.Code, failed.Body)
	}
	if got := call(http.MethodPost, `{"name":"../x","action":"update"}`); got.Code != http.StatusBadRequest {
		t.Errorf("unknown source: %d", got.Code)
	}
}
