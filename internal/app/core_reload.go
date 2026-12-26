package app

import (
	"fmt"
	"maps"
	"net"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What a hot reload has to do, and what it cannot do.
//
// A client or inbound that reached a limit stays in its listener and is refused
// by a rule in front of all others: that needs no listener change, so nobody else
// notices, and it also stops sessions that outlive a listener (gRPC, AnyTLS and
// anything multiplexed keep opening streams on an old session). Where rules do
// not run, it is left out of the listener instead.

// coreConfig is a compiled config.yaml.
type coreConfig struct {
	root      map[string]any
	rules     []string // refusals, in front of the operator's rules
	inbounds  []Inbound
	data      []byte
	listeners map[string]map[string]any // plain JSON values, by name
}

// finish puts extra refusals in front and renders the YAML.
func (c *coreConfig) finish(extra []string) error {
	rules, _ := c.root["rules"].([]string)
	root := maps.Clone(c.root)
	root["rules"] = slices.Concat(extra, c.rules, rules)
	data, err := marshalYAML(root)
	if err != nil {
		return err
	}
	c.data = appendManagedMetadata(data, c.inbounds)
	plain, err := toPlainJSON(map[string]any{"listeners": root["listeners"]})
	if err != nil {
		return err
	}
	c.listeners = map[string]map[string]any{}
	for _, value := range anySlice(plain["listeners"]) {
		if listener := mapValue(value); listener != nil {
			c.listeners[stringValue(listener["name"])] = listener
		}
	}
	return nil
}

func anySlice(value any) []any {
	list, _ := value.([]any)
	return list
}

// limitReached reports a client that is enabled but used up or expired.
func limitReached(client Client, now int64) bool {
	return client.Enabled && clientDepleted(client, now)
}

func inboundLimitReached(inbound Inbound, now int64) bool {
	return inbound.Enabled && inboundDepleted(inbound, now)
}

// clientUserName is the name the core reports for a client's connections.
func clientUserName(inbound Inbound, client Client) string {
	if inbound.Type == "tuic" && client.UUID != "" {
		return strings.ToLower(client.UUID)
	}
	return valueOr(client.Username, client.Name)
}

// ruleSafe reports whether a name can stand in a rule payload.
func ruleSafe(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && !strings.ContainsAny(name, ",/()\r\n")
}

func refuseInboundRule(inbound string) string { return "IN-NAME," + inbound + ",REJECT" }

func refuseUserRule(inbound, user string) string {
	return fmt.Sprintf("AND,((IN-NAME,%s),(IN-USER,%s)),REJECT", inbound, user)
}

// refusableByRule reports whether the connections of a listener go through the
// rules at all.
func refusableByRule(mode string, listener map[string]any) bool {
	return strings.EqualFold(valueOr(mode, "rule"), "rule") && inboundString(listener["proxy"]) == "" && inboundString(listener["rule"]) == "" &&
		inboundString(listener["type"]) != "hysteria2-realm" && ruleSafe(inboundString(listener["name"]))
}

// renderInbound renders one listener together with the rules that refuse those
// who reached a limit. A nil listener means the inbound is left out.
func renderInbound(inbound Inbound, mode string, now int64) (map[string]any, []string, error) {
	if !inbound.Enabled {
		return nil, nil, nil
	}
	kept := inbound
	kept.Total, kept.ExpiryTime = 0, 0
	kept.Clients = slices.Clone(inbound.Clients)
	users := map[string]int{}
	for index := range kept.Clients {
		client := &kept.Clients[index]
		if client.Enabled {
			users[clientUserName(inbound, *client)]++
		}
		client.Total, client.ExpiryTime = 0, 0
	}
	rules := []string{}
	if inboundLimitReached(inbound, now) {
		rules = append(rules, refuseInboundRule(inbound.Name))
	}
	refusable := true
	for _, client := range inbound.Clients {
		if !limitReached(client, now) {
			continue
		}
		user := clientUserName(inbound, client)
		if soleClientOwnsTraffic(inbound) {
			rules = append(rules, refuseInboundRule(inbound.Name))
		} else {
			refusable = refusable && ruleSafe(user) && users[user] == 1
			rules = append(rules, refuseUserRule(inbound.Name, user))
		}
	}
	if len(rules) > 0 {
		if refusable && !inboundLocksEveryoneOut(kept) {
			listener, err := inboundConfig(kept)
			if err != nil {
				return nil, nil, err
			}
			if refusableByRule(mode, listener) {
				return listener, rules, nil
			}
		}
		if inboundDepleted(inbound, now) {
			return nil, nil, nil
		}
	}
	if inboundLocksEveryoneOut(inbound) {
		return nil, nil, nil
	}
	listener, err := inboundConfig(inbound)
	return listener, nil, err
}

// appliedConfig describes what the running core was told since it started.
type appliedConfig struct {
	data        []byte
	api, secret string
	mode        string
	safePaths   map[string]bool
	listeners   map[string]map[string]any
	// admitted holds every listener and user the core has let in since it
	// started; their sessions may still be open.
	admitted map[string]*admittedInbound
	failed   []string // ports that could not be opened
}

type admittedInbound struct {
	port   string
	secret string            // credentials shared by the whole listener
	users  map[string]string // user name -> credentials
}

func describeListener(listener map[string]any) *admittedInbound {
	result := &admittedInbound{port: fmt.Sprint(listener["port"]), users: map[string]string{}}
	for _, key := range []string{"password", "psk", "key", "token"} {
		if value, ok := listener[key]; ok {
			result.secret += fmt.Sprintf("%s=%v;", key, value)
		}
	}
	switch users := listener["users"].(type) {
	case map[string]any:
		for name, secret := range users {
			result.users[strings.ToLower(name)] = fmt.Sprint(secret)
		}
	case []any:
		for _, value := range users {
			user := mapValue(value)
			name := valueOr(inboundString(user["username"]), valueOr(inboundString(user["alias"]), inboundString(user["name"])))
			result.users[strings.ToLower(name)] = fmt.Sprintf("%v|%v|%v", user["uuid"], user["password"], user["key"])
		}
	}
	return result
}

func newAppliedConfig(dataDir string, config *coreConfig) *appliedConfig {
	applied := &appliedConfig{admitted: map[string]*admittedInbound{}, safePaths: map[string]bool{}}
	for _, path := range coreSafePaths(dataDir, config.data) {
		applied.safePaths[path] = true
	}
	return applied.next(dataDir, config, nil)
}

// next is the state after a reload with config.
func (a *appliedConfig) next(dataDir string, config *coreConfig, failed []string) *appliedConfig {
	result := &appliedConfig{data: config.data, safePaths: a.safePaths, listeners: config.listeners, failed: failed, admitted: maps.Clone(a.admitted),
		api: inboundString(config.root["external-controller"]), secret: inboundString(config.root["secret"]), mode: inboundString(config.root["mode"])}
	for name, listener := range config.listeners {
		entry := describeListener(listener)
		if previous := a.admitted[name]; previous != nil {
			for user, secret := range previous.users {
				if _, ok := entry.users[user]; !ok {
					entry.users[user] = secret
				}
			}
		}
		result.admitted[name] = entry
	}
	return result
}

// reloadPlan says how to bring the core up to a new configuration.
type reloadPlan struct {
	unchanged bool
	restart   bool
	drops     []string // inbounds whose sessions end with the reload
	rules     []string // refusals for users and inbounds that are gone
}

// sessionsEndWithListener lists the types whose listener, when it is replaced,
// takes the sessions of all its clients with it: everything on QUIC or KCP, and
// the ones that own their TCP connections. Measured on v1.19.34 and v1.19.36
// (TestRealCoreHotReload).
func sessionsEndWithListener(listener map[string]any) bool {
	switch inboundString(listener["type"]) {
	case "hysteria2", "hysteria2-realm", "tuic", "mieru", "trusttunnel", "shadowquic", "naive":
		return true
	case "sudoku":
		return listener["users"] != nil && inboundString(listener["udp-mode"]) == "force"
	}
	for _, key := range []string{"kcp-tun", "mkcp-config", "mekya-config"} {
		if listener[key] != nil {
			return true
		}
	}
	return false
}

// sessionsClosedForSure is the subset verified against a real core. Only there
// may changed credentials go without a restart.
func sessionsClosedForSure(listener map[string]any) bool {
	return containsString([]string{"hysteria2", "tuic", "mieru", "trusttunnel"}, inboundString(listener["type"]))
}

func planReload(dataDir string, applied *appliedConfig, config *coreConfig) reloadPlan {
	plan := reloadPlan{}
	if inboundString(config.root["external-controller"]) != applied.api || inboundString(config.root["secret"]) != applied.secret {
		plan.restart = true
	}
	// SAFE_PATHS is part of the core's environment.
	for _, path := range coreSafePaths(dataDir, config.data) {
		if !applied.safePaths[path] {
			plan.restart = true
		}
	}
	mode := inboundString(config.root["mode"])
	ports := map[string]bool{}
	for _, listener := range config.listeners {
		ports[fmt.Sprint(listener["port"])] = true
	}
	for _, name := range slices.Sorted(maps.Keys(applied.admitted)) {
		admitted, listener, old := applied.admitted[name], config.listeners[name], applied.listeners[name]
		if listener == nil {
			if old != nil && sessionsEndWithListener(old) {
				plan.drops = append(plan.drops, name)
			}
			if old != nil && sessionsClosedForSure(old) {
				continue
			}
			// A renamed inbound: its open sessions would be refused forever.
			if ports[admitted.port] && old != nil || !ruleSafe(name) || !strings.EqualFold(valueOr(mode, "rule"), "rule") {
				plan.restart = true
				continue
			}
			plan.rules = append(plan.rules, refuseInboundRule(name))
			continue
		}
		changed := old == nil || !reflect.DeepEqual(old, listener)
		if changed && old != nil && sessionsEndWithListener(old) {
			plan.drops = append(plan.drops, name)
		}
		if changed && old != nil && sessionsClosedForSure(old) {
			continue
		}
		current := describeListener(listener)
		if current.secret != admitted.secret {
			plan.restart = true
			continue
		}
		secrets := map[string]bool{}
		for _, secret := range current.users {
			secrets[secret] = true
		}
		for _, user := range slices.Sorted(maps.Keys(admitted.users)) {
			secret := admitted.users[user]
			if now, ok := current.users[user]; ok {
				// An open session cannot be told from a new one by its name.
				plan.restart = plan.restart || now != secret
				continue
			}
			if secrets[secret] || !ruleSafe(user) || !refusableByRule(mode, listener) {
				plan.restart = true
				continue
			}
			plan.rules = append(plan.rules, refuseUserRule(name, user))
		}
	}
	return plan
}

// admission answers who may keep a connection.
type admission struct {
	applied *appliedConfig
	refused map[string]map[string]bool   // inbound -> users over a limit; "" means everyone
	current map[string]map[string]string // inbound -> users in its listener now
}

func currentAdmission(state State, applied *appliedConfig) admission {
	result := admission{applied: applied, refused: map[string]map[string]bool{}, current: map[string]map[string]string{}}
	for name, listener := range applied.listeners {
		result.current[name] = describeListener(listener).users
	}
	now := time.Now().UnixMilli()
	for _, inbound := range state.Inbounds {
		refused := map[string]bool{}
		if inboundLimitReached(inbound, now) {
			refused[""] = true
		}
		for _, client := range inbound.Clients {
			if !limitReached(client, now) {
				continue
			}
			if soleClientOwnsTraffic(inbound) {
				refused[""] = true
			} else {
				refused[strings.ToLower(clientUserName(inbound, client))] = true
			}
		}
		if len(refused) > 0 {
			result.refused[inbound.Name] = refused
		}
	}
	return result
}

func (a admission) allows(inbound, user string) bool {
	user = strings.ToLower(user)
	if refused := a.refused[inbound]; refused[""] || user != "" && refused[user] {
		return false
	}
	admitted := a.applied.admitted[inbound]
	if admitted == nil {
		return true // not one of ours
	}
	users, open := a.current[inbound]
	if !open {
		return false
	}
	if _, known := admitted.users[user]; !known || user == "" {
		return true
	}
	_, current := users[user]
	return current
}

// portsInUse lists the ports config opens anew that something else holds. The
// core only writes a log line when a listener fails.
func portsInUse(applied *appliedConfig, config *coreConfig) []string {
	held := map[string]bool{}
	for _, listener := range applied.listeners {
		for _, socket := range listenerSockets(listener) {
			held[socket] = true
		}
	}
	for _, port := range applied.failed {
		for socket := range held {
			if strings.HasSuffix(socket, ":"+port) {
				delete(held, socket)
			}
		}
	}
	var busy []string
	for _, name := range slices.Sorted(maps.Keys(config.listeners)) {
		listener := config.listeners[name]
		for _, socket := range listenerSockets(listener) {
			if held[socket] || socketFree(socket) {
				continue
			}
			port := socket[strings.LastIndexByte(socket, ':')+1:]
			// Our own core on another address of the same port.
			if !slices.ContainsFunc(slices.Collect(maps.Keys(held)), func(other string) bool {
				return strings.HasPrefix(other, socket[:3]) && strings.HasSuffix(other, ":"+port)
			}) && !slices.Contains(busy, port) {
				busy = append(busy, port)
			}
		}
	}
	return busy
}

// listenerSockets lists the sockets of a listener as "tcp|address:port". Only the
// socket a type cannot do without is listed.
func listenerSockets(listener map[string]any) []string {
	port, err := strconv.Atoi(fmt.Sprint(listener["port"]))
	if err != nil || port <= 0 {
		return nil
	}
	networks := []string{"tcp"}
	switch inboundString(listener["type"]) {
	case "hysteria2", "tuic", "shadowquic":
		networks = []string{"udp"}
	case "mieru":
		networks = []string{strings.ToLower(inboundString(listener["transport"]))}
	case "trusttunnel", "naive":
		networks = nil
		for _, value := range anySlice(listener["network"]) {
			networks = append(networks, inboundString(value))
		}
	case "sudoku":
		if inboundString(listener["udp-mode"]) == "force" {
			networks = []string{"udp"}
		}
	case "vmess":
		if listener["mkcp-config"] != nil {
			networks = []string{"udp"}
		}
	case "shadowsocks":
		if listener["kcp-tun"] != nil {
			networks = []string{"udp"}
		}
	}
	address := net.JoinHostPort(inboundString(listener["listen"]), strconv.Itoa(port))
	result := make([]string, 0, len(networks))
	for _, network := range networks {
		if network == "tcp" || network == "udp" {
			result = append(result, network+"|"+address)
		}
	}
	return result
}

func socketFree(socket string) bool {
	network, address, _ := strings.Cut(socket, "|")
	if network == "udp" {
		conn, err := net.ListenPacket(network, address)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}
