package app

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 订阅源（Mihomo 的 proxy-providers）：服务器自己的出站节点来自一条订阅链接。下载、
// 缓存、定时更新和健康检查都由 Mihomo 做，这里只管配置、状态和安全边界：
//   - 分组里一个节点都没有时，Mihomo 默认改用 COMPATIBLE，也就是直连，流量会从本机
//     出去。所以引用订阅源的分组一律写上 empty-fallback: REJECT。
//   - 订阅里的 direct 节点会被排除，否则名义上走代理，实际是直连。
//   - 拉取默认固定走 DIRECT。不写的话会按分流规则走，MATCH 指向这个订阅源的分组时，
//     要先有节点才能拉到节点。
//   - 链接常带 token，而 Mihomo 拉取失败会把整条链接写进日志，进面板日志前要遮掉。

const (
	proxyProviderMinCore      = "v1.19.27" // first core with empty-fallback
	proxyProviderDefaultHours = 24
	proxyProviderMaxHours     = 24 * 30
	proxyProviderMaxCount     = 50
	proxyProviderSizeLimit    = 10 << 20
	proxyProviderCacheDir     = "providers"
	proxyProviderCachePrefix  = "mui-"
)

type MihomoProvider struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	UpdateHours   int    `json:"updateHours"`
	Filter        string `json:"filter,omitempty"`
	ExcludeFilter string `json:"excludeFilter,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	// Proxy is the outbound that downloads the link.
	Proxy string `json:"proxy,omitempty"`
}

var (
	providerIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// Mihomo's regexp2 knows lookaround and backreferences, Go's regexp does not.
	regexpLookaround = regexp.MustCompile(`\(\?(?:<?[=!]|>)`)
	regexpBackref    = regexp.MustCompile(`\\[1-9k]`)
)

func validateProviderFilter(filter string) error {
	if len(filter) > 1024 || strings.ContainsAny(filter, "\r\n") {
		return fmt.Errorf("节点筛选不是有效的正则表达式")
	}
	for _, pattern := range strings.Split(filter, "`") {
		if regexpBackref.MatchString(pattern) {
			continue
		}
		if _, err := regexp.Compile(regexpLookaround.ReplaceAllString(pattern, "(?:")); err != nil {
			return fmt.Errorf("节点筛选不是有效的正则表达式")
		}
	}
	return nil
}

// normalizeMihomoProviders checks the providers together with the outbounds
// that use them, or that they are downloaded through.
func normalizeMihomoProviders(input []MihomoProvider, outbounds []MihomoOutbound) ([]MihomoProvider, error) {
	providers := append([]MihomoProvider(nil), input...)
	if len(providers) > proxyProviderMaxCount {
		return nil, fmt.Errorf("订阅源数量超过上限")
	}
	names := map[string]int{}
	for index, item := range outbounds {
		names[item.Name] = index
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for index := range providers {
		item := &providers[index]
		item.Name = strings.TrimSpace(item.Name)
		item.Filter, item.ExcludeFilter = strings.TrimSpace(item.Filter), strings.TrimSpace(item.ExcludeFilter)
		item.Proxy = valueOr(strings.TrimSpace(item.Proxy), "DIRECT")
		if item.Name == "" || len(item.Name) > 128 || strings.ContainsAny(item.Name, ",\r\n") {
			return nil, fmt.Errorf("订阅源名称不能为空、包含逗号/换行或超过 128 个字符")
		}
		// "default" is the provider Mihomo builds from the plain proxies.
		if strings.EqualFold(item.Name, "default") || containsString(mihomoBuiltins, item.Name) {
			return nil, fmt.Errorf("订阅源 %s: %w", item.Name, errors.New("名称是 Mihomo 保留的名称"))
		}
		// Mihomo keeps a provider for each group under the group's name.
		if _, exists := names[item.Name]; exists || seen[item.Name] {
			return nil, fmt.Errorf("订阅源 %s: %w", item.Name, errors.New("名称与其他出站或订阅源重复"))
		}
		seen[item.Name] = true
		fail := func(err error) error { return fmt.Errorf("订阅源 %s: %w", item.Name, err) }
		link, err := cleanSubTemplateURL(item.URL)
		if err != nil {
			return nil, fail(err)
		}
		if link == "" {
			return nil, fail(errors.New("请填写订阅链接"))
		}
		item.URL = link
		if item.UpdateHours == 0 {
			item.UpdateHours = proxyProviderDefaultHours
		}
		if item.UpdateHours < 1 || item.UpdateHours > proxyProviderMaxHours {
			return nil, fail(errors.New("更新间隔必须是 1 到 720 小时"))
		}
		for _, filter := range []string{item.Filter, item.ExcludeFilter} {
			if err := validateProviderFilter(filter); err != nil {
				return nil, fail(err)
			}
		}
		if len(item.Prefix) > 64 || strings.ContainsAny(item.Prefix, "\r\n") {
			return nil, fail(errors.New("节点名前缀不能包含换行或超过 64 个字符"))
		}
		if item.ID == "" {
			if err := randomToken(&item.ID); err != nil {
				return nil, err
			}
			item.ID = item.ID[:12]
		}
		if !providerIDPattern.MatchString(item.ID) || ids[item.ID] {
			return nil, fail(errors.New("订阅源 ID 无效"))
		}
		ids[item.ID] = true
		if item.Proxy != "DIRECT" {
			if _, exists := names[item.Proxy]; !exists {
				return nil, fail(errors.New("拉取所用的出站不存在"))
			}
		}
	}
	for _, item := range outbounds {
		for _, name := range item.Use {
			if !seen[name] {
				return nil, fmt.Errorf("策略组 %s: 引用了不存在的订阅源: %s", item.Name, name)
			}
		}
	}
	for _, item := range providers {
		if outboundReachesProvider(item.Proxy, item.Name, outbounds, names) {
			return nil, fmt.Errorf("订阅源 %s: %w", item.Name, errors.New("不能通过自己的节点拉取自己"))
		}
	}
	return providers, nil
}

// outboundReachesProvider reports whether traffic sent to target may leave
// through a node of the provider.
func outboundReachesProvider(target, provider string, outbounds []MihomoOutbound, names map[string]int) bool {
	visited := map[string]bool{}
	var visit func(string) bool
	visit = func(name string) bool {
		index, exists := names[name]
		if !exists || visited[name] {
			return false
		}
		visited[name] = true
		item := outbounds[index]
		if containsString(item.Use, provider) || item.Kind == "group" && usesEveryProvider(item.Native) {
			return true
		}
		return slices.ContainsFunc(append([]string{item.DialerProxy}, item.Proxies...), visit)
	}
	return visit(target)
}

func usesEveryProvider(group map[string]any) bool {
	return boolValue(group["include-all"]) || boolValue(group["include-all-providers"])
}

// cachePath changes with the link: Mihomo prefers a fresh cache file to a
// download, so a new link would otherwise keep the old nodes for hours.
func (p MihomoProvider) cachePath() string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(p.URL))
	return fmt.Sprintf("./%s/%s%s-%08x.yaml", proxyProviderCacheDir, proxyProviderCachePrefix, p.ID, hash.Sum32())
}

func mihomoProviderConfig(providers []MihomoProvider, basics MihomoBasics) map[string]any {
	result := map[string]any{}
	for _, item := range providers {
		proxy := item.Proxy
		if proxy == "DIRECT" && basics.DirectIPVersion != "dual" {
			proxy = basicsDirectName
		}
		config := map[string]any{
			"type": "http", "url": item.URL, "path": item.cachePath(), "interval": item.UpdateHours * 3600,
			"proxy": proxy, "size-limit": proxyProviderSizeLimit, "exclude-type": "direct|dns|reject|rematch",
			"health-check": map[string]any{"enable": true, "url": valueOr(basics.OutboundTestURL, defaultMihomoTestURL), "interval": 300, "lazy": true},
		}
		if item.Filter != "" {
			config["filter"] = item.Filter
		}
		if item.ExcludeFilter != "" {
			config["exclude-filter"] = item.ExcludeFilter
		}
		if item.Prefix != "" {
			config["override"] = map[string]any{"additional-prefix": item.Prefix}
		}
		result[item.Name] = config
	}
	return result
}

// guardProviderGroups keeps a group whose providers have no nodes from falling
// back to a direct connection. An empty-fallback written by hand stays.
func guardProviderGroups(groups []map[string]any) {
	for index, group := range groups {
		_, uses := group["use"]
		if !uses && !usesEveryProvider(group) {
			continue
		}
		if _, exists := group["empty-fallback"]; exists {
			continue
		}
		guarded := maps.Clone(group)
		guarded["empty-fallback"] = "REJECT"
		groups[index] = guarded
	}
}

func checkProxyProvidersCore(providers []MihomoProvider, version string) error {
	if len(providers) > 0 && coreVersionBefore(version, proxyProviderMinCore) {
		return fmt.Errorf("订阅源需要 Mihomo %s 或更高版本（当前 %s），请先在仪表盘切换内核版本", proxyProviderMinCore, version)
	}
	return nil
}

// removeStaleProviderCaches deletes node lists of removed providers and old
// links. It runs before the core starts, so nothing is writing them.
func removeStaleProviderCaches(dataDir string, providers []MihomoProvider) {
	keep := map[string]bool{}
	for _, item := range providers {
		keep[filepath.Base(item.cachePath())] = true
	}
	files, _ := filepath.Glob(filepath.Join(dataDir, proxyProviderCacheDir, proxyProviderCachePrefix+"*.yaml"))
	for _, file := range files {
		if !keep[filepath.Base(file)] {
			if err := os.Remove(file); err != nil {
				log.Printf("remove old provider cache %s: %v", filepath.Base(file), err)
			}
		}
	}
}

var logLink = regexp.MustCompile(`(https?://)(?:[^\s"'\\/@]*@)?([^\s"'\\/?#]+)[^\s"'\\]*`)

func hideLinks(line string) string {
	return logLink.ReplaceAllString(line, "$1$2/***")
}

// hideProviderLinks removes subscription links from a line of Mihomo's log.
// Lines about providers lose the path of every link, since a redirect may lead
// to another address with the token still in it.
func hideProviderLinks(line string, providers []MihomoProvider, sets ...MihomoRuleSet) string {
	if !strings.Contains(line, "://") {
		return line
	}
	if strings.Contains(strings.ToLower(line), "provider") {
		return hideLinks(line)
	}
	for _, item := range providers {
		if strings.Contains(line, item.URL) {
			line = strings.ReplaceAll(line, item.URL, hideLinks(item.URL))
		}
	}
	for _, item := range sets {
		line = strings.ReplaceAll(line, item.URL, hideLinks(item.URL))
	}
	return line
}

// proxyProviderStatus is what the running core knows about one provider.
type proxyProviderStatus struct {
	Name      string    `json:"name"`
	Loaded    bool      `json:"loaded"` // the running core has it
	Nodes     int       `json:"nodes"`
	Tested    int       `json:"tested"`
	Alive     int       `json:"alive"`
	BestDelay int       `json:"bestDelay,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	Used      int64     `json:"used,omitempty"`
	Total     int64     `json:"total,omitempty"`
	Expire    int64     `json:"expire,omitempty"`
}

type coreDelayHistory []struct {
	Delay int `json:"delay"`
}

type coreNode struct {
	Name    string           `json:"name"`
	History coreDelayHistory `json:"history"`
	Extra   map[string]struct {
		History coreDelayHistory `json:"history"`
	} `json:"extra"`
}

// delay returns the latest result of the node, 0 when it did not answer.
// Tests are kept per test URL; the plain history is empty for them.
func (n coreNode) delay() (delay int, tested bool) {
	histories := []coreDelayHistory{n.History}
	for _, extra := range n.Extra {
		histories = append(histories, extra.History)
	}
	for _, history := range histories {
		if len(history) == 0 {
			continue
		}
		tested = true
		if last := history[len(history)-1].Delay; last > 0 && (delay == 0 || last < delay) {
			delay = last
		}
	}
	return delay, tested
}

type coreProviders struct {
	Providers map[string]struct {
		Proxies          []coreNode `json:"proxies"`
		UpdatedAt        time.Time  `json:"updatedAt"`
		SubscriptionInfo *struct {
			Upload, Download, Total, Expire int64
		} `json:"subscriptionInfo"`
	} `json:"providers"`
}

func (c coreProviders) status(name string) proxyProviderStatus {
	result := proxyProviderStatus{Name: name}
	provider, exists := c.Providers[name]
	if !exists {
		return result
	}
	result.Loaded = true
	if isPlaceholder(provider.UpdatedAt) {
		return result
	}
	result.Nodes = len(provider.Proxies)
	if provider.UpdatedAt.Year() > 1970 {
		result.UpdatedAt = provider.UpdatedAt
	}
	for _, node := range provider.Proxies {
		best, tested := node.delay()
		if tested {
			result.Tested++
		}
		if best > 0 {
			result.Alive++
			if result.BestDelay == 0 || best < result.BestDelay {
				result.BestDelay = best
			}
		}
	}
	if info := provider.SubscriptionInfo; info != nil {
		result.Used, result.Total, result.Expire = info.Upload+info.Download, info.Total, info.Expire
	}
	return result
}

func (m *CoreManager) providerCoreRequest(ctx context.Context, method, path string, target any) error {
	err := m.coreCall(ctx, method, path, nil, target)
	var failure *coreCallError
	if !errors.As(err, &failure) {
		return err
	}
	if failure.status == http.StatusNotFound {
		return fmt.Errorf("订阅源尚未应用到运行中的 Mihomo，请先保存并等待应用")
	}
	return fmt.Errorf("订阅源更新失败: %s", failure.message)
}

func (m *CoreManager) proxyProviderStatuses(ctx context.Context) ([]proxyProviderStatus, error) {
	m.mu.Lock()
	providers := slices.Clone(m.state.ProxyProviders)
	running := m.runningLocked()
	m.mu.Unlock()
	statuses := make([]proxyProviderStatus, 0, len(providers))
	var loaded coreProviders
	var err error
	if running && len(providers) > 0 {
		err = m.providerCoreRequest(ctx, http.MethodGet, "/providers/proxies", &loaded)
	}
	for _, item := range providers {
		statuses = append(statuses, loaded.status(item.Name))
	}
	return statuses, err
}

// handleMihomoProviders serves the state of the providers:
//
//	GET   list
//	POST  {name, action: "update" | "test"}, answers with the list
func (a *App) handleMihomoProviders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var input struct {
			Name   string `json:"name"`
			Action string `json:"action"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: "invalid provider request"})
			return
		}
		a.manager.mu.Lock()
		known := slices.ContainsFunc(a.manager.state.ProxyProviders, func(item MihomoProvider) bool { return item.Name == input.Name })
		a.manager.mu.Unlock()
		method, path := http.MethodPut, "/providers/proxies/"+url.PathEscape(input.Name)
		if input.Action == "test" {
			method, path = http.MethodGet, path+"/healthcheck"
		}
		if !known || input.Action != "test" && input.Action != "update" {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("订阅源不存在")})
			return
		}
		if err := a.manager.providerCoreRequest(ctx, method, path, nil); err != nil {
			writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(err.Error())})
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	statuses, err := a.manager.proxyProviderStatuses(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: statuses})
}
