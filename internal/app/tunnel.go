package app

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
)

// The tunnel inbound forwards one port to a fixed address (Xray calls it tunnel
// or dokodemo-door). It has no clients: limits are those of the whole inbound.

type TunnelSettings struct {
	Target  string `json:"target,omitempty"`  // host:port
	Network string `json:"network,omitempty"` // tcp, udp or tcp,udp; empty means both
}

func tunnelNetworks(settings TunnelSettings) []string {
	networks := splitList(strings.ToLower(settings.Network))
	if len(networks) == 0 {
		return []string{"tcp", "udp"}
	}
	return networks
}

// clientlessInbound lists the types nobody signs in to.
func clientlessInbound(inboundType string) bool {
	return len(inboundCredentialKeys(inboundType)) == 0
}

func validateTunnel(inbound Inbound) error {
	if len(inbound.Clients) > 0 {
		return errClientlessInbound
	}
	host, portText, err := net.SplitHostPort(strings.TrimSpace(inbound.Tunnel.Target))
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || port < 1 || port > 65535 || host == "" || strings.ContainsAny(host, " \t\r\n/@") {
		return errors.New("转发目标必须是“地址:端口”，例如 example.com:443")
	}
	for _, network := range tunnelNetworks(inbound.Tunnel) {
		if !slices.Contains([]string{"tcp", "udp"}, network) {
			return fmt.Errorf("转发的网络类型无效: %s", network)
		}
	}
	// Forwarding a port to itself would open connections without end.
	ip := net.ParseIP(host)
	self := strings.EqualFold(host, "localhost") || ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) || host == strings.Trim(inbound.Listen, "[]")
	if port == inbound.Port && self {
		return errors.New("转发目标不能是这个入站自己")
	}
	return nil
}

var errClientlessInbound = errors.New("这种入站没有客户端")
