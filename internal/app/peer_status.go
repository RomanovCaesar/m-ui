package app

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Paired panels show each other's state: one signed request that carries a fresh
// X25519 key, one signed answer that is encrypted with it. The endpoint is apart
// from the membership messages, whose format older panels check strictly.

const (
	peerStatusWirePath = "/_m-ui/peer/status/v1"
	peerStatusSchema   = 1
	peerStatusLimit    = 64 << 10
	peerStatusTimeout  = 6 * time.Second
	// How long a measured state and a collected overview are reused.
	peerStatusFresh    = 2 * time.Second
	peerOverviewFresh  = 4 * time.Second
	peerStatusParallel = 16
)

// peerPanelStatus is what one panel tells the others. No names of clients, no
// addresses and not the path of the panel.
type peerPanelStatus struct {
	Schema        int     `json:"schema"`
	Sharing       bool    `json:"sharing"`
	Time          int64   `json:"time,omitempty"`
	PanelVersion  string  `json:"panelVersion,omitempty"`
	CoreVersion   string  `json:"coreVersion,omitempty"`
	CoreRunning   bool    `json:"coreRunning"`
	CoreUptime    uint64  `json:"coreUptime,omitempty"`
	PanelUptime   uint64  `json:"panelUptime,omitempty"`
	OSUptime      uint64  `json:"osUptime,omitempty"`
	CPUPercent    float64 `json:"cpuPercent"`
	CPUCores      int     `json:"cpuCores,omitempty"`
	MemoryUsed    uint64  `json:"memoryUsed"`
	MemoryTotal   uint64  `json:"memoryTotal"`
	DiskUsed      uint64  `json:"diskUsed"`
	DiskTotal     uint64  `json:"diskTotal"`
	SpeedUp       uint64  `json:"speedUp"` // bytes per second
	SpeedDown     uint64  `json:"speedDown"`
	TodayUp       uint64  `json:"todayUp"`
	TodayDown     uint64  `json:"todayDown"`
	Clients       int     `json:"clients"`
	ClientsOnline int     `json:"clientsOnline"`
	Inbounds      int     `json:"inbounds"`
}

type peerStatusState struct {
	mu         sync.Mutex // guards own
	own        peerPanelStatus
	ownAt      time.Time
	overviewMu sync.Mutex // guards the rest, held while collecting
	overview   []peerOverviewRow
	overviewAt time.Time
}

type trafficSpeed struct {
	up, down uint64
	at       time.Time
}

// speedLocked is the traffic per second of the last sample.
func (m *CoreManager) speedLocked(now time.Time) (up, down uint64) {
	if !m.runningLocked() || now.Sub(m.speed.at) > 15*time.Second {
		return 0, 0
	}
	return m.speed.up, m.speed.down
}

func (m *CoreManager) recordSpeedLocked(up, down uint64, now time.Time) {
	if elapsed := now.Sub(m.speed.at).Seconds(); elapsed > 0.2 && elapsed < 60 {
		m.speed.up, m.speed.down = uint64(float64(up)/elapsed), uint64(float64(down)/elapsed)
	} else {
		m.speed.up, m.speed.down = 0, 0
	}
	m.speed.at = now
}

// onlineClientsLocked counts the clients with an open connection.
func (m *CoreManager) onlineClientsLocked() int {
	users := map[string]map[string]bool{}
	for _, sample := range m.connectionStats {
		if users[sample.InboundName] == nil {
			users[sample.InboundName] = map[string]bool{}
		}
		users[sample.InboundName][sample.InboundUser] = true
	}
	online := 0
	for _, inbound := range m.state.Inbounds {
		connected := users[inbound.Name]
		for _, client := range inbound.Clients {
			for user := range connected {
				if user != "" && clientMatchesUser(client, user) || user == "" && len(inbound.Clients) == 1 && soleClientOwnsTraffic(inbound) {
					online++
					break
				}
			}
		}
	}
	return online
}

// panelStatus measures this panel.
func (a *App) panelStatus() peerPanelStatus {
	cache := &a.peerStatus
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if time.Since(cache.ownAt) < peerStatusFresh {
		return cache.own
	}
	m := a.manager
	stats := collectSystemStats(m.dataDir)
	if cache.ownAt.IsZero() {
		// The load of the processor is measured between two calls.
		time.Sleep(cpuMeterInterval)
		stats = collectSystemStats(m.dataDir)
	}
	version, now := m.coreVersion(), time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	status := peerPanelStatus{
		Schema: peerStatusSchema, Sharing: true, Time: now.Unix(), PanelVersion: appVersion, CoreVersion: version, CoreRunning: m.runningLocked(),
		OSUptime: stats.OSUptime, CPUPercent: stats.CPUPercent, CPUCores: stats.CPUCores, MemoryUsed: stats.MemoryUsed, MemoryTotal: stats.MemoryTotal,
		DiskUsed: stats.DiskUsed, DiskTotal: stats.DiskTotal, Inbounds: len(m.state.Inbounds), ClientsOnline: m.onlineClientsLocked(),
	}
	if status.CoreRunning && !m.started.IsZero() {
		status.CoreUptime = uint64(now.Sub(m.started).Seconds())
	}
	if !m.panelStarted.IsZero() {
		status.PanelUptime = uint64(now.Sub(m.panelStarted).Seconds())
	}
	status.SpeedUp, status.SpeedDown = m.speedLocked(now)
	for _, inbound := range m.state.Inbounds {
		status.Clients += len(inbound.Clients)
	}
	status.TodayUp, status.TodayDown = m.trafficTodayLocked(now)
	cache.own, cache.ownAt = status, now
	return status
}

func (m *CoreManager) trafficTodayLocked(now time.Time) (up, down uint64) {
	date := now.In(m.historyLocationLocked()).Format(trafficDayLayout)
	day := m.history.day
	if m.history.date != date || day == nil {
		day = m.readHistoryDay(date)
	}
	for _, hour := range day[""] {
		up, down = up+hour[0], down+hour[1]
	}
	return up, down
}

func (a *App) servePeerStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.peers == nil || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	_ = controller.SetWriteDeadline(time.Now().Add(15 * time.Second))
	defer r.Body.Close()
	var message inboundSyncWire
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, peerStatusLimit)).Decode(&message) != nil {
		http.Error(w, "invalid message", http.StatusBadRequest)
		return
	}
	if err := a.peers.verifySyncWire(message, "status", "", "", true); err != nil {
		http.Error(w, "not accepted", http.StatusForbidden)
		return
	}
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		http.Error(w, "key generation failed", http.StatusInternalServerError)
		return
	}
	key, err := syncSessionKey(private, message.Key, message.Sender.ID, message.Recipient)
	if err != nil {
		http.Error(w, "invalid session key", http.StatusBadRequest)
		return
	}
	status := peerPanelStatus{Schema: peerStatusSchema}
	a.manager.mu.Lock()
	hidden := a.manager.state.PeerStatusHidden
	a.manager.mu.Unlock()
	if !hidden {
		status = a.panelStatus()
	}
	data, _ := json.Marshal(status)
	reply := inboundSyncWire{Kind: "status-reply", Recipient: message.Sender.ID, ReplyTo: message.Nonce, Key: base64.StdEncoding.EncodeToString(private.PublicKey().Bytes())}
	if reply.Ciphertext, err = encryptSync(key, data, "status:"+message.Nonce); err == nil {
		err = a.peers.signSyncWire(&reply)
	}
	if err != nil {
		http.Error(w, "answer failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

var errPeerStatusUnsupported = errors.New("需要升级到 v0.4.3 才能查看状态")

func (a *App) fetchPeerStatus(ctx context.Context, node PeerNode) (status peerPanelStatus, err error) {
	if node.Endpoint == "" {
		return status, errors.New("对方尚未公布联机地址")
	}
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return status, err
	}
	message := inboundSyncWire{Kind: "status", Recipient: node.ID, Key: base64.StdEncoding.EncodeToString(private.PublicKey().Bytes())}
	response, err := a.syncWirePost(ctx, node, peerStatusWirePath, &message)
	if err != nil {
		if errors.Is(err, errSyncWireConnect) {
			err = errors.New("无法连接到这个面板")
		}
		return status, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden {
		return status, errors.New("对方拒绝了请求，请检查联机状态和两台服务器的时间")
	}
	var reply inboundSyncWire
	// An older panel answers with its 404 page or a redirect.
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, peerStatusLimit)).Decode(&reply) != nil {
		if response.StatusCode >= 500 {
			return status, errors.New("无法连接到这个面板")
		}
		return status, errPeerStatusUnsupported
	}
	if err = a.peers.verifySyncWire(reply, "status-reply", message.Nonce, node.ID, false); err != nil {
		return status, err
	}
	key, err := syncSessionKey(private, reply.Key, message.Sender.ID, node.ID)
	if err != nil {
		return status, err
	}
	data, err := decryptSync(key, reply.Ciphertext, "status:"+message.Nonce)
	if err != nil {
		return status, err
	}
	err = json.Unmarshal(data, &status)
	return status, err
}

const (
	peerStateOnline  = "online"
	peerStateHidden  = "hidden"  // its operator does not share the state
	peerStateUpgrade = "upgrade" // too old to answer
	peerStateOffline = "offline"
)

type peerOverviewRow struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Endpoint string           `json:"endpoint"`
	Self     bool             `json:"self,omitempty"`
	State    string           `json:"state"`
	Error    string           `json:"error,omitempty"`
	LastSeen time.Time        `json:"lastSeen,omitzero"`
	Status   *peerPanelStatus `json:"status,omitempty"`
	// A newer version runs on another panel of the network.
	PanelOutdated bool `json:"panelOutdated,omitempty"`
	CoreOutdated  bool `json:"coreOutdated,omitempty"`
}

func (a *App) peerOverview(ctx context.Context) []peerOverviewRow {
	cache := &a.peerStatus
	cache.overviewMu.Lock()
	defer cache.overviewMu.Unlock()
	view := a.peers.view()
	rows := []peerOverviewRow{{ID: view.Self.ID, Name: view.Self.Name, Endpoint: view.Self.Endpoint, Self: true, State: peerStateOnline}}
	for _, peer := range view.Peers {
		rows = append(rows, peerOverviewRow{ID: peer.ID, Name: peer.Name, Endpoint: peer.Endpoint, LastSeen: peer.LastSeen})
	}
	same := slices.EqualFunc(rows, cache.overview, func(a, b peerOverviewRow) bool { return a.ID == b.ID && a.Name == b.Name && a.Endpoint == b.Endpoint })
	if same && time.Since(cache.overviewAt) < peerOverviewFresh {
		return slices.Clone(cache.overview)
	}
	own := a.panelStatus()
	rows[0].Status = &own
	ctx, cancel := context.WithTimeout(ctx, peerStatusTimeout)
	defer cancel()
	slots := make(chan struct{}, peerStatusParallel)
	var wait sync.WaitGroup
	for index := range rows[1:] {
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			row, node := &rows[index+1], view.Peers[index].PeerNode
			status, err := a.fetchPeerStatus(ctx, node)
			switch {
			case errors.Is(err, errPeerStatusUnsupported):
				row.State, row.Error = peerStateUpgrade, err.Error()
			case err != nil:
				row.State, row.Error = peerStateOffline, err.Error()
			case !status.Sharing:
				row.State = peerStateHidden
			default:
				row.State, row.Status = peerStateOnline, &status
			}
		}()
	}
	wait.Wait()
	markOutdated(rows)
	if ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		cache.overview, cache.overviewAt = rows, time.Now()
	}
	return slices.Clone(rows)
}

func markOutdated(rows []peerOverviewRow) {
	mark := func(version func(*peerPanelStatus) string, flag func(*peerOverviewRow) *bool) {
		for index := range rows {
			if rows[index].Status == nil {
				continue
			}
			own := version(rows[index].Status)
			*flag(&rows[index]) = slices.ContainsFunc(rows, func(other peerOverviewRow) bool {
				return other.Status != nil && coreVersionBefore(own, strings.TrimPrefix(version(other.Status), "v"))
			})
		}
	}
	mark(func(s *peerPanelStatus) string { return s.PanelVersion }, func(r *peerOverviewRow) *bool { return &r.PanelOutdated })
	mark(func(s *peerPanelStatus) string { return s.CoreVersion }, func(r *peerOverviewRow) *bool { return &r.CoreOutdated })
}

func (m *CoreManager) setPeerStatusHidden(hidden bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.PeerStatusHidden == hidden {
		return nil
	}
	m.state.PeerStatusHidden = hidden
	if err := m.saveLocked(); err != nil {
		m.state.PeerStatusHidden = !hidden
		return err
	}
	return nil
}

func (a *App) handlePeerOverview(w http.ResponseWriter, r *http.Request) {
	a.manager.mu.Lock()
	hidden := a.manager.state.PeerStatusHidden
	a.manager.mu.Unlock()
	rows := a.peerOverview(r.Context())
	language := a.lang()
	for index := range rows {
		rows[index].Error = translateMessage(rows[index].Error, language)
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: map[string]any{"panels": rows, "shareStatus": !hidden}})
}
