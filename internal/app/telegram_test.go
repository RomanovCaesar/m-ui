package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testBotToken = "123456789:AAaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakeTelegram struct {
	mu       sync.Mutex
	messages []string
	files    [][]byte
	answer   string // sent instead of success
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	t.Helper()
	fake := &fakeTelegram{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		if fake.answer != "" {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, fake.answer)
			return
		}
		switch r.URL.Path {
		case "/bot" + testBotToken + "/sendMessage":
			var message struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&message)
			fake.messages = append(fake.messages, message.Text)
		case "/bot" + testBotToken + "/sendDocument":
			file, _, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				return
			}
			data, _ := io.ReadAll(file)
			fake.files = append(fake.files, data)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	previous := telegramAPI
	telegramAPI = server.URL
	t.Cleanup(func() { telegramAPI = previous; server.Close() })
	return fake
}

func (f *fakeTelegram) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	messages := f.messages
	f.messages = nil
	return messages
}

func telegramTestApp(t *testing.T, change func(*telegramView)) *App {
	t.Helper()
	a := twoFactorTestApp(t)
	a.manager.state.Settings.Language = "en"
	a.manager.state.Settings.TimeLocation = "UTC"
	view := a.manager.telegramView()
	view.Enabled, view.Token, view.ChatID = true, testBotToken, "42"
	if change != nil {
		change(&view)
	}
	if err := a.manager.saveTelegram(view); err != nil {
		t.Fatal(err)
	}
	a.manager.notifier = newTelegramNotifier(a)
	return a
}

func TestTelegramSettingsKeepSecrets(t *testing.T) {
	a := telegramTestApp(t, func(view *telegramView) {
		view.Events["backup"], view.BackupPassword = true, "a long password"
	})
	view := a.manager.telegramView()
	settings := a.manager.state.Settings.maskSecrets()
	for _, value := range []any{view, settings} {
		if data, _ := json.Marshal(value); strings.Contains(string(data), testBotToken) || strings.Contains(string(data), "a long password") {
			t.Fatalf("a secret is sent to the browser: %s", data)
		}
	}
	if !view.TokenSet || !view.BackupPasswordSet || !view.Events["backup"] || !view.Events["core"] {
		t.Fatalf("view: %+v", view)
	}
	// Saving again without the secrets, and saving the panel settings, keeps them.
	if err := a.manager.saveTelegram(view); err != nil {
		t.Fatal(err)
	}
	settings.Password = ""
	if err := a.manager.updateSettings(settings); err != nil {
		t.Fatal(err)
	}
	if stored := a.manager.telegramSettings(); stored.Token != testBotToken || stored.BackupPassword != "a long password" {
		t.Fatal("the secrets were lost")
	}
	for name, change := range map[string]func(*telegramView){
		"token":    func(v *telegramView) { v.Token = "nonsense" },
		"chat":     func(v *telegramView) { v.ChatID = "a b" },
		"no chat":  func(v *telegramView) { v.ChatID = "" },
		"hour":     func(v *telegramView) { v.DailyHour = 24 },
		"password": func(v *telegramView) { v.BackupPassword = "short" },
	} {
		bad := a.manager.telegramView()
		change(&bad)
		if a.manager.saveTelegram(bad) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTelegramMergesAndRetries(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, func(view *telegramView) { view.Events["renewed"] = false })
	n, now := a.manager.notifier, time.Now()
	ctx := context.Background()
	for range 3 {
		a.manager.notify("login", "loginFail", "ip", "192.0.2.1")
	}
	a.manager.notify("core", "coreBack")
	a.manager.notify("renewed", "renewed", "client", "x", "time", "y") // switched off
	n.flush(ctx, now)
	messages := fake.take()
	if len(messages) != 1 || !strings.Contains(messages[0], "Failed sign-in from 192.0.2.1 ×3\nMihomo is running again") || strings.Contains(messages[0], "renewed") {
		t.Fatalf("messages: %q", messages)
	}
	// Failed sign-ins are held back, other events are not.
	a.manager.notify("login", "loginFail", "ip", "192.0.2.2")
	a.manager.notify("core", "coreBack")
	n.flush(ctx, now.Add(time.Second))
	if len(fake.take()) != 0 {
		t.Fatal("two messages within the interval")
	}
	n.flush(ctx, now.Add(time.Minute))
	if messages = fake.take(); len(messages) != 1 || strings.Contains(messages[0], "sign-in") {
		t.Fatalf("messages: %q", messages)
	}
	n.flush(ctx, now.Add(11*time.Minute))
	if messages = fake.take(); len(messages) != 1 || !strings.Contains(messages[0], "192.0.2.2") {
		t.Fatalf("messages: %q", messages)
	}
	// Telegram says when to come back; nothing is lost.
	now = now.Add(time.Hour)
	fake.answer = `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":100}}`
	a.manager.notify("core", "coreBack")
	n.flush(ctx, now)
	fake.answer = ""
	n.flush(ctx, now.Add(90*time.Second))
	if len(fake.take()) != 0 {
		t.Fatal("did not wait")
	}
	n.flush(ctx, now.Add(101*time.Second))
	if len(fake.take()) != 1 {
		t.Fatal("the message was lost")
	}
	// Errors never contain the token.
	telegramAPI = "http://127.0.0.1:1"
	if err := telegramSend(ctx, *a.manager.telegramSettings(), "x"); err == nil || strings.Contains(err.Error(), testBotToken) {
		t.Fatalf("error: %v", err)
	}
}

func TestTelegramWatchesClients(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, func(view *telegramView) { view.AbnormalGB, view.Events["daily"] = 1, false })
	m, now := a.manager, time.Now()
	m.state.Settings.TrafficDiff = 6
	gigabyte := uint64(1) << 30
	client := func(id string) *Client {
		return &m.state.Inbounds[0].Clients[map[string]int{"old": 0, "soon": 1, "low": 2, "busy": 3}[id]]
	}
	m.state.Inbounds = []Inbound{{ID: "i", Name: "in", Enabled: true, Clients: []Client{
		{ID: "old", Name: "old", Enabled: true, ExpiryTime: now.Add(-time.Hour).UnixMilli()},
		{ID: "soon", Name: "soon", Enabled: true, ExpiryTime: now.Add(24 * time.Hour).UnixMilli()},
		{ID: "low", Name: "low", Enabled: true, Total: 100 * gigabyte},
		{ID: "busy", Name: "busy", Enabled: true},
	}}}
	n, ctx := m.notifier, context.Background()
	step := func(after time.Duration) string {
		n.scan(ctx, now.Add(after))
		n.flush(ctx, now.Add(after))
		return strings.Join(fake.take(), "\n")
	}
	first := step(0)
	if !strings.Contains(first, "in/soon expires") || strings.Contains(first, "in/old") {
		t.Fatalf("first scan: %q", first)
	}
	small := Client{Enabled: true, Total: gigabyte}
	if clientLow(small, m.state.Settings) {
		t.Fatal("a fresh client with a small quota is low")
	}
	client("low").Traffic.Up = 95 * gigabyte
	client("busy").Traffic.AllTimeDown = 2 * gigabyte
	second := step(10 * time.Minute)
	if !strings.Contains(second, "in/low is almost out of traffic: 5.00 GB of 100.00 GB") || !strings.Contains(second, "in/busy used 2.00 GB") || strings.Contains(second, "soon") {
		t.Fatalf("second scan: %q", second)
	}
	client("low").Traffic.Up = 100 * gigabyte
	if third := step(11 * time.Minute); !strings.Contains(third, "in/low used up") || strings.Contains(third, "busy") {
		t.Fatalf("third scan: %q", third)
	}
	// A restart does not repeat anything.
	m.notifier = newTelegramNotifier(a)
	n = m.notifier
	if again := step(12 * time.Minute); again != "" {
		t.Fatalf("repeated after a restart: %q", again)
	}
}

// An inbound has limits of its own: they are announced ahead, the reason for
// the cut-off is named, and the daily summary counts them.
func TestTelegramWatchesInboundLimits(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, func(view *telegramView) { view.DailyHour = 9 })
	m, ctx := a.manager, context.Background()
	m.state.Settings.TrafficDiff = 6
	day := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)
	gigabyte := uint64(1) << 30
	m.state.Inbounds = []Inbound{
		{ID: "a", Name: "dated", Enabled: true, ExpiryTime: day.Add(30 * time.Minute).UnixMilli()},
		{ID: "b", Name: "metered", Enabled: true, Total: 100 * gigabyte},
		{ID: "c", Name: "off", ExpiryTime: day.Add(30 * time.Minute).UnixMilli()},
		{ID: "d", Name: "later", Enabled: true, ExpiryTime: day.Add(48 * time.Hour).UnixMilli()},
	}
	step := func(after time.Duration) string {
		m.notifier.scan(ctx, day.Add(after))
		m.notifier.flush(ctx, day.Add(after))
		return strings.Join(fake.take(), "\n")
	}
	expect := func(got string, wanted ...string) {
		t.Helper()
		for _, text := range wanted {
			if !strings.Contains(got, text) {
				t.Fatalf("%q is missing in %q", text, got)
			}
		}
		if strings.Contains(got, "Inbound off") || strings.Count(got, "Inbound ") != len(wanted) {
			t.Fatalf("unexpected notices: %q", got)
		}
	}
	expect(step(0), "Inbound dated expires on 2030-01-01 08:30", "Inbound later expires on")
	m.state.Inbounds[1].Traffic.Up = 95 * gigabyte
	expect(step(10*time.Minute), "Inbound metered is almost out of traffic: 5.00 GB of 100.00 GB left")
	expect(step(40*time.Minute), "Inbound dated expired and was cut off")
	m.state.Inbounds[1].Traffic.Up = 100 * gigabyte
	expect(step(50*time.Minute), "Inbound metered used up its traffic and was cut off")
	if summary := step(time.Hour); !strings.Contains(summary, "About to run out: 1; cut off: 2") {
		t.Fatalf("summary: %q", summary)
	}
}

func TestTelegramDailySummary(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, func(view *telegramView) { view.DailyHour = 9 })
	m := a.manager
	m.state.Inbounds = []Inbound{{ID: "i", Name: "in", Enabled: true, Clients: []Client{{ID: "a", Name: "alice", Enabled: true}, {ID: "b", Name: "bob", Enabled: true}}}}
	day := time.Date(2030, 1, 1, 8, 0, 0, 0, time.UTC)
	ctx := context.Background()
	m.notifier.scan(ctx, day)
	m.state.Traffic.AllTimeDown = 3 << 20
	m.state.Inbounds[0].Clients[1].Traffic.AllTimeDown = 2 << 20
	m.state.Inbounds[0].Clients[0].Traffic.AllTimeUp = 1 << 20
	for _, at := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 20 * time.Hour} {
		m.notifier.scan(ctx, day.Add(at))
	}
	messages := fake.take()
	if len(messages) != 1 || !strings.Contains(messages[0], "Daily summary 2030-01-01") || !strings.Contains(messages[0], "3.00 MB down") || !strings.Contains(messages[0], "1. in/bob  2.00 MB\n2. in/alice  1.00 MB") {
		t.Fatalf("summaries: %q", messages)
	}
	m.notifier.scan(ctx, day.Add(25*time.Hour))
	if messages = fake.take(); len(messages) != 1 || !strings.Contains(messages[0], "2030-01-02") || !strings.Contains(messages[0], "0 B down") {
		t.Fatalf("next day: %q", messages)
	}
}

func TestTelegramBackupRestores(t *testing.T) {
	fake := newFakeTelegram(t)
	const password = "a long password"
	a := telegramTestApp(t, func(view *telegramView) {
		view.Events["backup"], view.Events["daily"], view.BackupPassword, view.BackupDays = true, false, password, 2
	})
	a.manager.state.Settings.PanelDomain = "marker.example"
	day := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, at := range []time.Duration{0, time.Hour, 44 * time.Hour, 46 * time.Hour} { // due again on the 3rd at 09:00
		a.manager.notifier.scan(context.Background(), day.Add(at))
	}
	if len(fake.files) != 2 {
		t.Fatalf("%d backups, want 2", len(fake.files))
	}
	data := fake.files[0]
	if !isEncryptedBackup(data) || strings.Contains(string(data), "state.json") {
		t.Fatal("the backup is not encrypted")
	}
	target := twoFactorTestApp(t)
	for _, wrong := range []string{"", "another password"} {
		if _, err := target.importBackup(newBackupFile(data), false, wrong); err == nil {
			t.Fatalf("restored with password %q", wrong)
		}
	}
	if _, err := target.importBackup(newBackupFile(data), false, password); err != nil {
		t.Fatal(err)
	}
	if target.manager.state.Settings.PanelDomain != "marker.example" {
		t.Fatal("the state was not restored")
	}
	if left, _ := filepath.Glob(filepath.Join(target.manager.dataDir, "restore-*")); len(left) != 0 {
		t.Fatalf("decrypted files left behind: %v", left)
	}
}

func TestTelegramReportsCertificatesOnce(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, nil)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"cert.example"}, NotBefore: time.Now().Add(-80 * 24 * time.Hour), NotAfter: time.Now().Add(5 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := filepath.Join(a.manager.dataDir, "cert.pem")
	writeTestFile(t, certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	a.manager.state.Settings.PanelCertFile = certificate
	n := a.manager.notifier
	for _, at := range []time.Duration{0, 2 * time.Hour, 4 * time.Hour} {
		n.scan(context.Background(), time.Now().Add(at))
		n.flush(context.Background(), time.Now().Add(at))
	}
	count := 0
	for _, message := range fake.take() {
		count += strings.Count(message, "Certificate cert.example expires on")
	}
	if count != 1 {
		t.Fatalf("reported %d times", count)
	}
}

func TestSignInNotices(t *testing.T) {
	fake := newFakeTelegram(t)
	a := telegramTestApp(t, nil)
	for _, password := range []string{"wrong", "right"} {
		postJSON(t, a.handleLogin, "192.0.2.9", map[string]string{"username": "admin", "password": password})
	}
	a.manager.notifier.flush(context.Background(), time.Now())
	text := strings.Join(fake.take(), "\n")
	if !strings.Contains(text, "Failed sign-in from 192.0.2.9") || !strings.Contains(text, "Administrator signed in from 192.0.2.9") || strings.Contains(text, "wrong") {
		t.Fatalf("message: %q", text)
	}
}

func TestTelegramSettingsEndpoint(t *testing.T) {
	fake := newFakeTelegram(t)
	a := twoFactorTestApp(t)
	call := func(method string, view telegramView) int {
		data, _ := json.Marshal(view)
		recorder := httptest.NewRecorder()
		a.handleTelegram(recorder, httptest.NewRequest(method, "/", strings.NewReader(string(data))))
		return recorder.Code
	}
	view := a.manager.telegramView()
	if call(http.MethodPost, view) == http.StatusOK {
		t.Fatal("a test without a token succeeds")
	}
	view.Token, view.ChatID = testBotToken, "-100123"
	if call(http.MethodPost, view) != http.StatusOK || len(fake.take()) != 1 {
		t.Fatal("no test message")
	}
	if a.manager.telegramSettings() != nil {
		t.Fatal("the test saved the settings")
	}
	if call(http.MethodPut, view) != http.StatusOK || a.manager.telegramSettings().Token != testBotToken {
		t.Fatal("not saved")
	}
	_, err := os.Stat(filepath.Join(a.manager.dataDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestClientAuthorizationNeedsTheSecondFactor(t *testing.T) {
	_, panel, _, _ := clientMeshFixture(t)
	secret, _ := newTOTPSecret()
	if err := panel.app.manager.setTwoFactor(&TwoFactor{Secret: secret}); err != nil {
		t.Fatal(err)
	}
	verifier := strings.Repeat("t", 50)
	form := url.Values{"username": {"admin"}, "password": {"admin"}, "decision": {"allow"}}
	if response, query := clientTestAuthorize(t, panel, verifier, form); response.StatusCode != http.StatusUnauthorized || query.Get("code") != "" {
		t.Fatalf("authorized without a code: %d", response.StatusCode)
	}
	code, _ := totpCode(secret, time.Now().Unix()/totpPeriod)
	form.Set("code", code)
	if response, query := clientTestAuthorize(t, panel, verifier, form); response.StatusCode != http.StatusSeeOther || query.Get("code") == "" {
		t.Fatalf("refused with a code: %d", response.StatusCode)
	}
}
