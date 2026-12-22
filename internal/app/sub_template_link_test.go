package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func linkedTemplateApp(t *testing.T) *App {
	t.Helper()
	app := i18nTestApp(t)
	manager, err := newSubTemplateManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager.client = newSubTemplateClient(true) // httptest listens on loopback
	app.subTemplates = manager
	return app
}

func callSubTemplates(t *testing.T, app *App, method, path string, body any, data any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	recorder := httptest.NewRecorder()
	app.handleSubTemplates(recorder, httptest.NewRequest(method, "/api/sub-templates"+path, strings.NewReader(string(raw))))
	response := struct {
		Data json.RawMessage `json:"data"`
	}{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if data != nil && recorder.Code == http.StatusOK {
		if err := json.Unmarshal(response.Data, data); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, recorder.Body.String()
}

func TestLinkedTemplateUpdatesInPlace(t *testing.T) {
	app := linkedTemplateApp(t)
	manager := app.subTemplates
	reply, status := sampleFullSubscription, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	defer server.Close()
	link := server.URL + "/t.yaml?token=s3cret"

	var fetched struct{ Content string }
	if code, body := callSubTemplates(t, app, "POST", "/fetch", map[string]any{"url": link}, &fetched); code != 200 || fetched.Content != reply {
		t.Fatalf("fetch: %d %s", code, body)
	}
	var imported struct{ ID string }
	if code, body := callSubTemplates(t, app, "POST", "/import", map[string]any{"name": "Mine", "content": fetched.Content, "url": link, "autoUpdate": "daily", "fetched": true}, &imported); code != 200 {
		t.Fatalf("import: %d %s", code, body)
	}
	id := imported.ID
	callSubTemplates(t, app, "POST", "/active", map[string]any{"id": id}, nil)

	var result struct{ Changed bool }
	if code, body := callSubTemplates(t, app, "POST", "/"+id+"/update", nil, &result); code != 200 || result.Changed {
		t.Fatalf("an unchanged document must not count as an update: %d %s", code, body)
	}
	reply = strings.ReplaceAll(reply, "Media", "Streaming")
	if code, body := callSubTemplates(t, app, "POST", "/"+id+"/update", nil, &result); code != 200 || !result.Changed {
		t.Fatalf("update: %d %s", code, body)
	}
	if active := manager.active(); active.ID != id || active.Name != "Mine" || active.Model.Groups[2].Name != "Streaming" {
		t.Fatalf("the update must replace the content of the template in use: %#v", active)
	}

	// A broken answer keeps the working template and says why, without the link.
	good, _ := manager.record(id)
	for _, broken := range []func(){func() { status = http.StatusNotFound }, func() { status, reply = http.StatusOK, "<html>login</html>" }} {
		broken()
		code, body := callSubTemplates(t, app, "POST", "/"+id+"/update", nil, nil)
		record, _ := manager.record(id)
		if code != http.StatusBadGateway || record.Content != good.Content || record.LastError == "" || !record.FetchedAt.Equal(good.FetchedAt) {
			t.Fatalf("failed update: %d %s %#v", code, body, record)
		}
		if strings.Contains(body+record.LastError, "s3cret") {
			t.Fatal("the link leaked into an error")
		}
	}

	reloaded, err := newSubTemplateManager(filepath.Dir(manager.path))
	if err != nil {
		t.Fatal(err)
	}
	if record, _ := reloaded.record(id); record.SourceURL != link || record.AutoUpdate != "daily" || record.LastError == "" {
		t.Fatalf("link settings were not stored: %#v", record)
	}
}

func TestEditSubTemplate(t *testing.T) {
	app := linkedTemplateApp(t)
	var imported struct{ ID string }
	callSubTemplates(t, app, "POST", "/import", map[string]any{"name": "Mine", "content": sampleFullSubscription}, &imported)
	path := "/" + imported.ID
	before, _ := app.subTemplates.record(imported.ID)

	// Name and link alone leave the content as it is.
	if code, body := callSubTemplates(t, app, "PUT", path, map[string]any{"name": "New", "url": "https://example.com/a", "autoUpdate": "weekly"}, nil); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	record, _ := app.subTemplates.record(imported.ID)
	if record.Name != "New" || record.SourceURL != "https://example.com/a" || record.AutoUpdate != "weekly" || record.Content != before.Content || !record.FetchedAt.IsZero() {
		t.Fatalf("%#v", record)
	}
	// Saving the stored content again must not change it.
	callSubTemplates(t, app, "PUT", path, map[string]any{"name": "New", "content": before.Content}, nil)
	if record, _ = app.subTemplates.record(imported.ID); record.Content != before.Content || record.SourceURL == "" || record.AutoUpdate != "weekly" {
		t.Fatalf("cleaning is not stable or the link was lost: %#v", record)
	}
	// Edited content is cleaned like an import.
	callSubTemplates(t, app, "PUT", path, map[string]any{"name": "New", "content": strings.ReplaceAll(sampleFullSubscription, "Media", "Video"), "url": ""}, nil)
	record, _ = app.subTemplates.record(imported.ID)
	if !strings.Contains(record.Content, "Video") || strings.Contains(record.Content, "secret") || record.SourceURL != "" || record.AutoUpdate != "" {
		t.Fatalf("%#v", record)
	}
	for _, bad := range []map[string]any{
		{"name": ""}, {"name": "x", "content": "a: 1"}, {"name": "x", "url": "file:///etc/passwd"}, {"name": "x", "url": "https://e.com", "autoUpdate": "hourly"},
	} {
		if code, _ := callSubTemplates(t, app, "PUT", path, bad, nil); code != http.StatusBadRequest {
			t.Fatalf("%v accepted: %d", bad, code)
		}
	}
	if code, _ := callSubTemplates(t, app, "PUT", "/"+subTemplateBuiltinID, map[string]any{"name": "x"}, nil); code == http.StatusOK {
		t.Fatal("the builtin template must stay read-only")
	}
}

func TestSubTemplateUpdateSchedule(t *testing.T) {
	now := time.Now()
	base := subTemplateRecord{SourceURL: "https://example.com/a", AutoUpdate: "daily", CheckedAt: now.Add(-2 * time.Hour)}
	for name, test := range map[string]struct {
		change func(*subTemplateRecord)
		due    bool
	}{
		"recent":         {func(*subTemplateRecord) {}, false},
		"a day old":      {func(r *subTemplateRecord) { r.CheckedAt = now.Add(-25 * time.Hour) }, true},
		"weekly":         {func(r *subTemplateRecord) { r.AutoUpdate, r.CheckedAt = "weekly", now.Add(-25*time.Hour) }, false},
		"failed":         {func(r *subTemplateRecord) { r.LastError = "x" }, true},
		"never checked":  {func(r *subTemplateRecord) { r.CheckedAt = time.Time{} }, true},
		"off":            {func(r *subTemplateRecord) { r.AutoUpdate, r.CheckedAt = "", time.Time{} }, false},
		"clock set back": {func(r *subTemplateRecord) { r.CheckedAt = now.Add(time.Hour) }, true},
	} {
		record := base
		test.change(&record)
		if record.updateDue(now) != test.due {
			t.Errorf("%s: due = %v", name, !test.due)
		}
	}
}

func TestSubTemplateEditDuringDownloadWins(t *testing.T) {
	app := linkedTemplateApp(t)
	manager := app.subTemplates
	var id string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = manager.mutate(func(disk *subTemplateDisk) error {
			disk.Templates[0].SourceURL = "https://example.com/other"
			return nil
		})
		_, _ = w.Write([]byte(sampleFullSubscription))
	}))
	defer server.Close()
	cleaned, _, _ := cleanSubTemplate([]byte(strings.ReplaceAll(sampleFullSubscription, "Media", "Mine")))
	record, err := manager.add("A", cleaned, server.URL, "", false)
	if err != nil {
		t.Fatal(err)
	}
	id = record.ID
	if _, err := manager.updateFromLink(context.Background(), id); err != errSubTemplateChanged {
		t.Fatalf("got %v", err)
	}
	if after, _ := manager.record(id); after.Content != string(cleaned) {
		t.Fatal("a stale download replaced the template")
	}
}

func TestSubTemplateFetchIsConfined(t *testing.T) {
	for address, public := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "64:ff9b::808:808": true, "198.18.0.33": true,
		"127.0.0.1": false, "10.0.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false,
		"::1": false, "::": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false, "2002:7f00:1::": false,
	} {
		if isPublicAddress(netip.MustParseAddr(address)) != public {
			t.Errorf("%s: public = %v", address, !public)
		}
	}
	var referer, target string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		referer = r.Header.Get("Referer")
		_, _ = w.Write(make([]byte, subTemplateMaxBytes+1))
	}))
	defer server.Close()
	if _, err := fetchSubTemplate(context.Background(), newSubTemplateClient(false), server.URL+"/x?token=s3cret"); err != errSubTemplateAddress {
		t.Fatalf("loopback must be refused, got %v", err)
	}
	target = "/big"
	if _, err := fetchSubTemplate(context.Background(), newSubTemplateClient(true), server.URL+"/start?token=s3cret"); err == nil || !strings.Contains(err.Error(), "2 MB") {
		t.Fatalf("size limit: %v", err)
	}
	if referer != "" {
		t.Fatalf("the redirect carried the link: %q", referer)
	}
	for _, next := range []string{"ftp://example.com/s3cret", "http://[s3cret", "/start"} {
		target = next
		if _, err := fetchSubTemplate(context.Background(), newSubTemplateClient(true), server.URL+"/start?token=s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Fatalf("redirect to %s: %v", next, err)
		}
	}
	server.Close()
	if _, err := fetchSubTemplate(context.Background(), newSubTemplateClient(true), server.URL+"/x?token=s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("closed port: %v", err)
	}
}

func TestSubTemplateRawURL(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/a/b/blob/main/x/y.yaml": "https://github.com/a/b/raw/main/x/y.yaml",
		"https://github.com/a/b/raw/main/y.yaml":    "https://github.com/a/b/raw/main/y.yaml",
		"https://example.com/a/b/blob/main/y.yaml":  "https://example.com/a/b/blob/main/y.yaml",
	} {
		if got := subTemplateRawURL(link); got != want {
			t.Errorf("%s -> %s", link, got)
		}
	}
}

// Failure reasons reach the page translated.
func TestSubTemplateLinkMessagesAreTranslated(t *testing.T) {
	source, err := os.ReadFile("internal/app/sub_template_link.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(source), "\n") {
		if !strings.Contains(line, "fmt.Errorf(") && !strings.Contains(line, "errors.New(") {
			continue
		}
		message, _, _ := strings.Cut(line[strings.IndexByte(line, '"')+1:], `"`)
		message = strings.NewReplacer("%d", "404", "%s", "example.com", "%w", "refused").Replace(message)
		if english := translateMessage(message, "en"); hasCJK(english) {
			t.Errorf("not translated: %q -> %q", message, english)
		}
	}
}
