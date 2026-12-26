package app

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Naive (Mihomo v1.19.36): HTTP CONNECT with padding over HTTP/2 (tcp) or
// HTTP/3 (udp), the client imitating Chrome's network stack. UDP is always
// carried as UDP over TCP inside a CONNECT stream, whichever socket is used.

func naiveNetworks(settings TrustTunnelSettings) (tcp, udp bool, err error) {
	for _, network := range splitList(settings.Network) {
		switch strings.ToLower(network) {
		case "tcp":
			tcp = true
		case "udp":
			udp = true
		default:
			return false, false, fmt.Errorf("Naive Network 只支持 tcp 和 udp: %s", network)
		}
	}
	return tcp || !udp, udp, nil
}

func validateNaive(inbound Inbound) error {
	settings := inbound.Naive
	_, udp, err := naiveNetworks(settings)
	if err != nil {
		return err
	}
	if inbound.Certificate == "" || inbound.PrivateKey == "" {
		if udp {
			return fmt.Errorf("Naive 监听 udp（QUIC）时必须配置证书和私钥")
		}
		// Without TLS the credentials are readable on the wire, so only a
		// reverse proxy on the same machine may reach the listener.
		if ip := net.ParseIP(inbound.Listen); ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("Naive 入口必须配置证书和私钥；只有监听 127.0.0.1 并由本机反向代理提供 TLS 时才能省略")
		}
	}
	if err := validateQUICCongestion("Naive", settings.CongestionController, settings.BBRProfile, settings.CWND); err != nil {
		return err
	}
	if !udp && (strings.TrimSpace(settings.CongestionController) != "" || settings.CWND != 0 || strings.TrimSpace(settings.BBRProfile) != "") {
		return fmt.Errorf("Naive 的拥塞控制仅在监听 udp（QUIC）时生效")
	}
	if len(enabledClients(inbound)) == 0 {
		return fmt.Errorf("Naive 至少需要一个启用的客户端")
	}
	if err := validateNaiveClients(inbound.Clients); err != nil {
		return err
	}
	if inbound.Reality.Enabled || inbound.ShadowTLS.Enabled || inbound.RestTLS.Enabled || inbound.JLS.Enabled || inbound.TrojanSS.Enabled {
		return fmt.Errorf("Naive 不支持 Reality / ShadowTLS / RestTLS / JLS 等传输层伪装")
	}
	if inbound.Mux.Padding || inbound.Mux.BrutalEnabled {
		return fmt.Errorf("Naive 没有 mux-option 选项")
	}
	if inbound.AllowInsecure {
		return fmt.Errorf("Naive 没有 allow-insecure 选项，客户端始终校验证书")
	}
	return nil
}

// validateNaiveClients: Basic authentication splits at the first colon, and
// one bad name makes the listener refuse to start.
func validateNaiveClients(clients []Client) error {
	for _, client := range clients {
		name := valueOr(client.Username, client.Name)
		if strings.TrimSpace(name) == "" || strings.Contains(name, ":") {
			return fmt.Errorf("Naive 客户端的用户名不能为空，也不能包含冒号: %s", name)
		}
	}
	return nil
}

// naiveProtocol is what clients dial: HTTP/2 whenever it is served.
func naiveProtocol(inbound Inbound) string {
	if tcp, _, _ := naiveNetworks(inbound.Naive); tcp {
		return "https"
	}
	return "quic"
}

// naiveShared reports whether clients can reach the listener directly; without
// TLS only the reverse proxy in front of it can.
func naiveShared(inbound Inbound) bool {
	return inbound.Certificate != "" && inbound.PrivateKey != ""
}

func naiveShareURL(inbound Inbound, client Client, server, name string) string {
	link := fmt.Sprintf("naive+%s://%s:%s@%s:%d", naiveProtocol(inbound), url.QueryEscape(subscriptionUsername(client)), url.QueryEscape(client.Password), server, inbound.Port)
	if inbound.TLSServerName != "" {
		link += "?sni=" + url.QueryEscape(inbound.TLSServerName)
	}
	return link + "#" + name
}

func parseNaiveShareLink(link string) (map[string]any, bool, error) {
	parsed, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(strings.ToLower(link), "naive") {
		return nil, false, nil
	}
	protocol, ok := map[string]string{"naive": "https", "naive+https": "https", "naive+quic": "quic", "naive+http": "http"}[parsed.Scheme]
	if !ok {
		return nil, false, nil
	}
	port := 443
	if parsed.Port() != "" {
		port, err = strconv.Atoi(parsed.Port())
	}
	if err != nil || parsed.Hostname() == "" {
		return nil, true, fmt.Errorf("无法解析节点分享链接，请检查协议和格式")
	}
	mapping := map[string]any{"name": parsed.Fragment, "type": "naive", "server": parsed.Hostname(), "port": port, "protocol": protocol, "udp": true, "udp-over-tcp": true}
	if parsed.User != nil {
		mapping["username"] = parsed.User.Username()
		mapping["password"], _ = parsed.User.Password()
	}
	if sni := parsed.Query().Get("sni"); sni != "" {
		mapping["sni"] = sni
	}
	return mapping, true, nil
}

var coreUserAgent = regexp.MustCompile(`(?i)\b(?:clash\.meta|mihomo)/v?(\d+\.\d+\.\d+)`)

// clientCoreLacksNaive recognises a client that names an older core. Such a
// core rejects the whole profile over one Naive node, so the node is left out.
func clientCoreLacksNaive(userAgent string) bool {
	match := coreUserAgent.FindStringSubmatch(userAgent)
	return match != nil && coreVersionBefore(match[1], newProtocolsMinCore)
}
