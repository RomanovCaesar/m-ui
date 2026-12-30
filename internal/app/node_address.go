package app

import (
	"fmt"
	"net/netip"
	"strings"
)

// The address clients connect to can differ from the one the panel is opened
// on: the panel may only be reachable over a VPN such as Tailscale while the
// inbounds are public, or an inbound may sit behind a relay or a NAT with
// another public port. These settings only change what subscriptions and share
// links say; the listeners themselves stay as they are.

// normalizeNodeAddress cleans an IP address or host name. IPv6 is stored
// without brackets; the share links add them.
func normalizeNodeAddress(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	invalid := fmt.Errorf("节点地址只能填 IP 或域名，不要带协议、端口或路径")
	host := value
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" {
			return "", invalid
		}
		return ip.String(), nil
	}
	if host != value || len(host) > 253 || validatePanelDomain(host) != nil {
		return "", invalid
	}
	// A last label of digits only is a mistyped IP address, never a domain.
	if last := host[strings.LastIndex(host, ".")+1:]; strings.Trim(last, "0123456789") == "" {
		return "", invalid
	}
	return host, nil
}

func normalizeInboundNodeAddress(inbound *Inbound) error {
	address, err := normalizeNodeAddress(inbound.NodeAddress)
	if err != nil {
		return err
	}
	if inbound.NodePort < 0 || inbound.NodePort > 65535 {
		return fmt.Errorf("节点端口必须在 1-65535 之间，留空则使用监听端口")
	}
	inbound.NodeAddress = address
	return nil
}

// withNodeAddress returns a local inbound with the panel's own node address
// filled in where the inbound has none. Call it on this panel's inbounds only:
// those of paired panels arrive with their panel's address already in place.
func withNodeAddress(inbound Inbound, settings Settings) Inbound {
	if inbound.NodeAddress == "" {
		inbound.NodeAddress = settings.NodeAddress
	}
	return inbound
}

// target returns the inbound and the host that clients are told to use.
// fallback is the host the subscription was requested on. Values from a paired
// panel or a restored backup were not checked by saveInbound, so invalid ones
// are ignored here.
func (c subscriptionClient) target(fallback string) (Inbound, string) {
	inbound, server := c.Inbound, valueOr(c.Server, fallback)
	if address, err := normalizeNodeAddress(inbound.NodeAddress); err == nil && address != "" {
		server = address
	}
	if inbound.NodePort > 0 && inbound.NodePort <= 65535 {
		inbound.Port = inbound.NodePort
	}
	return inbound, strings.Trim(server, "[]")
}

// urlHost puts an IPv6 address in brackets, as links need it.
func urlHost(server string) string {
	if strings.Contains(server, ":") && !strings.HasPrefix(server, "[") {
		return "[" + server + "]"
	}
	return server
}
