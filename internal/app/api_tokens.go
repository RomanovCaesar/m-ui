package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// API tokens let scripts and bots use the panel API without the administrator's
// password: "Authorization: Bearer mui_...". Only a hash is stored.

const (
	apiTokenPrefix   = "mui_"
	apiTokenLimit    = 50
	apiTokenMaxDays  = 3650
	apiTokenRead     = "read"    // look at everything but the keys of the server
	apiTokenClients  = "clients" // read, and manage clients
	apiTokenFull     = "full"    // everything but the security of the account
	apiTokenUsedStep = time.Minute
)

type APIToken struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Scope     string `json:"scope"`
	Hash      string `json:"hash"`
	CreatedAt int64  `json:"createdAt"`           // Unix seconds, like the ones below
	ExpiresAt int64  `json:"expiresAt,omitempty"` // 0: never
	LastUsed  int64  `json:"lastUsed,omitempty"`
}

// apiTokenRequest is the context key of the scope of a request made with a token.
type apiTokenRequest struct{}

// apiTokenScope is empty for a request of a signed-in browser.
func apiTokenScope(r *http.Request) string {
	scope, _ := r.Context().Value(apiTokenRequest{}).(string)
	return scope
}

func apiTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newAPIToken() (string, error) {
	data := make([]byte, 25)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return apiTokenPrefix + strings.ToLower(totpEncoding.EncodeToString(data)), nil
}

// apiTokenSessionOnly lists what no token may do, whatever its scope: whoever
// finds one in a script must not be able to take over the panel with it.
var apiTokenSessionOnly = []string{
	"/api/api-tokens", "/api/auth/", "/api/telegram", "/api/backup", "/api/import/", "/api/client-mesh", "/api/multi-control",
	"/api/cross-subscriptions", "/api/core/install",
}

// apiTokenReadable is what the read scope may GET. New endpoints have to be
// added on purpose.
var apiTokenReadable = map[string]bool{
	"/api/state": true, "/api/inbounds": true, "/api/clients": true, "/api/traffic/history": true,
	"/api/mihomo/groups": true, "/api/core/logs": true, "/api/core/releases": true,
}

var apiTokenClientWrites = map[string]bool{
	"/api/clients": true, "/api/clients/bulk": true, "/api/traffic/reset": true, "/api/tools/uuid": true,
}

func apiTokenAllows(scope, method, path string) bool {
	for _, prefix := range apiTokenSessionOnly {
		if path == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(path, prefix) {
			return false
		}
	}
	if scope == apiTokenFull {
		// The settings hold the password, the path and the port of the panel.
		return path != "/api/config" || method == http.MethodGet
	}
	if method == http.MethodGet && (apiTokenReadable[path] || strings.HasPrefix(path, "/api/server/cpuHistory/")) {
		return scope == apiTokenRead || scope == apiTokenClients
	}
	return scope == apiTokenClients && apiTokenClientWrites[path]
}

// redactInbounds leaves out the keys of the server: a token that cannot change
// an inbound has no use for them. The credentials of the clients stay.
func redactInbounds(inbounds []Inbound) []Inbound {
	result := slices.Clone(inbounds)
	for index := range result {
		inbound := &result[index]
		inbound.Native = nil
		inbound.PrivateKey, inbound.Reality.PrivateKey, inbound.ECHKey, inbound.Decryption = "", "", "", ""
	}
	return result
}

// redactState removes what the scope of a token does not cover.
func redactState(state State, scope string) State {
	state.Settings.APISecret = ""
	if scope != apiTokenFull {
		state.Inbounds = redactInbounds(state.Inbounds)
		state.Outbounds, state.ProxyProviders, state.RuleSets = nil, nil, nil // credentials and private links
	}
	return state
}

// checkAPIToken authorizes a request that has no session.
func (a *App) checkAPIToken(r *http.Request) (scope string, status int, message string) {
	kind, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !strings.EqualFold(kind, "Bearer") || !strings.HasPrefix(token, apiTokenPrefix) {
		return "", http.StatusUnauthorized, "unauthorized"
	}
	hash, now := apiTokenHash(token), time.Now().Unix()
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	tokens := a.manager.state.Settings.APITokens
	index := slices.IndexFunc(tokens, func(item APIToken) bool { return item.Hash == hash })
	if index < 0 || tokens[index].ExpiresAt > 0 && tokens[index].ExpiresAt <= now {
		return "", http.StatusUnauthorized, "unauthorized"
	}
	if !apiTokenAllows(tokens[index].Scope, r.Method, r.URL.Path) {
		return "", http.StatusForbidden, a.trLocked("这个 API Token 没有权限执行此操作")
	}
	if now-tokens[index].LastUsed >= int64(apiTokenUsedStep.Seconds()) {
		// Replaced, not changed in place: others may hold the old list. It is
		// written with the next save of the state.
		tokens = slices.Clone(tokens)
		tokens[index].LastUsed = now
		a.manager.state.Settings.APITokens = tokens
	}
	return tokens[index].Scope, http.StatusOK, ""
}

func (a *App) trLocked(message string) string {
	return translateMessage(message, normalizeLanguage(a.manager.state.Settings.Language))
}

func (a *App) apiTokenList() []APIToken {
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	list := slices.Clone(a.manager.state.Settings.APITokens)
	for index := range list {
		list[index].Hash = ""
	}
	return append([]APIToken{}, list...)
}

func (m *CoreManager) setAPITokens(change func([]APIToken) ([]APIToken, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.state.Settings.APITokens
	next, err := change(slices.Clone(previous))
	if err != nil {
		return err
	}
	m.state.Settings.APITokens = next
	if err := m.saveLocked(); err != nil {
		m.state.Settings.APITokens = previous
		return err
	}
	return nil
}

func (m *CoreManager) createAPIToken(name, scope string, days int, now time.Time) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsAny(name, "\r\n") {
		return "", errors.New("请填写 Token 名称，最多 64 个字符")
	}
	if !slices.Contains([]string{apiTokenRead, apiTokenClients, apiTokenFull}, scope) {
		return "", errors.New("请求无效")
	}
	if days < 0 || days > apiTokenMaxDays {
		return "", fmt.Errorf("有效天数必须在 0-%d 之间", apiTokenMaxDays)
	}
	secret, err := newAPIToken()
	if err != nil {
		return "", err
	}
	token := APIToken{Name: name, Scope: scope, Hash: apiTokenHash(secret), CreatedAt: now.Unix()}
	if days > 0 {
		token.ExpiresAt = now.AddDate(0, 0, days).Unix()
	}
	if err := randomToken(&token.ID); err != nil {
		return "", err
	}
	token.ID = token.ID[:12]
	return secret, m.setAPITokens(func(tokens []APIToken) ([]APIToken, error) {
		if len(tokens) >= apiTokenLimit {
			return nil, fmt.Errorf("最多只能有 %d 个 API Token", apiTokenLimit)
		}
		return append(tokens, token), nil
	})
}

// handleAPITokens lists, creates and revokes tokens. Creating one asks for the
// password again: a token outlives the browser session it was made in.
func (a *App) handleAPITokens(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, err error) {
		writeJSON(w, status, apiResponse{Message: a.tr(err.Error())})
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.apiTokenList()})
	case http.MethodPost:
		var input struct {
			Name     string `json:"name"`
			Scope    string `json:"scope"`
			Days     int    `json:"days"`
			Password string `json:"password"`
		}
		if err := decodeJSON(r, &input); err != nil {
			fail(http.StatusBadRequest, errors.New("请求无效"))
			return
		}
		if err := a.checkPassword(remoteIP(r), input.Password); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errTooManyAttempts) {
				status = http.StatusTooManyRequests
			}
			fail(status, err)
			return
		}
		token, err := a.manager.createAPIToken(input.Name, input.Scope, input.Days, time.Now())
		if err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: map[string]string{"token": token}})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		err := a.manager.setAPITokens(func(tokens []APIToken) ([]APIToken, error) {
			index := slices.IndexFunc(tokens, func(item APIToken) bool { return item.ID == id })
			if index < 0 {
				return nil, errors.New("API Token 不存在")
			}
			return slices.Delete(tokens, index, index+1), nil
		})
		if err != nil {
			fail(http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Message: a.tr("API Token 已撤销")})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
	}
}
