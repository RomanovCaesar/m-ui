package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Which addresses the dashboard shows. Behind NAT (most cloud servers) no network
// interface has the public address, so an outside service is asked for it; a
// server with a public address of its own never asks.

const (
	publicIPURL     = "https://api4.ipify.org"
	publicIPKeep    = 6 * time.Hour
	publicIPRetry   = 10 * time.Minute
	publicIPTimeout = 10 * time.Second
)

// interfaceAddress is one address of a network interface that is up.
type interfaceAddress struct {
	name    string
	address netip.Addr
}

// virtualInterface reports bridges and tunnels that containers, virtual machines
// and VPNs create: their addresses mean nothing to a visitor.
func virtualInterface(name string) bool {
	name = strings.ToLower(name)
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "vnet", "cni", "flannel", "cali", "podman", "lxc", "lxd", "kube", "tun", "tap", "vpn_", "ppp", "wg", "tailscale", "zt", "meta", "mihomo"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func listInterfaceAddresses() []interfaceAddress {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var result []interfaceAddress
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 || networkInterface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := networkInterface.Addrs()
		if err != nil {
			continue
		}
		for _, value := range addresses {
			if prefix, err := netip.ParsePrefix(value.String()); err == nil {
				result = append(result, interfaceAddress{networkInterface.Name, prefix.Addr().Unmap().WithZone("")})
			}
		}
	}
	return result
}

// shownAddresses picks what to show for one address family: the public
// addresses, else the private ones of real interfaces.
func shownAddresses(all []interfaceAddress, ipv4 bool) (addresses []string, private bool) {
	var public, internal []string
	seen := map[netip.Addr]bool{}
	for _, item := range all {
		address := item.address
		if address.Is4() != ipv4 || address.IsLoopback() || address.IsLinkLocalUnicast() || seen[address] {
			continue
		}
		seen[address] = true
		switch {
		case isPublicAddress(address) && !fakeIPPrefix.Contains(address):
			public = append(public, address.String())
		case !virtualInterface(item.name):
			internal = append(internal, address.String())
		}
	}
	if len(public) > 0 {
		return public, false
	}
	return internal, len(internal) > 0
}

// publicIPLookup remembers the address other servers see. It asks in the
// background, so a page never waits for it. A nil lookup never asks.
type publicIPLookup struct {
	fetch func(context.Context) (string, error)

	mu      sync.Mutex
	address string
	next    time.Time
	asking  bool
}

func newPublicIPLookup() *publicIPLookup {
	return &publicIPLookup{fetch: fetchPublicIPv4}
}

// get returns the last known address and refreshes it when it is due.
func (l *publicIPLookup) get(now time.Time) string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.asking && !now.Before(l.next) {
		l.asking = true
		go l.refresh()
	}
	return l.address
}

func (l *publicIPLookup) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), publicIPTimeout)
	defer cancel()
	address, err := l.fetch(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asking = false
	if err != nil {
		// Keep the last answer: a service that is down does not change the address.
		l.next = time.Now().Add(publicIPRetry)
		return
	}
	l.address, l.next = address, time.Now().Add(publicIPKeep)
}

func fetchPublicIPv4(ctx context.Context) (string, error) {
	dialer := &net.Dialer{Timeout: publicIPTimeout}
	client := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp4", address)
		},
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, publicIPURL, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 64))
	if err != nil {
		return "", err
	}
	return parsePublicIPv4(response.StatusCode, string(data))
}

func parsePublicIPv4(status int, body string) (string, error) {
	address, err := netip.ParseAddr(strings.TrimSpace(body))
	if status != http.StatusOK || err != nil || !address.Is4() || !isPublicIPv4(address.String()) {
		return "", errors.New("no public IPv4 address in the answer")
	}
	return address.String(), nil
}

// fillAddresses sets the addresses of the dashboard.
func (stats *SystemStats) fillAddresses(all []interfaceAddress, lookup *publicIPLookup, now time.Time) {
	stats.IPv4, stats.IPv4Private = shownAddresses(all, true)
	stats.IPv6, stats.IPv6Private = shownAddresses(all, false)
	if stats.IPv4Private {
		if address := lookup.get(now); address != "" {
			stats.IPv4, stats.IPv4Private = []string{address}, false
		}
	}
}
