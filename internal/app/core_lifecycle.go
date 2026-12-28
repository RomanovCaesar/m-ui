package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Starting, stopping, restarting and hot-reloading Mihomo.
//
// Every change reaches the running core through applyCore. It asks the core to
// load the new configuration in place, which keeps the listeners that did not
// change and everyone's connections, and only restarts the core when a reload
// cannot do the job (see planReload).

// hotReloadMinCore is the oldest core the reload was tested with.
const hotReloadMinCore = "v1.19.34"

const (
	applyDelay      = 300 * time.Millisecond // collects the saves of one bulk action
	applyRetryDelay = time.Minute
	reloadTimeout   = 90 * time.Second // new subscription sources are downloaded inside the call
)

// coreCrashDelays are the waits before a core that exited on its own is started
// again; the last one repeats. A core that ran for coreStableUptime starts over.
var coreCrashDelays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, time.Minute}

const coreStableUptime = 5 * time.Minute

// applyStatus tells the panel what became of the last change.
type applyStatus struct {
	Busy    bool          `json:"busy"`
	Pending *applyPending `json:"pending,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// applyPending is a saved change that waits for the operator, because applying it
// drops connections that are in use.
type applyPending struct {
	Restart     bool     `json:"restart"`
	Inbounds    []string `json:"inbounds"`
	Connections int      `json:"connections"`
}

// prepareCore compiles the current state, writes config.yaml and lets the core
// check it. Nothing that runs is touched.
func (m *CoreManager) prepareCore(test bool) (*coreConfig, error) {
	version := m.coreVersion()
	m.mu.Lock()
	err := checkCoreFeatures(m.state.Inbounds, m.state.Outbounds, version)
	if err == nil {
		err = checkProxyProvidersCore(m.state.ProxyProviders, version)
	}
	var config *coreConfig
	if err == nil {
		config, err = compileCoreConfig(m.state)
	}
	if err == nil {
		refusable := map[string]bool{}
		listeners, _ := config.root["listeners"].([]map[string]any)
		for _, listener := range listeners {
			refusable[inboundString(listener["name"])] = refusableByRule(m.state.Settings.Mode, listener)
		}
		config.rules = append(config.rules, m.ipLimitRulesLocked(refusable)...)
	}
	corePath := strings.TrimSpace(m.state.Settings.CorePath)
	providers := m.state.ProxyProviders
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err = config.finish(nil); err != nil {
		return nil, err
	}
	configPath := filepath.Join(m.dataDir, "config.yaml")
	if err = os.WriteFile(configPath, config.data, 0600); err != nil {
		return nil, err
	}
	if !test {
		return config, nil
	}
	if corePath == "" {
		return nil, fmt.Errorf("请先设置 Mihomo 核心路径")
	}
	if _, err = os.Stat(corePath); err != nil {
		return nil, fmt.Errorf("找不到 Mihomo 核心: %s", corePath)
	}
	output, err := coreCommand(corePath, m.dataDir, config.data, "-t", "-f", configPath).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("Mihomo 配置测试失败: %s", hideProviderLinks(strings.TrimSpace(string(output)), providers))
	}
	return config, nil
}

func (m *CoreManager) startCore() error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	m.mu.Lock()
	running := m.runningLocked()
	m.coreWanted = true
	m.mu.Unlock()
	if running {
		return nil
	}
	config, err := m.prepareCore(true)
	if err != nil {
		return err
	}
	return m.launchCore(config)
}

// launchCore starts the core with a configuration that passed prepareCore.
func (m *CoreManager) launchCore(config *coreConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningLocked() || !m.coreWanted {
		return nil
	}
	removeStaleProviderCaches(m.dataDir, m.state.ProxyProviders)
	removeStaleRuleSets(m.dataDir, m.state.RuleSets)
	seedProviderFiles(m.dataDir, config.root)
	cmd := coreCommand(strings.TrimSpace(m.state.Settings.CorePath), m.dataDir, config.data, "-f", filepath.Join(m.dataDir, "config.yaml"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	m.cmd, m.started = cmd, time.Now()
	m.applied = newAppliedConfig(m.dataDir, config)
	m.applyPending, m.applyError, m.applyUserEdits = nil, "", false
	m.addLogLocked("Mihomo 已启动")
	go m.captureLogs(stdout)
	go m.captureLogs(stderr)
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.cmd != cmd {
			return
		}
		m.addLogLocked("Mihomo 已退出: " + errorText(err))
		m.cmd = nil
		if time.Since(m.started) >= coreStableUptime {
			m.coreCrashes = 0
		}
		if m.coreWanted {
			if reportCrash(m.coreCrashes) {
				m.notify("core", "coreExit", "error", errorText(err))
			}
			go m.recoverCore()
		}
	}()
	return nil
}

// reportCrash keeps a core that crashes again and again from flooding Telegram.
func reportCrash(crashes int) bool { return crashes < 3 || crashes%10 == 0 }

// recoverCore starts a core that exited on its own again, until it runs or the
// operator stops it.
func (m *CoreManager) recoverCore() {
	lastError := ""
	for {
		m.mu.Lock()
		delay := coreCrashDelays[min(m.coreCrashes, len(coreCrashDelays)-1)]
		report := reportCrash(m.coreCrashes)
		m.coreCrashes++
		m.addLogLocked(fmt.Sprintf("Mihomo 意外退出，%d 秒后自动重新启动", int(delay.Seconds())))
		m.mu.Unlock()
		time.Sleep(delay)
		m.applyMu.Lock()
		m.mu.Lock()
		done := !m.coreWanted || m.runningLocked()
		m.mu.Unlock()
		var err error
		if !done {
			var config *coreConfig
			if config, err = m.prepareCore(true); err == nil {
				err = m.launchCore(config)
			}
		}
		m.applyMu.Unlock()
		if done || err == nil {
			if !done && report {
				m.notify("core", "coreBack")
			}
			return
		}
		if err.Error() != lastError {
			lastError = err.Error()
			m.addLog("Mihomo 自动启动失败: " + lastError)
			m.notify("core", "coreFail", "error", lastError)
		}
	}
}

// stopCore stops the core for good: nothing starts it again until startCore.
func (m *CoreManager) stopCore() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.coreWanted = false
	m.applyPending, m.applyError = nil, ""
	return m.killCoreLocked()
}

func (m *CoreManager) killCoreLocked() error {
	m.flushHistoryLocked(time.Now(), true)
	if !m.runningLocked() {
		// When systemd stops the service, the core can exit before the panel.
		if m.trafficUnsaved {
			_ = m.saveLocked()
		}
		return nil
	}
	cmd := m.cmd
	m.cmd = nil
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		m.cmd = cmd
		return err
	}
	m.addLogLocked("Mihomo 已停止")
	_ = m.saveLocked()
	return nil
}

func (m *CoreManager) restartCore() error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	m.mu.Lock()
	m.coreWanted = true
	m.mu.Unlock()
	return m.replaceCore()
}

// replaceCore restarts the core. The running one is only stopped after the new
// configuration passed the core's own check. Callers hold applyMu.
func (m *CoreManager) replaceCore() error {
	config, err := m.prepareCore(true)
	if err != nil {
		return err
	}
	m.mu.Lock()
	err = m.killCoreLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	return m.launchCore(config)
}

// applySaved hands a change the operator just saved to the running core.
func (m *CoreManager) applySaved() { m.scheduleApply(true) }

// scheduleApply applies the current state shortly, together with whatever is
// saved until then.
func (m *CoreManager) scheduleApply(userEdit bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.runningLocked() {
		return // the next start renders the state anyway
	}
	m.applyUserEdits = m.applyUserEdits || userEdit
	if m.applyScheduled {
		return
	}
	m.applyScheduled = true
	time.AfterFunc(applyDelay, func() {
		m.applyMu.Lock()
		defer m.applyMu.Unlock()
		m.mu.Lock()
		m.applyScheduled = false
		m.applying = true
		m.mu.Unlock()
		m.applyCore(false)
		m.mu.Lock()
		m.applying = false
		m.mu.Unlock()
	})
}

// applyNow applies everything saved, even when that drops connections.
func (m *CoreManager) applyNow() error {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()
	return m.applyCore(true)
}

// applyCore brings the running core up to the saved state. Unless force is set, a
// change by the operator that would drop connections in use waits for their
// consent instead. Callers hold applyMu.
func (m *CoreManager) applyCore(force bool) error {
	m.mu.Lock()
	running, applied := m.runningLocked(), m.applied
	m.mu.Unlock()
	if !running || applied == nil {
		_, err := m.prepareCore(false)
		return err
	}
	err := m.applyRunning(applied, force)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.applyFailedAt = time.Time{}
	message := ""
	if err != nil {
		message = err.Error()
		m.applyFailedAt = time.Now()
		if message != m.applyError {
			m.addLogLocked("应用配置失败: " + message)
		}
	}
	m.applyError = message
	return err
}

func (m *CoreManager) applyRunning(applied *appliedConfig, force bool) error {
	config, err := m.prepareCore(false)
	if err != nil {
		return err
	}
	plan := planReload(m.dataDir, applied, config)
	if coreVersionBefore(m.coreVersion(), hotReloadMinCore) {
		plan.restart = true
	}
	if err = config.finish(plan.rules); err != nil {
		return err
	}
	plan.unchanged = string(applied.data) == string(config.data)
	plan.restart = plan.restart && !plan.unchanged
	if !force && m.deferApply(plan) {
		return nil
	}
	busy := portsInUse(applied, config)
	if plan.restart {
		if err = m.replaceCore(); err != nil {
			return err
		}
	} else if !plan.unchanged || len(applied.failed) > 0 {
		if err = os.WriteFile(filepath.Join(m.dataDir, "config.yaml"), config.data, 0600); err != nil {
			return err
		}
		if err = m.reloadCore(config); err != nil {
			var refused *coreCallError
			if errors.As(err, &refused) {
				// The core parses everything before it changes anything, so the
				// old configuration is still in effect.
				return fmt.Errorf("Mihomo 配置测试失败: %w", err)
			}
			if err = m.replaceCore(); err != nil {
				return err
			}
		} else {
			m.mu.Lock()
			m.applied = applied.next(m.dataDir, config, busy)
			m.addLogLocked("配置已热加载，未改动的入站不受影响")
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	m.applyPending, m.applyUserEdits = nil, false
	m.mu.Unlock()
	m.closeShutOutConnections()
	if len(busy) > 0 {
		return fmt.Errorf("端口 %s 无法监听，可能已被其他程序占用", strings.Join(busy, ", "))
	}
	return nil
}

// deferApply records a change that has to wait for the operator's consent.
func (m *CoreManager) deferApply(plan reloadPlan) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.applyUserEdits || plan.unchanged || !plan.restart && len(plan.drops) == 0 {
		return false
	}
	count := 0
	for _, connection := range m.connectionStats {
		if plan.restart || slices.Contains(plan.drops, connection.InboundName) {
			count++
		}
	}
	if count == 0 {
		return false
	}
	m.applyPending = &applyPending{Restart: plan.restart, Inbounds: plan.drops, Connections: count}
	return true
}

// reloadCore sends the configuration itself: config.yaml may be rewritten by a
// save at any moment.
func (m *CoreManager) reloadCore(config *coreConfig) error {
	seedProviderFiles(m.dataDir, config.root)
	ctx, cancel := context.WithTimeout(context.Background(), reloadTimeout)
	defer cancel()
	return m.coreCall(ctx, http.MethodPut, "/configs", map[string]string{"payload": string(config.data)}, nil)
}

// retryApply repeats a failed apply now and then: a port may be free again.
func (m *CoreManager) retryApply() {
	m.mu.Lock()
	due := !m.applyFailedAt.IsZero() && time.Since(m.applyFailedAt) >= applyRetryDelay
	if due {
		m.applyFailedAt = time.Now()
	}
	m.mu.Unlock()
	if due {
		m.scheduleApply(false)
	}
}

func (m *CoreManager) applyStatus() applyStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return applyStatus{Busy: m.applyScheduled || m.applying, Pending: m.applyPending, Error: m.applyError}
}

// coreAPILocked is the controller address of the running core, which can differ
// from the saved one until the change is applied.
func (m *CoreManager) coreAPILocked() (address, secret string) {
	if m.applied != nil && m.runningLocked() {
		return m.applied.api, m.applied.secret
	}
	return m.state.Settings.APIAddress, m.state.Settings.APISecret
}

// closeShutOutConnections closes the connections of everyone the saved state does
// not let in any more. It also runs on every traffic sample: a session opened
// before the change can outlive its listener, and rules only stop new
// connections.
func (m *CoreManager) closeShutOutConnections() {
	snapshot, err := m.coreGet("/connections")
	if err == nil {
		m.closeShutOut(snapshot)
	}
}

func (m *CoreManager) closeShutOut(snapshot any) {
	root, _ := snapshot.(map[string]any)
	connections, _ := root["connections"].([]any)
	if len(connections) == 0 {
		return
	}
	m.mu.Lock()
	if m.applied == nil {
		m.mu.Unlock()
		return
	}
	admitted := currentAdmission(m.state, m.applied)
	unlimited := unlimitedAddresses(m.state.Settings)
	overLimit := map[string]bool{}
	for _, value := range connections {
		connection, _ := value.(map[string]any)
		if m.ipRefusedLocked(connection, unlimited) {
			overLimit[stringValue(connection["id"])] = true
		}
	}
	m.mu.Unlock()
	for _, value := range connections {
		connection, _ := value.(map[string]any)
		metadata, _ := connection["metadata"].(map[string]any)
		id := stringValue(connection["id"])
		if id == "" || !overLimit[id] && admitted.allows(stringValue(metadata["inboundName"]), stringValue(metadata["inboundUser"])) {
			continue
		}
		_, _ = m.coreRequest(http.MethodDelete, "/connections/"+id)
	}
}

// handleCoreApply serves the state of the last change (GET) and applies one that
// waits for consent (POST).
func (a *App) handleCoreApply(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		if err := a.manager.applyNow(); err != nil {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr(err.Error())})
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.coreApplyView()})
}

func (a *App) coreApplyView() applyStatus {
	status := a.manager.applyStatus()
	status.Error = a.tr(status.Error)
	return status
}

func toPlainJSON(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var plain map[string]any
	return plain, json.Unmarshal(data, &plain)
}
