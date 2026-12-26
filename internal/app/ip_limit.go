package app

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Limiting how many addresses may use a client at the same time.
//
// The first addresses to connect hold the client's slots. An address gives its
// slot up when it has had no active connection for ipSlotRelease. While all slots
// are taken, connections from anywhere else are closed; once that happens a rule
// also keeps new ones out, until a slot is free. The rule is only added after
// somebody was turned away, so ordinary use never reloads the core.

const (
	ipSlotRelease = 2 * time.Minute
	// A connection without traffic for this long does not hold a slot: a phone
	// that changed networks leaves its old connections behind.
	ipConnectionIdle = 10 * time.Minute
	ipLimitMax       = 1000
	ipRulesInterval  = 5 * time.Second
)

type ipHolder struct {
	prefix netip.Prefix
	last   time.Time
}

type ipSlots struct {
	holders    []ipHolder // in the order they came
	restricted bool       // somebody was turned away and all slots are still taken
}

func (s *ipSlots) holds(prefix netip.Prefix) bool {
	return slices.ContainsFunc(s.holders, func(holder ipHolder) bool { return holder.prefix == prefix })
}

// ipLimitPrefix is what counts as one address: an IPv4 address, or the /64 an
// IPv6 host picks its changing addresses from.
func ipLimitPrefix(value string) (netip.Prefix, bool) {
	address, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return netip.Prefix{}, false
	}
	address = address.Unmap().WithZone("")
	bits := 32
	if address.Is6() {
		bits = 64
	}
	prefix, err := address.Prefix(bits)
	return prefix, err == nil
}

// parseTrustedAddresses reads addresses and networks that no limit counts.
func parseTrustedAddresses(value string) ([]netip.Prefix, error) {
	result := []netip.Prefix{}
	for _, field := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		if prefix, err := netip.ParsePrefix(field); err == nil {
			result = append(result, prefix.Masked())
			continue
		}
		address, err := netip.ParseAddr(field)
		if err != nil {
			return nil, fmt.Errorf("信任地址无效: %s", field)
		}
		address = address.Unmap().WithZone("")
		result = append(result, netip.PrefixFrom(address, address.BitLen()))
	}
	return result, nil
}

// unlimitedAddresses are the trusted ones and this machine itself.
func unlimitedAddresses(settings Settings) []netip.Prefix {
	trusted, _ := parseTrustedAddresses(settings.IPLimitTrusted)
	return append(trusted, netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128"))
}

func addressIn(value string, prefixes []netip.Prefix) bool {
	address, err := netip.ParseAddr(value)
	return err == nil && slices.ContainsFunc(prefixes, func(prefix netip.Prefix) bool { return prefix.Contains(address.Unmap().WithZone("")) })
}

type seenAddress struct {
	prefix netip.Prefix
	start  string
}

// connectionClient finds the client a connection belongs to.
func connectionClient(state *State, inboundName, user string) (*Inbound, *Client) {
	for index := range state.Inbounds {
		inbound := &state.Inbounds[index]
		if inbound.Name != inboundName {
			continue
		}
		if user == "" {
			if len(inbound.Clients) == 1 && soleClientOwnsTraffic(*inbound) {
				return inbound, &inbound.Clients[0]
			}
			return inbound, nil
		}
		for clientIndex := range inbound.Clients {
			if clientMatchesUser(inbound.Clients[clientIndex], user) {
				return inbound, &inbound.Clients[clientIndex]
			}
		}
		return inbound, nil
	}
	return nil, nil
}

// trackClientIPs assigns the slots of limited clients from a sample of the open
// connections. It runs after applyTrafficSnapshot recorded the same sample.
func (m *CoreManager) trackClientIPs(snapshot any, now time.Time) {
	m.mu.Lock()
	limits := map[string]int{}
	names := map[string]string{}
	for _, inbound := range m.state.Inbounds {
		for _, client := range inbound.Clients {
			if client.LimitIP > 0 && client.Enabled && inbound.Enabled {
				key := inbound.ID + ":" + client.ID
				limits[key], names[key] = client.LimitIP, inbound.Name+"/"+client.Name
			}
		}
	}
	changed := false
	for key, slots := range m.ipSlots {
		if limits[key] == 0 {
			changed = changed || slots.restricted
			delete(m.ipSlots, key)
		}
	}
	if len(limits) > 0 {
		if m.ipSlots == nil {
			m.ipSlots = map[string]*ipSlots{}
		}
		seen := m.activeAddressesLocked(snapshot, limits, now)
		for key, limit := range limits {
			slots := m.ipSlots[key]
			if slots == nil {
				if len(seen[key]) == 0 {
					continue
				}
				slots = &ipSlots{}
				m.ipSlots[key] = slots
			}
			before := slots.restricted
			holders := slices.Clone(slots.holders)
			turnedAway := slots.update(seen[key], limit, now)
			changed = changed || slots.restricted != before || slots.restricted && !slices.EqualFunc(holders, slots.holders, func(a, b ipHolder) bool { return a.prefix == b.prefix })
			if turnedAway && !before {
				m.addLogLocked(fmt.Sprintf("客户端 %s 的在线 IP 超过限制（%d），新 IP 暂时无法连接", names[key], limit))
				m.notify("abnormal", "ips", "client", names[key], "limit", strconv.Itoa(limit))
			}
			if len(slots.holders) == 0 {
				delete(m.ipSlots, key)
			}
		}
	}
	m.ipRulesDirty = m.ipRulesDirty || changed
	apply := m.ipRulesDirty && now.Sub(m.ipRulesApplied) >= ipRulesInterval
	if apply {
		m.ipRulesDirty, m.ipRulesApplied = false, now
	}
	m.mu.Unlock()
	if apply {
		m.scheduleApply(false)
	}
}

func (m *CoreManager) activeAddressesLocked(snapshot any, limits map[string]int, now time.Time) map[string][]seenAddress {
	unlimited := unlimitedAddresses(m.state.Settings)
	seen := map[string][]seenAddress{}
	root, _ := snapshot.(map[string]any)
	connections, _ := root["connections"].([]any)
	for _, value := range connections {
		connection, _ := value.(map[string]any)
		metadata, _ := connection["metadata"].(map[string]any)
		source := stringValue(metadata["sourceIP"])
		prefix, ok := ipLimitPrefix(source)
		if !ok || addressIn(source, unlimited) {
			continue
		}
		if sample, ok := m.connectionStats[stringValue(connection["id"])]; ok && now.Sub(sample.Active) > ipConnectionIdle {
			continue
		}
		inbound, client := connectionClient(&m.state, stringValue(metadata["inboundName"]), stringValue(metadata["inboundUser"]))
		if client == nil {
			continue
		}
		key := inbound.ID + ":" + client.ID
		if limits[key] == 0 {
			continue
		}
		start := stringValue(connection["start"])
		if index := slices.IndexFunc(seen[key], func(item seenAddress) bool { return item.prefix == prefix }); index < 0 {
			seen[key] = append(seen[key], seenAddress{prefix, start})
		} else if start < seen[key][index].start {
			seen[key][index].start = start
		}
	}
	for _, addresses := range seen {
		slices.SortStableFunc(addresses, func(a, b seenAddress) int { return cmp.Compare(a.start, b.start) })
	}
	return seen
}

// update moves the slots on and reports whether an address found none.
func (s *ipSlots) update(seen []seenAddress, limit int, now time.Time) bool {
	for _, address := range seen {
		for index := range s.holders {
			if s.holders[index].prefix == address.prefix {
				s.holders[index].last = now
			}
		}
	}
	s.holders = slices.DeleteFunc(s.holders, func(holder ipHolder) bool { return now.Sub(holder.last) >= ipSlotRelease })
	turnedAway := false
	if len(s.holders) > limit { // the limit was lowered
		s.holders = s.holders[:limit]
		turnedAway = true
	}
	for _, address := range seen {
		if s.holds(address.prefix) {
			continue
		}
		if len(s.holders) < limit {
			s.holders = append(s.holders, ipHolder{address.prefix, now})
		} else {
			turnedAway = true
		}
	}
	s.restricted = len(s.holders) >= limit && (s.restricted || turnedAway)
	return turnedAway
}

// ipLimitRulesLocked refuses everyone but the holders of the slots.
func (m *CoreManager) ipLimitRulesLocked(listeners map[string]bool) []string {
	rules := []string{}
	unlimited := unlimitedAddresses(m.state.Settings)
	for _, inbound := range m.state.Inbounds {
		if !listeners[inbound.Name] {
			continue
		}
		for _, client := range inbound.Clients {
			slots := m.ipSlots[inbound.ID+":"+client.ID]
			if slots == nil || !slots.restricted {
				continue
			}
			parts := []string{"(IN-NAME," + inbound.Name + ")"}
			if !soleClientOwnsTraffic(inbound) {
				user := clientUserName(inbound, client)
				if !ruleSafe(user) {
					continue // closeShutOut still closes their connections
				}
				parts = append(parts, "(IN-USER,"+user+")")
			}
			allowed := slices.Clone(unlimited)
			for _, holder := range slots.holders {
				allowed = append(allowed, holder.prefix)
			}
			for _, prefix := range allowed {
				parts = append(parts, "(NOT,((SRC-IP-CIDR,"+prefix.String()+")))")
			}
			rules = append(rules, "AND,("+strings.Join(parts, ",")+"),REJECT")
		}
	}
	return rules
}

func validateIPLimit(limit int) error {
	if limit < 0 || limit > ipLimitMax {
		return fmt.Errorf("IP 数限制必须在 0-%d 之间", ipLimitMax)
	}
	return nil
}

// ipRefusedLocked reports a connection of a limited client from an address that
// holds none of its slots.
func (m *CoreManager) ipRefusedLocked(connection map[string]any, unlimited []netip.Prefix) bool {
	if len(m.ipSlots) == 0 {
		return false
	}
	metadata, _ := connection["metadata"].(map[string]any)
	inbound, client := connectionClient(&m.state, stringValue(metadata["inboundName"]), stringValue(metadata["inboundUser"]))
	if client == nil || client.LimitIP <= 0 {
		return false
	}
	slots := m.ipSlots[inbound.ID+":"+client.ID]
	source := stringValue(metadata["sourceIP"])
	prefix, ok := ipLimitPrefix(source)
	return ok && slots != nil && len(slots.holders) >= client.LimitIP && !slots.holds(prefix) && !addressIn(source, unlimited)
}
