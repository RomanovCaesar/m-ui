package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The DNS that Mihomo itself resolves names with, and the sniffer. Both are off
// by default: Mihomo then uses the DNS of the system and matches rules against
// what the client sent.

const maxDNSServers = 8

// normalizeDNSServer accepts an address, or a udp, tcp, tls, https or quic link.
func normalizeDNSServer(value string) (server string, needsBootstrap bool, err error) {
	invalid := fmt.Errorf("DNS 服务器 %q 无效，请填 IP、tls://、https:// 或 quic:// 地址", value)
	if value == "system" {
		return value, false, nil
	}
	if !strings.Contains(value, "://") {
		if _, err := netip.ParseAddr(value); err == nil {
			return value, false, nil
		}
		if _, err := netip.ParseAddrPort(value); err == nil {
			return value, false, nil
		}
		return "", false, invalid
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || !containsString([]string{"udp", "tcp", "tls", "https", "quic"}, parsed.Scheme) {
		return "", false, invalid
	}
	if parsed.Scheme != "https" && (strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "") {
		return "", false, invalid
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
			return "", false, invalid
		}
	}
	if net.ParseIP(parsed.Hostname()) != nil {
		return value, false, nil
	}
	if validatePanelDomain(parsed.Hostname()) != nil {
		return "", false, invalid
	}
	return value, true, nil
}

func normalizeDNSList(input []string, bootstrap bool) (result []string, needsBootstrap bool, err error) {
	result = []string{}
	for _, value := range input {
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		server, named, err := normalizeDNSServer(value)
		if err != nil {
			return nil, false, err
		}
		if bootstrap && (named || server == "system") {
			return nil, false, fmt.Errorf("引导 DNS %q 必须直接用 IP 地址", value)
		}
		needsBootstrap = needsBootstrap || named
		if !slices.Contains(result, server) {
			result = append(result, server)
		}
	}
	if len(result) > maxDNSServers {
		return nil, false, fmt.Errorf("DNS 服务器最多 %d 个", maxDNSServers)
	}
	return result, needsBootstrap, nil
}

// normalizeDNSPolicies checks entries such as "example.com=1.1.1.1" and
// "geosite:cn=https://dns.alidns.com/dns-query".
func normalizeDNSPolicies(input []string) ([]string, bool, error) {
	if len(input) > 200 {
		return nil, false, fmt.Errorf("最多支持 200 项")
	}
	result, needsBootstrap := []string{}, false
	for _, value := range input {
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		match, server, ok := strings.Cut(value, "=")
		if !ok {
			return nil, false, fmt.Errorf("%q 应写成“域名=DNS 服务器”", value)
		}
		matches, err := normalizeBasicsList([]string{match}, false)
		if err != nil {
			return nil, false, err
		}
		if len(matches) == 0 || strings.Contains(matches[0], ":") && !strings.HasPrefix(matches[0], "geosite:") {
			return nil, false, fmt.Errorf("%q 应写成“域名=DNS 服务器”", value)
		}
		server, named, err := normalizeDNSServer(strings.TrimSpace(server))
		if err != nil {
			return nil, false, err
		}
		needsBootstrap = needsBootstrap || named
		if value = matches[0] + "=" + server; !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result, needsBootstrap, nil
}

func normalizeMihomoDNS(basics *MihomoBasics) error {
	var named, policyNamed bool
	var err error
	if basics.DNSServers, named, err = normalizeDNSList(basics.DNSServers, false); err != nil {
		return err
	}
	if basics.DNSBootstrap, _, err = normalizeDNSList(basics.DNSBootstrap, true); err != nil {
		return err
	}
	if basics.DNSPolicies, policyNamed, err = normalizeDNSPolicies(basics.DNSPolicies); err != nil {
		return err
	}
	if basics.SniffSkipDomains, err = normalizeBasicsList(basics.SniffSkipDomains, false); err != nil {
		return fmt.Errorf("嗅探跳过的域名: %w", err)
	}
	for _, value := range basics.SniffSkipDomains {
		if strings.HasPrefix(value, "keyword:") {
			return fmt.Errorf("嗅探跳过的域名: %w", errors.New("不支持 keyword"))
		}
	}
	if basics.DNSEnabled && len(basics.DNSServers) == 0 {
		return fmt.Errorf("启用自定义 DNS 时至少要填一个 DNS 服务器")
	}
	if basics.DNSEnabled && (named || policyNamed) && len(basics.DNSBootstrap) == 0 {
		return fmt.Errorf("DNS 服务器用了域名，请填写引导 DNS（IP 地址）来解析它")
	}
	return nil
}

// mihomoDNSConfig is nil when Mihomo should use the system's DNS. Nothing listens
// and no fake addresses are handed out: this only serves the core itself.
func mihomoDNSConfig(basics MihomoBasics) map[string]any {
	if !basics.DNSEnabled {
		return nil
	}
	config := map[string]any{"enable": true, "ipv6": basics.IPv6, "enhanced-mode": "redir-host", "nameserver": basics.DNSServers}
	if len(basics.DNSBootstrap) > 0 {
		config["default-nameserver"] = basics.DNSBootstrap
	}
	policy := map[string]any{}
	for _, value := range basics.DNSPolicies {
		match, server, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(match, "geosite:") {
			match = "+." + match
		}
		servers, _ := policy[match].([]string)
		policy[match] = append(servers, server)
	}
	if len(policy) > 0 {
		// Mihomo asks in the order of the file. Keys are written sorted, so
		// domains ("+.") come before geosite lists.
		config["nameserver-policy"] = maps.Clone(policy)
	}
	return config
}

// mihomoSnifferConfig reads the domain from HTTP, TLS and QUIC when the client
// sent only an address. The connection still goes to that address.
func mihomoSnifferConfig(basics MihomoBasics) map[string]any {
	if !basics.SniffEnabled {
		return nil
	}
	config := map[string]any{
		"enable": true, "parse-pure-ip": true, "force-dns-mapping": false, "override-destination": false,
		"sniff": map[string]any{
			"HTTP": map[string]any{"ports": []string{"80", "8080-8880"}},
			"TLS":  map[string]any{"ports": []string{"443", "8443"}},
			"QUIC": map[string]any{"ports": []string{"443", "8443"}},
		},
	}
	skip := []string{}
	for _, value := range basics.SniffSkipDomains {
		prefix, payload, _ := strings.Cut(value, ":")
		switch prefix {
		case "geosite":
			skip = append(skip, value)
		case "full":
			skip = append(skip, payload)
		case "domain":
			skip = append(skip, "+."+payload)
		default:
			skip = append(skip, "+."+value)
		}
	}
	if len(skip) > 0 {
		config["skip-domain"] = skip
	}
	return config
}

// handleMihomoDNSTest resolves a name with the running core: POST {name}.
func (a *App) handleMihomoDNSTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &input); err != nil || validatePanelDomain(strings.TrimSpace(input.Name)) != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请输入有效的域名")})
		return
	}
	a.manager.mu.Lock()
	running := a.manager.runningLocked()
	enabled := effectiveMihomoBasics(a.manager.state).DNSEnabled
	a.manager.mu.Unlock()
	if !running || !enabled {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请先保存并启动 Mihomo，再测试自定义 DNS")})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	var reply struct {
		Status int
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		}
	}
	started := time.Now()
	query := url.Values{"name": {strings.TrimSpace(input.Name)}, "type": {"A"}}
	if err := a.manager.coreCall(ctx, http.MethodGet, "/dns/query?"+query.Encode(), nil, &reply); err != nil {
		writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr(fmt.Sprintf("解析失败: %s", err))})
		return
	}
	addresses := []string{}
	for _, answer := range reply.Answer {
		if answer.Type == 1 {
			addresses = append(addresses, answer.Data)
		}
	}
	if len(addresses) == 0 {
		writeJSON(w, http.StatusBadGateway, apiResponse{Message: a.tr("DNS 没有返回 IPv4 地址")})
		return
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: map[string]any{"addresses": addresses, "milliseconds": time.Since(started).Milliseconds()}})
}
