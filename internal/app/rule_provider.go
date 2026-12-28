package app

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Rule sets (Mihomo's rule-providers): lists of domains or addresses that a
// RULE-SET routing rule refers to. Mihomo updates them on schedule; the panel
// downloads a new one first, so that a link that does not work or does not hold
// what it should is refused when it is saved.

const (
	ruleSetDefaultHours = 24
	ruleSetMaxCount     = 100
	ruleSetSizeLimit    = 20 << 20
	ruleSetCacheDir     = "rulesets"
	ruleSetCachePrefix  = "mui-"
	ruleSetFetchTimeout = 25 * time.Second
)

var (
	ruleSetBehaviors  = []string{"domain", "ipcidr", "classical"}
	ruleSetFormats    = []string{"yaml", "text", "mrs"}
	classicalRuleLine = regexp.MustCompile(`^\s*(?:DOMAIN|GEOSITE|IP-|GEOIP|SRC-|DST-|IN-|PROCESS-|UID|NETWORK|DSCP|AND|OR|NOT)[A-Z0-9-]*\s*,`)
)

type MihomoRuleSet struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Behavior    string `json:"behavior"` // domain, ipcidr or classical
	Format      string `json:"format"`   // yaml, text or mrs
	UpdateHours int    `json:"updateHours"`
	// Proxy is the outbound that downloads the link.
	Proxy string `json:"proxy,omitempty"`
}

// normalizeMihomoRuleSets checks the rule sets together with the outbounds they
// are downloaded through and the rules that use them.
func normalizeMihomoRuleSets(input []MihomoRuleSet, outbounds []MihomoOutbound, rules []MihomoRoutingRule) ([]MihomoRuleSet, error) {
	sets := append([]MihomoRuleSet(nil), input...)
	if len(sets) > ruleSetMaxCount {
		return nil, fmt.Errorf("规则集数量超过上限")
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for index := range sets {
		item := &sets[index]
		item.Name = strings.TrimSpace(item.Name)
		item.Proxy = valueOr(strings.TrimSpace(item.Proxy), "DIRECT")
		if item.Name == "" || len(item.Name) > 128 || strings.ContainsAny(item.Name, ",()/\r\n") {
			return nil, fmt.Errorf("规则集名称不能为空、包含逗号/括号/斜杠/换行或超过 128 个字符")
		}
		fail := func(message string) error { return fmt.Errorf("规则集 %s: %w", item.Name, errors.New(message)) }
		if seen[item.Name] {
			return nil, fail("名称与其他规则集重复")
		}
		seen[item.Name] = true
		link, err := cleanSubTemplateURL(item.URL)
		if err != nil {
			return nil, fail(err.Error())
		}
		if link == "" {
			return nil, fail("请填写规则集链接")
		}
		item.URL = subTemplateRawURL(link)
		if !containsString(ruleSetBehaviors, item.Behavior) || !containsString(ruleSetFormats, item.Format) {
			return nil, fail("类型或格式无效")
		}
		if item.Format == "mrs" && item.Behavior == "classical" {
			return nil, fail("mrs 格式只支持域名和 IP 类型")
		}
		if item.UpdateHours == 0 {
			item.UpdateHours = ruleSetDefaultHours
		}
		if item.UpdateHours < 1 || item.UpdateHours > proxyProviderMaxHours {
			return nil, fail("更新间隔必须是 1 到 720 小时")
		}
		if item.ID == "" {
			if err := randomToken(&item.ID); err != nil {
				return nil, err
			}
			item.ID = item.ID[:12]
		}
		if !providerIDPattern.MatchString(item.ID) || ids[item.ID] {
			return nil, fail("规则集 ID 无效")
		}
		ids[item.ID] = true
		if item.Proxy != "DIRECT" && !slices.ContainsFunc(outbounds, func(outbound MihomoOutbound) bool { return outbound.Name == item.Proxy }) {
			return nil, fail("拉取所用的出站不存在")
		}
	}
	for index, rule := range rules {
		for _, name := range ruleSetReferences(rule) {
			if !seen[name] {
				return nil, fmt.Errorf("Routing Rule #%d 引用了不存在的规则集 %q", index+1, name)
			}
		}
	}
	return sets, nil
}

// ruleSetReferences lists the rule sets a rule uses, also inside AND, OR and NOT.
func ruleSetReferences(rule MihomoRoutingRule) []string {
	if rule.Type == "RULE-SET" {
		return []string{rule.Payload}
	}
	if !containsString([]string{"AND", "OR", "NOT"}, rule.Type) {
		return nil
	}
	items, err := splitMihomoLogicalPayload(rule.Payload)
	if err != nil {
		return nil
	}
	var names []string
	for _, item := range items {
		kind, payload, _ := strings.Cut(item, ",")
		kind = strings.ToUpper(strings.TrimSpace(kind))
		if kind == "RULE-SET" {
			payload, _, _ = strings.Cut(payload, ",") // no-resolve may follow
		}
		names = append(names, ruleSetReferences(MihomoRoutingRule{Type: kind, Payload: strings.TrimSpace(payload)})...)
	}
	return names
}

// cachePath changes with everything that changes the meaning of the file.
func (s MihomoRuleSet) cachePath() string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(s.Behavior + "\n" + s.URL))
	return fmt.Sprintf("./%s/%s%s-%08x.%s", ruleSetCacheDir, ruleSetCachePrefix, s.ID, hash.Sum32(), s.Format)
}

func mihomoRuleSetConfig(sets []MihomoRuleSet, basics MihomoBasics) map[string]any {
	result := map[string]any{}
	for _, item := range sets {
		proxy := item.Proxy
		if proxy == "DIRECT" && basics.DirectIPVersion != "dual" {
			proxy = basicsDirectName
		}
		result[item.Name] = map[string]any{
			"type": "http", "url": item.URL, "path": item.cachePath(), "interval": item.UpdateHours * 3600,
			"behavior": item.Behavior, "format": item.Format, "proxy": proxy, "size-limit": ruleSetSizeLimit,
		}
	}
	return result
}

// checkRuleSet reports how many usable rules a yaml or text file holds.
func checkRuleSet(content []byte, behavior, format string) (int, error) {
	var lines []string
	if format == "yaml" {
		var file struct {
			Payload []string `yaml:"payload"`
			Rules   []string `yaml:"rules"`
		}
		if err := yaml.Unmarshal(content, &file); err != nil {
			return 0, fmt.Errorf("内容不是有效的规则集，请检查链接和格式")
		}
		lines = append(file.Payload, file.Rules...)
	} else {
		lines = strings.Split(string(content), "\n")
	}
	count := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || strings.HasPrefix(line, "//") {
			continue
		}
		switch behavior {
		case "domain":
			if !strings.ContainsAny(line, ", /<>\t:") {
				count++
			}
		case "ipcidr":
			if _, err := netip.ParsePrefix(line); err == nil {
				count++
			} else if _, err := netip.ParseAddr(line); err == nil {
				count++
			}
		default:
			if classicalRuleLine.MatchString(line) {
				count++
			}
		}
	}
	if count == 0 {
		return 0, fmt.Errorf("内容里没有符合所选类型的规则，请检查链接、类型和格式")
	}
	return count, nil
}

// fetchRuleSet downloads a rule set into its cache file, where Mihomo finds it.
func (m *CoreManager) fetchRuleSet(ctx context.Context, client *http.Client, item MihomoRuleSet) error {
	content, err := fetchLink(ctx, client, item.URL, ruleSetSizeLimit)
	if err != nil {
		return err
	}
	path := filepath.Join(m.dataDir, filepath.FromSlash(item.cachePath()))
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if item.Format != "mrs" {
		if _, err = checkRuleSet(content, item.Behavior, item.Format); err != nil {
			return err
		}
		return writeFileDurable(path, content, 0600)
	}
	// mrs is a binary format of Mihomo's own; only the core can read it.
	draft := path + ".new"
	defer os.Remove(draft)
	defer os.Remove(draft + ".txt")
	if err = os.WriteFile(draft, content, 0600); err != nil {
		return err
	}
	m.mu.Lock()
	corePath := strings.TrimSpace(m.state.Settings.CorePath)
	m.mu.Unlock()
	if _, statErr := os.Stat(corePath); corePath != "" && statErr == nil {
		if err = exec.Command(corePath, "convert-ruleset", item.Behavior, "mrs", draft, draft+".txt").Run(); err != nil {
			return fmt.Errorf("内容里没有符合所选类型的规则，请检查链接、类型和格式")
		}
	}
	return writeFileDurable(path, content, 0600)
}

// fetchNewRuleSets downloads the rule sets that are new or point elsewhere. One
// that goes through an outbound is left to the core, which has that outbound.
func (m *CoreManager) fetchNewRuleSets(ctx context.Context, client *http.Client, sets []MihomoRuleSet) error {
	m.mu.Lock()
	known := map[string]bool{}
	for _, item := range m.state.RuleSets {
		known[item.cachePath()] = true
	}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, ruleSetFetchTimeout)
	defer cancel()
	failures := make([]error, len(sets))
	slots := make(chan struct{}, 6)
	var wait sync.WaitGroup
	for index, item := range sets {
		if known[item.cachePath()] || item.Proxy != "DIRECT" {
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := m.fetchRuleSet(ctx, client, item); err != nil {
				failures[index] = fmt.Errorf("规则集 %s: %w", item.Name, err)
			}
		}()
	}
	wait.Wait()
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	return nil
}

type ruleSetStatus struct {
	Name      string    `json:"name"`
	Loaded    bool      `json:"loaded"` // the running core has it
	Rules     int       `json:"rules"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

func (m *CoreManager) ruleSetStatuses(ctx context.Context) ([]ruleSetStatus, error) {
	m.mu.Lock()
	sets, running := slices.Clone(m.state.RuleSets), m.runningLocked()
	m.mu.Unlock()
	var loaded struct {
		Providers map[string]struct {
			RuleCount int       `json:"ruleCount"`
			UpdatedAt time.Time `json:"updatedAt"`
		} `json:"providers"`
	}
	var err error
	if running && len(sets) > 0 {
		err = m.ruleSetCoreRequest(ctx, http.MethodGet, "/providers/rules", &loaded)
	}
	statuses := make([]ruleSetStatus, 0, len(sets))
	for _, item := range sets {
		status := ruleSetStatus{Name: item.Name}
		if entry, ok := loaded.Providers[item.Name]; ok {
			status.Loaded = true
			if entry.UpdatedAt.Year() > 1970 && !isPlaceholder(entry.UpdatedAt) {
				status.Rules, status.UpdatedAt = entry.RuleCount, entry.UpdatedAt
			}
		}
		statuses = append(statuses, status)
	}
	return statuses, err
}

func (m *CoreManager) ruleSetCoreRequest(ctx context.Context, method, path string, target any) error {
	err := m.coreCall(ctx, method, path, nil, target)
	var failure *coreCallError
	if !errors.As(err, &failure) {
		return err
	}
	if failure.status == http.StatusNotFound {
		return fmt.Errorf("规则集尚未应用到运行中的 Mihomo，请先保存并等待应用")
	}
	return fmt.Errorf("规则集更新失败: %s", hideLinks(failure.message))
}

// handleMihomoRuleSets serves the state of the rule sets:
//
//	GET   list
//	POST  {name} updates one, answers with the list
func (a *App) handleMihomoRuleSets(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var input struct {
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求无效")})
			return
		}
		a.manager.mu.Lock()
		known := slices.ContainsFunc(a.manager.state.RuleSets, func(item MihomoRuleSet) bool { return item.Name == input.Name })
		a.manager.mu.Unlock()
		if !known {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("规则集不存在")})
			return
		}
		if err := a.manager.ruleSetCoreRequest(ctx, http.MethodPut, "/providers/rules/"+url.PathEscape(input.Name), nil); err != nil {
			writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(err.Error())})
			return
		}
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	statuses, err := a.manager.ruleSetStatuses(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(err.Error())})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: statuses})
}

// removeStaleRuleSets deletes the files of removed rule sets and old links. It
// runs before the core starts, so nothing is writing them.
func removeStaleRuleSets(dataDir string, sets []MihomoRuleSet) {
	keep := map[string]bool{}
	for _, item := range sets {
		keep[filepath.Base(item.cachePath())] = true
	}
	files, _ := filepath.Glob(filepath.Join(dataDir, ruleSetCacheDir, ruleSetCachePrefix+"*"))
	for _, file := range files {
		if !keep[filepath.Base(file)] {
			if err := os.Remove(file); err != nil {
				log.Printf("remove old rule set %s: %v", filepath.Base(file), err)
			}
		}
	}
}
