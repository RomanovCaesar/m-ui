package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Telegram notifications. m-ui only sends; it never reads messages, so nobody can
// control the panel through the bot.

const (
	telegramDefaultAbnormalGB = 50
	telegramDefaultDailyHour  = 9
	telegramMinInterval       = 10 * time.Second // between two messages
	telegramMaxQueue          = 300
	telegramLinesPerEvent     = 20
	telegramMaxMessage        = 4000 // the API takes 4096 characters
)

// telegramAPI is a variable for the tests.
var telegramAPI = "https://api.telegram.org"

// telegramEvents lists the notifications and whether they are on by default.
var telegramEvents = []struct {
	name string
	on   bool
}{
	{"expiring", true}, {"traffic", true}, {"disabled", true}, {"renewed", true}, {"abnormal", true},
	{"core", true}, {"login", true}, {"certificate", true}, {"peers", true}, {"daily", true}, {"backup", false},
}

// telegramEventInterval holds events back that somebody else can cause at will.
var telegramEventInterval = map[string]time.Duration{"loginFail": 10 * time.Minute}

// TelegramSettings is stored with the settings and never sent to a browser.
type TelegramSettings struct {
	Enabled        bool            `json:"enabled"`
	Token          string          `json:"token,omitempty"`
	ChatID         string          `json:"chatId,omitempty"`
	Events         map[string]bool `json:"events,omitempty"`
	AbnormalGB     int             `json:"abnormalGB,omitempty"`
	DailyHour      int             `json:"dailyHour"`
	BackupDays     int             `json:"backupDays,omitempty"`
	BackupPassword string          `json:"backupPassword,omitempty"`
}

func (s *TelegramSettings) on(event string) bool {
	if s == nil || !s.Enabled || s.Token == "" || s.ChatID == "" {
		return false
	}
	if value, ok := s.Events[event]; ok {
		return value
	}
	for _, item := range telegramEvents {
		if item.name == event {
			return item.on
		}
	}
	return false
}

var (
	telegramTokenPattern = regexp.MustCompile(`^\d{5,20}:[A-Za-z0-9_-]{30,80}$`)
	telegramChatPattern  = regexp.MustCompile(`^(-?\d{1,20}|@[A-Za-z][A-Za-z0-9_]{3,63})$`)
)

// telegramView is what the browser sees and sends. Empty secrets keep the stored ones.
type telegramView struct {
	Enabled           bool            `json:"enabled"`
	Token             string          `json:"token,omitempty"`
	TokenSet          bool            `json:"tokenSet"`
	ChatID            string          `json:"chatId"`
	Events            map[string]bool `json:"events"`
	AbnormalGB        int             `json:"abnormalGB"`
	DailyHour         int             `json:"dailyHour"`
	BackupDays        int             `json:"backupDays"`
	BackupPassword    string          `json:"backupPassword,omitempty"`
	BackupPasswordSet bool            `json:"backupPasswordSet"`
}

func (m *CoreManager) telegramSettings() *TelegramSettings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Settings.Telegram // replaced as a whole, never changed in place
}

func (m *CoreManager) telegramView() telegramView {
	stored := m.telegramSettings()
	if stored == nil {
		stored = &TelegramSettings{DailyHour: telegramDefaultDailyHour}
	}
	active := *stored
	active.Enabled, active.Token, active.ChatID = true, "x", "x"
	view := telegramView{Enabled: stored.Enabled, TokenSet: stored.Token != "", ChatID: stored.ChatID, Events: map[string]bool{},
		AbnormalGB: max(stored.AbnormalGB, 0), DailyHour: stored.DailyHour, BackupDays: max(stored.BackupDays, 1), BackupPasswordSet: stored.BackupPassword != ""}
	if view.AbnormalGB == 0 {
		view.AbnormalGB = telegramDefaultAbnormalGB
	}
	for _, event := range telegramEvents {
		view.Events[event.name] = active.on(event.name)
	}
	return view
}

func (m *CoreManager) saveTelegram(view telegramView) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.state.Settings.Telegram
	next := TelegramSettings{Enabled: view.Enabled, Token: strings.TrimSpace(view.Token), ChatID: strings.TrimSpace(view.ChatID), Events: map[string]bool{},
		AbnormalGB: view.AbnormalGB, DailyHour: view.DailyHour, BackupDays: view.BackupDays, BackupPassword: view.BackupPassword}
	if previous != nil {
		next.Token = valueOr(next.Token, previous.Token)
		next.BackupPassword = valueOr(next.BackupPassword, previous.BackupPassword)
	}
	for _, event := range telegramEvents {
		value, ok := view.Events[event.name]
		next.Events[event.name] = value || !ok && event.on
	}
	if next.Token != "" && !telegramTokenPattern.MatchString(next.Token) {
		return errors.New("Telegram Bot Token 格式不正确")
	}
	if next.ChatID != "" && !telegramChatPattern.MatchString(next.ChatID) {
		return errors.New("Telegram Chat ID 格式不正确")
	}
	if next.Enabled && (next.Token == "" || next.ChatID == "") {
		return errors.New("请先填写 Bot Token 和 Chat ID")
	}
	if next.AbnormalGB < 1 || next.AbnormalGB > 100000 || next.DailyHour < 0 || next.DailyHour > 23 || next.BackupDays < 1 || next.BackupDays > 30 {
		return errors.New("Telegram 通知设置无效")
	}
	if next.Events["backup"] && len([]rune(next.BackupPassword)) < backupPasswordMin {
		return fmt.Errorf("自动备份需要至少 %d 个字符的备份密码", backupPasswordMin)
	}
	m.state.Settings.Telegram = &next
	if err := m.saveLocked(); err != nil {
		m.state.Settings.Telegram = previous
		return err
	}
	return nil
}

type telegramError struct {
	code        int
	description string
	retryAfter  time.Duration
}

func (e *telegramError) Error() string { return "Telegram 返回错误: " + e.description }

// telegramCall runs one method of the bot API. The token is part of the URL, so
// errors of the HTTP client never leave this function unchanged.
func telegramCall(ctx context.Context, settings TelegramSettings, method, contentType string, body io.Reader) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPI+"/bot"+settings.Token+"/"+method, body)
	if err != nil {
		return errors.New("连接 Telegram 失败")
	}
	request.Header.Set("Content-Type", contentType)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		if cause := errors.Unwrap(err); cause != nil {
			err = cause
		}
		return errors.New("连接 Telegram 失败: " + strings.ReplaceAll(err.Error(), settings.Token, "***"))
	}
	defer response.Body.Close()
	var answer struct {
		OK          bool   `json:"ok"`
		Code        int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&answer); err != nil || !answer.OK {
		return &telegramError{code: response.StatusCode, description: strings.ReplaceAll(valueOr(answer.Description, response.Status), settings.Token, "***"),
			retryAfter: time.Duration(answer.Parameters.RetryAfter) * time.Second}
	}
	return nil
}

func telegramSend(ctx context.Context, settings TelegramSettings, text string) error {
	if characters := []rune(text); len(characters) > telegramMaxMessage {
		text = string(characters[:telegramMaxMessage]) + "…"
	}
	data, err := json.Marshal(map[string]any{"chat_id": settings.ChatID, "text": text, "link_preview_options": map[string]any{"is_disabled": true}})
	if err != nil {
		return err
	}
	return telegramCall(ctx, settings, "sendMessage", "application/json", bytes.NewReader(data))
}

func telegramSendFile(ctx context.Context, settings TelegramSettings, name string, data []byte, caption string) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("chat_id", settings.ChatID)
	_ = form.WriteField("caption", caption)
	part, err := form.CreateFormFile("document", name)
	if err == nil {
		_, err = part.Write(data)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		return err
	}
	return telegramCall(ctx, settings, "sendDocument", form.FormDataContentType(), &body)
}

func telegramText(language, id string, args ...string) string {
	index := max(slices.Index(telegramTextLanguages, language), 0)
	return strings.NewReplacer(args...).Replace(telegramTexts[id][index])
}

// notice is one line of a message; it is translated when it is sent.
type notice struct {
	event string // the switch it belongs to
	text  string // key of telegramTexts
	args  []string
}

// telegramNotifier collects notices and sends them merged into few messages.
type telegramNotifier struct {
	app     *App
	mu      sync.Mutex // never taken before CoreManager.mu
	queue   []notice
	dropped int
	sent    map[string]time.Time // notice.text of throttled events -> last message
	last    time.Time
	wait    time.Time // do not send before
	failure time.Duration
	started time.Time
	watch   telegramWatch
}

// notify queues a notice. It may be called with m.mu held.
func (m *CoreManager) notify(event, text string, args ...string) {
	n := m.notifier
	if n == nil {
		return
	}
	pairs := make([]string, 0, len(args))
	for index := 0; index+1 < len(args); index += 2 {
		pairs = append(pairs, "{"+args[index]+"}", args[index+1])
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.queue) >= telegramMaxQueue {
		n.queue = n.queue[1:]
		n.dropped++
	}
	n.queue = append(n.queue, notice{event, text, pairs})
}

// take removes the notices that may be sent now.
func (n *telegramNotifier) take(settings *TelegramSettings, now time.Time) ([]notice, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ready, held := []notice{}, []notice{}
	for _, item := range n.queue {
		if !settings.on(item.event) {
			continue
		}
		if interval := telegramEventInterval[item.text]; interval > 0 && now.Sub(n.sent[item.text]) < interval {
			held = append(held, item)
			continue
		}
		ready = append(ready, item)
	}
	n.queue = held
	dropped := n.dropped
	n.dropped = 0
	return ready, dropped
}

// flush sends what is waiting as one message.
func (n *telegramNotifier) flush(ctx context.Context, now time.Time) {
	settings := n.app.manager.telegramSettings()
	if now.Before(n.wait) || now.Sub(n.last) < telegramMinInterval {
		return
	}
	items, dropped := n.take(settings, now)
	if len(items) == 0 {
		return
	}
	language := n.app.lang()
	order, lines := []string{}, map[string][]string{}
	counts := map[string]int{}
	for _, item := range items {
		args := slices.Clone(item.args)
		for index := 1; index < len(args); index += 2 {
			args[index] = translateMessage(args[index], language) // errors
		}
		line := telegramText(language, item.text, args...)
		if counts[line]++; counts[line] > 1 {
			continue
		}
		if len(lines[item.text]) == 0 {
			order = append(order, item.text)
		}
		lines[item.text] = append(lines[item.text], line)
	}
	text := []string{n.app.panelLabel(), ""}
	for _, id := range order {
		shown := lines[id]
		if len(shown) > telegramLinesPerEvent {
			shown = shown[:telegramLinesPerEvent]
		}
		for _, line := range shown {
			if counts[line] > 1 {
				line += " ×" + strconv.Itoa(counts[line])
			}
			text = append(text, line)
		}
		if rest := len(lines[id]) - len(shown); rest > 0 {
			text = append(text, telegramText(language, "more", "{n}", strconv.Itoa(rest)))
		}
	}
	if dropped > 0 {
		text = append(text, telegramText(language, "more", "{n}", strconv.Itoa(dropped)))
	}
	sendContext, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := telegramSend(sendContext, *settings, strings.Join(text, "\n")); err != nil {
		n.failed(err, now)
		n.mu.Lock()
		n.queue = append(items, n.queue...)
		if extra := len(n.queue) - telegramMaxQueue; extra > 0 {
			n.queue = n.queue[extra:]
			n.dropped += extra
		}
		n.mu.Unlock()
		return
	}
	n.failure, n.last = 0, now
	for _, id := range order {
		n.sent[id] = now
	}
}

// failed waits longer after every failure in a row, or as long as Telegram asks.
func (n *telegramNotifier) failed(err error, now time.Time) {
	if n.failure == 0 {
		n.app.manager.addLog("Telegram 通知发送失败: " + err.Error())
	}
	n.failure = min(max(n.failure*2, 30*time.Second), 10*time.Minute)
	wait := n.failure
	var refused *telegramError
	if errors.As(err, &refused) && refused.retryAfter > 0 {
		wait = min(refused.retryAfter, time.Hour)
	}
	n.wait = now.Add(wait)
}

// panelLabel names this panel in a message.
func (a *App) panelLabel() string {
	name := ""
	if a.peers != nil {
		name = a.peers.selfNode().Name
	}
	a.manager.mu.Lock()
	name = valueOr(name, strings.TrimSpace(a.manager.state.Settings.PanelDomain))
	a.manager.mu.Unlock()
	return strings.TrimSuffix("m-ui · "+name, " · ")
}

func newTelegramNotifier(a *App) *telegramNotifier {
	return &telegramNotifier{app: a, sent: map[string]time.Time{}, started: time.Now(), watch: loadTelegramWatch(a.manager.dataDir)}
}

func (n *telegramNotifier) run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for tick := 0; ; tick++ {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if tick%6 == 0 {
				n.scan(ctx, now)
			}
			n.flush(ctx, now)
		}
	}
}

// handleTelegram reads (GET) and saves (PUT) the settings and sends a test
// message with the values of the form (POST).
func (a *App) handleTelegram(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.manager.telegramView()})
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	var input telegramView
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求格式无效")})
		return
	}
	var err error
	if r.Method == http.MethodPut {
		err = a.manager.saveTelegram(input)
	} else {
		err = a.testTelegram(r.Context(), input)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.manager.telegramView()})
}

func (a *App) testTelegram(ctx context.Context, input telegramView) error {
	settings := TelegramSettings{Token: strings.TrimSpace(input.Token), ChatID: strings.TrimSpace(input.ChatID)}
	if stored := a.manager.telegramSettings(); stored != nil && settings.Token == "" {
		settings.Token = stored.Token
	}
	if settings.Token == "" || settings.ChatID == "" {
		return errors.New("请先填写 Bot Token 和 Chat ID")
	}
	if !telegramTokenPattern.MatchString(settings.Token) {
		return errors.New("Telegram Bot Token 格式不正确")
	}
	if !telegramChatPattern.MatchString(settings.ChatID) {
		return errors.New("Telegram Chat ID 格式不正确")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return telegramSend(ctx, settings, a.panelLabel()+"\n\n"+telegramText(a.lang(), "test"))
}
