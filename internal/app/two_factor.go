package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Two-factor sign-in: time-based codes (RFC 6238: SHA-1, 6 digits, 30 seconds)
// from an authenticator app, and one-time recovery codes.

const (
	totpPeriod          = 30
	recoveryCodeCount   = 10
	twoFactorSetupTTL   = 10 * time.Minute
	twoFactorMaxFails   = 20 // wrong codes from all addresses within loginFailWindow
	twoFactorLimiterKey = "two-factor"

	twoFactorMissing = "请输入两步验证码"
	twoFactorWrong   = "两步验证码错误"
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// TwoFactor is stored with the settings and never leaves the server.
type TwoFactor struct {
	Secret   string   `json:"secret"`             // base32
	Recovery []string `json:"recovery,omitempty"` // SHA-256 of the unused recovery codes
	Used     int64    `json:"used,omitempty"`     // the last time step whose code was accepted
}

type pendingTwoFactor struct {
	secret  string
	expires time.Time
}

func newTOTPSecret() (string, error) {
	data := make([]byte, 20)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return totpEncoding.EncodeToString(data), nil
}

func totpCode(secret string, step int64) (string, error) {
	key, err := totpEncoding.DecodeString(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1000000), nil
}

// matchTOTP returns the time step code belongs to. One step to either side is
// accepted for clocks that are off, and nothing at or before the last used one.
func matchTOTP(secret, code string, now time.Time, used int64) (int64, bool) {
	current := now.Unix() / totpPeriod
	for step := current - 1; step <= current+1; step++ {
		want, err := totpCode(secret, step)
		if err == nil && step > used && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func normalizeCode(code string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, code))
}

func recoveryHash(code string) string {
	sum := sha256.Sum256([]byte("m-ui recovery\x00" + normalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// newRecoveryCodes returns the codes to show once and the hashes to keep. 50
// random bits each: they need no slow hash.
func newRecoveryCodes() (codes, hashes []string, err error) {
	for range recoveryCodeCount {
		data := make([]byte, 7)
		if _, err := rand.Read(data); err != nil {
			return nil, nil, err
		}
		text := strings.ToLower(totpEncoding.EncodeToString(data))[:10]
		code := text[:5] + "-" + text[5:]
		codes, hashes = append(codes, code), append(hashes, recoveryHash(code))
	}
	return codes, hashes, nil
}

// useSecondFactorLocked checks a code and uses it up. The settings are copied on
// write: other goroutines may hold the old value.
func (m *CoreManager) useSecondFactorLocked(code string, now time.Time) bool {
	current := m.state.Settings.TwoFactor
	if current == nil {
		return true
	}
	code = normalizeCode(code)
	next := *current
	if step, ok := matchTOTP(current.Secret, code, now, current.Used); ok {
		next.Used = step
	} else if index := slices.Index(current.Recovery, recoveryHash(code)); index >= 0 {
		next.Recovery = slices.Delete(slices.Clone(current.Recovery), index, index+1)
	} else {
		return false
	}
	m.state.Settings.TwoFactor = &next
	if err := m.saveLocked(); err != nil {
		m.state.Settings.TwoFactor = current
		return false
	}
	return true
}

func (m *CoreManager) twoFactorEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Settings.TwoFactor != nil
}

var (
	errTwoFactorMissing = errors.New(twoFactorMissing)
	errTwoFactorWrong   = errors.New(twoFactorWrong)
	errTooManyAttempts  = errors.New(loginFailMessage)
	errWrongLogin       = errors.New("账号或密码错误")
)

// checkSecondFactor asks for a code when two-factor sign-in is on. Wrong codes
// count against the address and, because whoever gets here knows the password,
// against a limit shared by all addresses.
func (a *App) checkSecondFactor(ip, code string) error {
	if !a.manager.twoFactorEnabled() {
		return nil
	}
	if a.logins.blocked(ip) || a.logins.count(twoFactorLimiterKey) >= twoFactorMaxFails {
		return errTooManyAttempts
	}
	if strings.TrimSpace(code) == "" {
		return errTwoFactorMissing
	}
	a.manager.mu.Lock()
	ok := a.manager.useSecondFactorLocked(code, time.Now())
	a.manager.mu.Unlock()
	if !ok {
		a.logins.fail(ip)
		a.logins.fail(twoFactorLimiterKey)
		return errTwoFactorWrong
	}
	return nil
}

// signIn checks a sign-in from the login page or the device authorization page.
func (a *App) signIn(ip, username, password, code string) error {
	if a.logins.blocked(ip) {
		return errTooManyAttempts
	}
	a.manager.mu.Lock()
	valid := username != "" && username == a.manager.state.Settings.Username && verifyPassword(a.manager.state.Settings.Password, password)
	a.manager.mu.Unlock()
	if !valid {
		a.logins.fail(ip)
		a.manager.notify("login", "loginFail", "ip", ip)
		return errWrongLogin
	}
	if err := a.checkSecondFactor(ip, code); err != nil {
		if errors.Is(err, errTwoFactorWrong) {
			a.manager.notify("login", "loginFail", "ip", ip)
		}
		return err
	}
	a.logins.succeed(ip)
	a.manager.notify("login", "loginOk", "ip", ip)
	return nil
}

func signInStatus(err error) int {
	if errors.Is(err, errTooManyAttempts) {
		return http.StatusTooManyRequests
	}
	return http.StatusUnauthorized
}

func (a *App) checkPassword(ip, password string) error {
	if a.logins.blocked(ip) {
		return errTooManyAttempts
	}
	a.manager.mu.Lock()
	valid := verifyPassword(a.manager.state.Settings.Password, password)
	a.manager.mu.Unlock()
	if !valid {
		a.logins.fail(ip)
		return errors.New("当前密码不正确")
	}
	return nil
}

func (m *CoreManager) setTwoFactor(value *TwoFactor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.state.Settings.TwoFactor
	m.state.Settings.TwoFactor = value
	if err := m.saveLocked(); err != nil {
		m.state.Settings.TwoFactor = previous
		return err
	}
	return nil
}

type twoFactorStatus struct {
	Enabled      bool     `json:"enabled"`
	RecoveryLeft int      `json:"recoveryLeft"`
	Secret       string   `json:"secret,omitempty"`   // only from setup
	URI          string   `json:"uri,omitempty"`      // only from setup
	Recovery     []string `json:"recovery,omitempty"` // only right after they were made
}

func (a *App) twoFactorStatus() twoFactorStatus {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if value := a.manager.state.Settings.TwoFactor; value != nil {
		return twoFactorStatus{Enabled: true, RecoveryLeft: len(value.Recovery)}
	}
	return twoFactorStatus{}
}

// handleTwoFactor manages two-factor sign-in of the administrator account:
// setup (password) -> enable (first code), recovery (code), disable (password, code).
func (a *App) handleTwoFactor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.twoFactorStatus()})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	var input struct{ Action, Password, Code string }
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求格式无效")})
		return
	}
	result, err := a.changeTwoFactor(r, input.Action, input.Password, input.Code)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errTooManyAttempts) {
			status = http.StatusTooManyRequests
		}
		writeJSON(w, status, apiResponse{Message: a.tr(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: result})
}

func (a *App) changeTwoFactor(r *http.Request, action, password, code string) (twoFactorStatus, error) {
	var none twoFactorStatus
	ip := remoteIP(r)
	enabled := a.manager.twoFactorEnabled()
	if enabled == (action == "setup" || action == "enable") {
		return none, errors.New("两步验证状态已变化，请刷新页面")
	}
	switch action {
	case "setup":
		if err := a.checkPassword(ip, password); err != nil {
			return none, err
		}
		secret, err := newTOTPSecret()
		if err != nil {
			return none, err
		}
		a.sessionMu.Lock()
		a.twoFactorSetup = pendingTwoFactor{secret: secret, expires: time.Now().Add(twoFactorSetupTTL)}
		a.sessionMu.Unlock()
		a.manager.mu.Lock()
		account := a.manager.state.Settings.Username
		if host := strings.TrimSpace(a.manager.state.Settings.PanelDomain); host != "" {
			account += "@" + host
		}
		a.manager.mu.Unlock()
		uri := "otpauth://totp/" + url.PathEscape("m-ui:"+account) + "?secret=" + secret + "&issuer=m-ui"
		return twoFactorStatus{Secret: secret, URI: uri}, nil
	case "enable":
		a.sessionMu.Lock()
		setup := a.twoFactorSetup
		a.sessionMu.Unlock()
		if setup.secret == "" || time.Now().After(setup.expires) {
			return none, errors.New("设置已超时，请重新开始")
		}
		step, ok := matchTOTP(setup.secret, normalizeCode(code), time.Now(), 0)
		if !ok {
			return none, errors.New("验证码不正确，请检查手机和服务器的时间是否准确")
		}
		codes, hashes, err := newRecoveryCodes()
		if err != nil {
			return none, err
		}
		if err := a.manager.setTwoFactor(&TwoFactor{Secret: setup.secret, Recovery: hashes, Used: step}); err != nil {
			return none, err
		}
		a.sessionMu.Lock()
		a.twoFactorSetup = pendingTwoFactor{}
		a.sessionMu.Unlock()
		// Whoever was signed in with the password alone has to prove the second factor.
		a.endOtherSessions(sessionToken(r))
		return twoFactorStatus{Enabled: true, RecoveryLeft: len(hashes), Recovery: codes}, nil
	case "recovery":
		if err := a.checkSecondFactor(ip, code); err != nil {
			return none, err
		}
		codes, hashes, err := newRecoveryCodes()
		if err != nil {
			return none, err
		}
		a.manager.mu.Lock()
		current := a.manager.state.Settings.TwoFactor
		a.manager.mu.Unlock()
		if current == nil {
			return none, errors.New("两步验证状态已变化，请刷新页面")
		}
		next := *current
		next.Recovery = hashes
		if err := a.manager.setTwoFactor(&next); err != nil {
			return none, err
		}
		return twoFactorStatus{Enabled: true, RecoveryLeft: len(hashes), Recovery: codes}, nil
	case "disable":
		if err := a.checkPassword(ip, password); err != nil {
			return none, err
		}
		if err := a.checkSecondFactor(ip, code); err != nil {
			return none, err
		}
		return none, a.manager.setTwoFactor(nil)
	}
	return none, errors.New("请求格式无效")
}
