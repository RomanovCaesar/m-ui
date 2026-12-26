package app

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTOTPMatchesRFC6238(t *testing.T) {
	secret := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if code, err := totpCode(secret, at/totpPeriod); err != nil || code != want {
			t.Errorf("%d: %s, %v; want %s", at, code, err, want)
		}
	}
	now := time.Unix(1111111109, 0)
	step, ok := matchTOTP(secret, "081804", now.Add(30*time.Second), 0)
	if !ok {
		t.Fatal("a code one step old is refused")
	}
	if _, ok = matchTOTP(secret, "081804", now, step); ok {
		t.Fatal("a code works twice")
	}
	if _, ok = matchTOTP(secret, "081804", now.Add(2*time.Minute), 0); ok {
		t.Fatal("an old code works")
	}
}

func twoFactorTestApp(t *testing.T) *App {
	t.Helper()
	m := newEmptyImportManager(t)
	hash, err := hashPassword("right")
	if err != nil {
		t.Fatal(err)
	}
	m.state.Settings.Username, m.state.Settings.Password = "admin", hash
	return &App{manager: m}
}

func postJSON(t *testing.T, handler http.HandlerFunc, remote string, body any) (int, map[string]any) {
	t.Helper()
	data, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(data)))
	request.RemoteAddr = remote + ":1000"
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	var response struct {
		Data    map[string]any `json:"data"`
		Message string         `json:"message"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &response)
	if response.Data == nil {
		response.Data = map[string]any{}
	}
	response.Data["message"] = response.Message
	return recorder.Code, response.Data
}

func TestTwoFactorSignIn(t *testing.T) {
	a := twoFactorTestApp(t)
	const ip = "192.0.2.1"
	twoFactor := func(body map[string]string) (int, map[string]any) { return postJSON(t, a.handleTwoFactor, ip, body) }
	if code, _ := twoFactor(map[string]string{"action": "setup", "password": "wrong"}); code != http.StatusBadRequest {
		t.Fatalf("setup with a wrong password: %d", code)
	}
	code, setup := twoFactor(map[string]string{"action": "setup", "password": "right"})
	secret, _ := setup["secret"].(string)
	if parsed, err := url.Parse(setup["uri"].(string)); code != 200 || err != nil || parsed.Query().Get("secret") != secret || parsed.Scheme != "otpauth" {
		t.Fatalf("setup: %d %v", code, setup)
	}
	if a.manager.twoFactorEnabled() {
		t.Fatal("on before the first code")
	}
	now := time.Now().Unix() / totpPeriod
	first, _ := totpCode(secret, now-1)
	_, enabled := twoFactor(map[string]string{"action": "enable", "code": first})
	recovery, _ := enabled["recovery"].([]any)
	if len(recovery) != recoveryCodeCount || !a.manager.twoFactorEnabled() {
		t.Fatalf("enable: %v", enabled)
	}
	login := func(from, password, code string) (int, map[string]any) {
		return postJSON(t, a.handleLogin, from, map[string]string{"username": "admin", "password": password, "code": code})
	}
	if status, data := login(ip, "wrong", ""); status != 401 || data["twoFactor"] != false {
		t.Fatalf("a wrong password reveals the second factor: %d %v", status, data)
	}
	if status, data := login(ip, "right", ""); status != 401 || data["twoFactor"] != true {
		t.Fatalf("no code: %d %v", status, data)
	}
	if status, _ := login(ip, "right", first); status != 401 {
		t.Fatal("a used code signs in")
	}
	second, _ := totpCode(secret, now)
	if status, data := login(ip, "right", second[:3]+" "+second[3:]); status != 200 {
		t.Fatalf("a good code is refused: %v", data)
	}
	one := strings.ToUpper(recovery[0].(string))
	if status, _ := login(ip, "right", one); status != 200 {
		t.Fatal("a recovery code is refused")
	}
	if status, _ := login(ip, "right", one); status != 401 {
		t.Fatal("a recovery code works twice")
	}
	// Changing the credentials takes a code as well.
	if status, _ := postJSON(t, a.handleCredentials, ip, map[string]string{"oldUsername": "admin", "oldPassword": "right", "newUsername": "x", "newPassword": "y"}); status == 200 {
		t.Fatal("the password was changed without a code")
	}
	// Saving the panel settings neither shows nor drops the secret.
	settings := a.manager.state.Settings.maskSecrets()
	if data, _ := json.Marshal(settings); strings.Contains(string(data), secret) {
		t.Fatal("the secret is sent to the browser")
	}
	settings.Password = ""
	if err := a.manager.updateSettings(settings); err != nil || !a.manager.twoFactorEnabled() {
		t.Fatalf("saving the settings turned it off: %v", err)
	}
	// Guessing from many addresses runs into the shared limit.
	limited := false
	for index := range twoFactorMaxFails + 1 {
		status, _ := login("198.51.100."+string(rune('1'+index%9)), "right", "000000")
		limited = limited || status == http.StatusTooManyRequests
		_ = index
	}
	if !limited {
		t.Fatal("codes can be guessed without end")
	}
	a.logins = loginLimiter{}
	if status, _ := twoFactor(map[string]string{"action": "disable", "password": "right"}); status == 200 {
		t.Fatal("turned off without a code")
	}
	if status, data := twoFactor(map[string]string{"action": "disable", "password": "right", "code": recovery[1].(string)}); status != 200 || a.manager.twoFactorEnabled() {
		t.Fatalf("disable: %d %v", status, data)
	}
}

func TestDisableTwoFactorFromTheCommandLine(t *testing.T) {
	a := twoFactorTestApp(t)
	if err := a.manager.setTwoFactor(&TwoFactor{Secret: "AAAA"}); err != nil {
		t.Fatal(err)
	}
	if err := runConfigureCLI([]string{"--data-dir", a.manager.dataDir, "--disable-2fa"}); err != nil {
		t.Fatal(err)
	}
	reread, err := cliManager(a.manager.dataDir)
	if err != nil || reread.twoFactorEnabled() {
		t.Fatalf("still on (%v)", err)
	}
}
