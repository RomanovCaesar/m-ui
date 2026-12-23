package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// 策略组的当前节点：直接读写运行中的 Mihomo，不经过 state.json。切换立即生效，
// 选择由 Mihomo 自己记在 cache.db（profile.store-selected），重启后仍在。

// coreCallError is an answer of the controller other than success.
type coreCallError struct {
	status  int
	message string
}

func (e *coreCallError) Error() string { return e.message }

// coreCall talks to the controller of the running core. Links are removed from
// its error messages.
func (m *CoreManager) coreCall(ctx context.Context, method, path string, body, target any) error {
	m.mu.Lock()
	address, secret, running := m.state.Settings.APIAddress, m.state.Settings.APISecret, m.runningLocked()
	m.mu.Unlock()
	if !running {
		return fmt.Errorf("请先启动 Mihomo，并应用已保存的配置")
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://"+address+path, payload)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("连接 Mihomo 失败: %w", errors.Unwrap(err))
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		var failure struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&failure)
		return &coreCallError{status: response.StatusCode, message: hideLinks(valueOr(failure.Message, response.Status))}
	}
	if target == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, 64<<20)).Decode(target)
}

const coreSelectorType = "Selector"

type coreGroup struct {
	Name string   `json:"name"`
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

type proxyGroupStatus struct {
	Name       string `json:"name"`
	Now        string `json:"now"`
	Selectable bool   `json:"selectable"`
}

type proxyGroupNode struct {
	Name   string `json:"name"`
	Delay  int    `json:"delay,omitempty"`
	Tested bool   `json:"tested,omitempty"`
}

type proxyGroupDetail struct {
	proxyGroupStatus
	Nodes  []proxyGroupNode `json:"nodes"`
	Closed int              `json:"closed,omitempty"`
}

func groupError(err error) error {
	var failure *coreCallError
	if !errors.As(err, &failure) {
		return err
	}
	if failure.status == http.StatusNotFound {
		return fmt.Errorf("策略组尚未应用到运行中的 Mihomo，请先保存并重启 Mihomo")
	}
	return fmt.Errorf("Mihomo 拒绝了请求: %s", failure.message)
}

// proxyGroupStatuses lists the node each saved group uses at the moment.
func (m *CoreManager) proxyGroupStatuses(ctx context.Context) ([]proxyGroupStatus, error) {
	m.mu.Lock()
	saved := map[string]bool{}
	for _, item := range m.state.Outbounds {
		saved[item.Name] = item.Kind == "group"
	}
	running := m.runningLocked()
	m.mu.Unlock()
	statuses := []proxyGroupStatus{}
	if !running {
		return statuses, nil
	}
	var loaded struct {
		Proxies []coreGroup `json:"proxies"`
	}
	if err := m.coreCall(ctx, http.MethodGet, "/group", nil, &loaded); err != nil {
		return nil, groupError(err)
	}
	for _, group := range loaded.Proxies {
		// A load-balance group has no current node.
		if saved[group.Name] && group.Now != "" {
			statuses = append(statuses, proxyGroupStatus{Name: group.Name, Now: group.Now, Selectable: group.Type == coreSelectorType})
		}
	}
	// Mihomo lists them in random order.
	slices.SortFunc(statuses, func(a, b proxyGroupStatus) int { return strings.Compare(a.Name, b.Name) })
	return statuses, nil
}

func (m *CoreManager) coreGroup(ctx context.Context, name string) (coreGroup, error) {
	var group coreGroup
	err := m.coreCall(ctx, http.MethodGet, "/group/"+url.PathEscape(name), nil, &group)
	return group, groupError(err)
}

// proxyGroupDetail lists the nodes of a group. measured, when set, holds the
// results of a test that has just run.
func (m *CoreManager) proxyGroupDetail(ctx context.Context, name string, measured map[string]int) (proxyGroupDetail, error) {
	group, err := m.coreGroup(ctx, name)
	if err != nil {
		return proxyGroupDetail{}, err
	}
	detail := proxyGroupDetail{proxyGroupStatus: proxyGroupStatus{Name: name, Now: group.Now, Selectable: group.Type == coreSelectorType}, Nodes: []proxyGroupNode{}}
	known := map[string]proxyGroupNode{}
	if measured == nil {
		// Nodes of providers are only listed here, together with plain proxies.
		var loaded coreProviders
		if err := m.coreCall(ctx, http.MethodGet, "/providers/proxies", nil, &loaded); err != nil {
			return detail, groupError(err)
		}
		for _, provider := range loaded.Providers {
			for _, node := range provider.Proxies {
				if delay, tested := node.delay(); tested && (known[node.Name].Delay == 0 || delay > 0) {
					known[node.Name] = proxyGroupNode{Delay: delay, Tested: true}
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, node := range group.All {
		// Mihomo selects by name, so of two equal names only the first can be used.
		if seen[node] {
			continue
		}
		seen[node] = true
		item := known[node]
		if measured != nil {
			item = proxyGroupNode{Delay: measured[node], Tested: true}
		}
		item.Name = node
		detail.Nodes = append(detail.Nodes, item)
	}
	return detail, nil
}

func (m *CoreManager) testProxyGroup(ctx context.Context, name string) (map[string]int, error) {
	m.mu.Lock()
	testURL := valueOr(effectiveMihomoBasics(m.state).OutboundTestURL, defaultMihomoTestURL)
	m.mu.Unlock()
	measured := map[string]int{}
	query := url.Values{"url": {testURL}, "timeout": {"5000"}}
	err := m.coreCall(ctx, http.MethodGet, "/group/"+url.PathEscape(name)+"/delay?"+query.Encode(), nil, &measured)
	var failure *coreCallError
	if errors.As(err, &failure) && failure.status == http.StatusGatewayTimeout {
		// Not one node answered: a result, not an error.
		return measured, nil
	}
	return measured, groupError(err)
}

// selectProxyGroupNode switches a select group and, on request, closes the
// connections that still use another node of it.
func (m *CoreManager) selectProxyGroupNode(ctx context.Context, name, node string, closeConnections bool) (int, error) {
	group, err := m.coreGroup(ctx, name)
	if err != nil {
		return 0, err
	}
	// Mihomo would also pin a node of a url-test group.
	if group.Type != coreSelectorType {
		return 0, fmt.Errorf("只有 select 策略组可以手动切换节点；如果刚改过类型，请先保存并重启 Mihomo")
	}
	if !slices.Contains(group.All, node) {
		return 0, fmt.Errorf("节点已不在策略组里，请重新打开列表")
	}
	if err := m.coreCall(ctx, http.MethodPut, "/proxies/"+url.PathEscape(name), map[string]string{"name": node}, nil); err != nil {
		return 0, groupError(err)
	}
	m.addLog(fmt.Sprintf("手动切换策略组节点: %s → %s", name, node))
	if !closeConnections {
		return 0, nil
	}
	var active struct {
		Connections []struct {
			ID     string   `json:"id"`
			Chains []string `json:"chains"`
		} `json:"connections"`
	}
	if err := m.coreCall(ctx, http.MethodGet, "/connections", nil, &active); err != nil {
		return 0, groupError(err)
	}
	closed := 0
	for _, connection := range active.Connections {
		// Chains run from the node outwards: the member comes before its group.
		at := slices.Index(connection.Chains, name)
		if at < 1 || connection.Chains[at-1] == node {
			continue
		}
		if m.coreCall(ctx, http.MethodDelete, "/connections/"+url.PathEscape(connection.ID), nil, nil) == nil {
			closed++
		}
	}
	return closed, nil
}

// handleMihomoGroups serves the current nodes of the groups:
//
//	GET              node in use, for every group
//	GET ?name=       nodes of one group
//	POST {name, action: "test"}
//	POST {name, action: "select", node, closeConnections}
func (a *App) handleMihomoGroups(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var input struct {
		Name             string `json:"name"`
		Action           string `json:"action"`
		Node             string `json:"node"`
		CloseConnections bool   `json:"closeConnections"`
	}
	switch r.Method {
	case http.MethodGet:
		input.Name = r.URL.Query().Get("name")
	case http.MethodPost:
		if err := decodeJSON(r, &input); err != nil || input.Action != "test" && input.Action != "select" {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: "invalid group request"})
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	fail := func(err error) {
		writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(err.Error())})
	}
	if r.Method == http.MethodGet && input.Name == "" {
		statuses, err := a.manager.proxyGroupStatuses(ctx)
		if err != nil {
			fail(err)
			return
		}
		writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: statuses})
		return
	}
	a.manager.mu.Lock()
	known := slices.ContainsFunc(a.manager.state.Outbounds, func(item MihomoOutbound) bool {
		return item.Kind == "group" && strings.TrimSpace(item.Name) == input.Name
	})
	a.manager.mu.Unlock()
	if !known {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("策略组不存在")})
		return
	}
	var measured map[string]int
	var err error
	closed := 0
	switch input.Action {
	case "test":
		measured, err = a.manager.testProxyGroup(ctx, input.Name)
	case "select":
		closed, err = a.manager.selectProxyGroupNode(ctx, input.Name, input.Node, input.CloseConnections)
	}
	if err != nil {
		fail(err)
		return
	}
	detail, err := a.manager.proxyGroupDetail(ctx, input.Name, measured)
	if err != nil {
		fail(err)
		return
	}
	detail.Closed = closed
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: detail})
}
