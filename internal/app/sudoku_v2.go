package app

import (
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Sudoku v2.
//
// Mihomo v1.19.36 added a second Sudoku protocol to the same listener and
// outbound. The listener runs v2 once `users` is present: `key` is then the
// server's X25519 private key and every user is a credential,
// base64url(uid || public key), where uid is the first 8 bytes of
// SHA-256(user private key). The client holds its own private key and the
// server's public key, so the server never needs a client's secret.
//
// m-ui keeps the user's private key in Client.Password, because the
// subscription has to hand it out, and derives the credential. A listener
// imported from YAML only has the credentials: those are kept as they are and
// such a client gets no subscription node.

// newProtocolsMinCore is the first release with Naive and Sudoku v2. An older
// core rejects the whole configuration over `type: naive`, and ignores Sudoku
// `users`, turning the private key into a v1 shared key.
const newProtocolsMinCore = "v1.19.36"

const sudokuCredentialLength = 40

var sudokuUDPModes = []string{"on", "off", "force"}

func sudokuV2(inbound Inbound) bool {
	return inbound.Type == "sudoku" && inbound.Sudoku.Version == 2
}

// singleSecretInbound is singleSecretType for one inbound: Sudoku v2 has users.
func singleSecretInbound(inbound Inbound) bool {
	return singleSecretType(inbound.Type) && !sudokuV2(inbound)
}

func sudokuPrivateKey(encoded string) (*ecdh.PrivateKey, bool) {
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, false
	}
	key, err := ecdh.X25519().NewPrivateKey(data)
	return key, err == nil
}

// sudokuCredential returns the listener entry for a client's secret, which is
// a private key or, for imported clients, the credential itself.
func sudokuCredential(secret string) (string, bool) {
	secret = strings.TrimSpace(secret)
	if key, ok := sudokuPrivateKey(secret); ok {
		uid := sha256.Sum256(key.Bytes())
		return base64.RawURLEncoding.EncodeToString(append(uid[:8:8], key.PublicKey().Bytes()...)), true
	}
	data, err := base64.RawURLEncoding.DecodeString(secret)
	return secret, err == nil && len(data) == sudokuCredentialLength
}

// sudokuCredentialUID is the name Mihomo gives a user without an alias.
func sudokuCredentialUID(credential string) string {
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(credential))
	if err != nil || len(data) != sudokuCredentialLength {
		return ""
	}
	return hex.EncodeToString(data[:8])
}

// normalizeSudokuInbound fills in missing v2 keys and the server public key
// shown in the form.
func normalizeSudokuInbound(inbound *Inbound) error {
	if inbound.Type != "sudoku" {
		return nil
	}
	inbound.Sudoku.ServerPublicKey = ""
	if !sudokuV2(*inbound) {
		return nil
	}
	inbound.Sudoku.ServerKey = strings.TrimSpace(inbound.Sudoku.ServerKey)
	if inbound.Sudoku.ServerKey == "" {
		pair, err := generateX25519KeyPair()
		if err != nil {
			return err
		}
		inbound.Sudoku.ServerKey = pair.PrivateKey
	}
	if key, ok := sudokuPrivateKey(inbound.Sudoku.ServerKey); ok {
		inbound.Sudoku.ServerPublicKey = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	}
	for index := range inbound.Clients {
		client := &inbound.Clients[index]
		client.Password = strings.TrimSpace(client.Password)
		if client.Password != "" {
			continue
		}
		pair, err := generateX25519KeyPair()
		if err != nil {
			return err
		}
		client.Password = pair.PrivateKey
	}
	return nil
}

func validateSudokuV2(inbound Inbound) error {
	settings := inbound.Sudoku
	if _, ok := sudokuPrivateKey(settings.ServerKey); !ok {
		return fmt.Errorf("Sudoku v2 的服务端私钥必须是 32 字节密钥的 Base64URL 编码")
	}
	if len(inbound.Clients) == 0 {
		return fmt.Errorf("Sudoku v2 至少需要一个客户端")
	}
	if err := validateSudokuV2Clients(inbound.Clients); err != nil {
		return err
	}
	if table := strings.ToLower(strings.TrimSpace(settings.TableType)); table != "" && table != "prefer_ascii" && table != "prefer_entropy" {
		return fmt.Errorf("Sudoku v2 的 Table Type 只能是 prefer_ascii 或 prefer_entropy: %s", settings.TableType)
	}
	if settings.PaddingEnabled && (settings.PaddingMax < 0 || settings.PaddingMax > 100) {
		return fmt.Errorf("Sudoku %s 必须在 0-100 之间: %d", "Padding Max", settings.PaddingMax)
	}
	mode := strings.ToLower(strings.TrimSpace(settings.UDPMode))
	if mode != "" && !containsString(sudokuUDPModes, mode) {
		return fmt.Errorf("Sudoku v2 的 UDP Mode 只能是 on、off 或 force: %s", settings.UDPMode)
	}
	// With force there is no TCP socket to serve HTTP or fall back from.
	if mode == "force" && (settings.HTTPMask || strings.TrimSpace(settings.Fallback) != "") {
		return fmt.Errorf("Sudoku v2 的 UDP Mode 为 force 时不监听 TCP，不能使用 HTTP Mask 或 Fallback")
	}
	return validateSudokuFallback(settings.Fallback)
}

func validateSudokuV2Clients(clients []Client) error {
	seen := map[string]string{}
	for _, client := range clients {
		name := valueOr(client.Name, client.Username)
		credential, ok := sudokuCredential(client.Password)
		if !ok {
			return fmt.Errorf("Sudoku v2 客户端 %s 的 Key 必须是 32 字节私钥的 Base64URL 编码", name)
		}
		if other, exists := seen[credential]; exists {
			return fmt.Errorf("Sudoku v2 客户端 %s 的 Key 与 %s 相同", name, other)
		}
		seen[credential] = name
	}
	return nil
}

func validateSudokuFallback(value string) error {
	fallback := strings.TrimSpace(value)
	if fallback == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(fallback)
	if err != nil || host == "" || port == "" {
		return fmt.Errorf("Sudoku Fallback 必须写成 host:port，例如 127.0.0.1:8080: %s", value)
	}
	if _, err := strconv.Atoi(port); err != nil {
		return fmt.Errorf("Sudoku Fallback 的端口必须是数字: %s", value)
	}
	return nil
}

func sudokuPaddingRate(settings SudokuSettings) float64 {
	return float64(settings.PaddingMax) / 100
}

func applySudokuV2Config(result map[string]any, settings SudokuSettings, clients []Client) error {
	users := make([]map[string]any, 0, len(clients))
	for _, client := range clients {
		name := valueOr(client.Username, client.Name)
		credential, ok := sudokuCredential(client.Password)
		if !ok {
			return fmt.Errorf("Sudoku v2 客户端 %s 的 Key 必须是 32 字节私钥的 Base64URL 编码", name)
		}
		// The alias comes back as InUser, which traffic accounting keys on.
		users = append(users, map[string]any{"key": credential, "alias": name})
	}
	result["key"], result["users"] = strings.TrimSpace(settings.ServerKey), users
	if settings.PaddingEnabled {
		result["padding-rate"] = sudokuPaddingRate(settings)
	}
	if mode := strings.ToLower(strings.TrimSpace(settings.UDPMode)); mode != "" && mode != "on" {
		result["udp-mode"] = mode
	}
	if settings.HTTPMask {
		// v2 serves HTTP only when the object is there.
		result["httpmask"] = map[string]any{"disable": false}
	}
	if fallback := strings.TrimSpace(settings.Fallback); fallback != "" {
		result["fallback"] = fallback
	}
	return nil
}

// sudokuV2SubscriptionProxy fills a client's node, or returns false for an
// imported client whose private key only its owner has.
func sudokuV2SubscriptionProxy(proxy map[string]any, settings SudokuSettings, client Client) bool {
	server, ok := sudokuPrivateKey(settings.ServerKey)
	if !ok {
		return false
	}
	if _, ok := sudokuPrivateKey(client.Password); !ok {
		return false
	}
	proxy["type"], proxy["key"] = "sudoku", strings.TrimSpace(client.Password)
	proxy["server-key"] = base64.RawURLEncoding.EncodeToString(server.PublicKey().Bytes())
	proxy["table-type"] = valueOr(strings.ToLower(strings.TrimSpace(settings.TableType)), "prefer_ascii")
	if settings.PaddingEnabled {
		proxy["padding-rate"] = sudokuPaddingRate(settings)
	}
	if mode := strings.ToLower(strings.TrimSpace(settings.UDPMode)); mode != "" && mode != "on" {
		proxy["udp-mode"] = mode
	}
	if settings.HTTPMask {
		proxy["httpmask"] = map[string]any{"disable": false}
	}
	return true
}

func applySudokuFromYAML(settings *SudokuSettings, listener map[string]any) {
	settings.AEADMethod = inboundString(listener["aead-method"])
	settings.TableType = inboundString(listener["table-type"])
	settings.HandshakeTimeout = intValue(listener["handshake-timeout"])
	settings.EnablePureDownlink = boolOrPresence(listener, "enable-pure-downlink")
	settings.CustomTables = stringList(listener["custom-tables"])
	if table := inboundString(listener["custom-table"]); len(settings.CustomTables) == 0 && table != "" {
		settings.CustomTables = []string{table}
	}
	settings.Fallback = inboundString(listener["fallback"])
	if value, ok := listener["padding-rate"]; ok {
		rate, _ := strconv.ParseFloat(outboundStringValue(value), 64)
		settings.PaddingEnabled, settings.PaddingMax = true, int(rate*100+0.5)
	} else if _, ok := listener["padding-max"]; ok {
		settings.PaddingEnabled = true
		settings.PaddingMin, settings.PaddingMax = intValue(listener["padding-min"]), intValue(listener["padding-max"])
	}
	settings.DisableHTTPMask = boolValue(listener["disable-http-mask"])
	settings.HTTPMaskMode = inboundString(listener["http-mask-mode"])
	settings.PathRoot = inboundString(listener["path-root"])
	mask := mapValue(listener["httpmask"])
	if mask != nil {
		settings.DisableHTTPMask = boolValue(mask["disable"])
		settings.HTTPMaskMode = valueOr(inboundString(mask["mode"]), settings.HTTPMaskMode)
		settings.PathRoot = valueOr(inboundString(mask["path-root"]), settings.PathRoot)
	}
	if users, ok := listener["users"].([]any); ok && len(users) > 0 {
		*settings = SudokuSettings{Version: 2, ServerKey: inboundString(listener["key"]), UDPMode: inboundString(listener["udp-mode"]),
			PaddingEnabled: settings.PaddingEnabled, PaddingMax: settings.PaddingMax, Fallback: settings.Fallback,
			HTTPMask: mask != nil && !boolValue(mask["disable"])}
	}
}

// checkCoreFeatures refuses inbounds and outbounds the installed core cannot
// run, before it rejects the whole configuration or misreads it.
func checkCoreFeatures(inbounds []Inbound, outbounds []MihomoOutbound, coreVersion string) error {
	if err := checkShadowsocksUsersCore(inbounds, coreVersion); err != nil {
		return err
	}
	if !coreVersionBefore(coreVersion, newProtocolsMinCore) {
		return nil
	}
	for _, inbound := range inbounds {
		label := ""
		if inbound.Type == "naive" {
			label = "Naive"
		} else if sudokuV2(inbound) {
			label = "Sudoku v2"
		}
		if label != "" {
			return fmt.Errorf("%s 入口 %s 需要 Mihomo %s 或更高版本（当前 %s），请先在仪表盘切换内核版本", label, inbound.Name, newProtocolsMinCore, coreVersion)
		}
	}
	for _, outbound := range outbounds {
		if outbound.Kind != "group" && outbound.Type == "naive" {
			return fmt.Errorf("Naive 出站 %s 需要 Mihomo %s 或更高版本（当前 %s），请先在仪表盘切换内核版本", outbound.Name, newProtocolsMinCore, coreVersion)
		}
	}
	return nil
}
