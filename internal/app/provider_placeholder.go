package app

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Mihomo downloads a provider it has no file for while it loads the
// configuration, and refuses every new connection until that is done: up to 20
// seconds for a link that does not answer. When a file exists it is used at once
// and refreshed in the background. So a provider without a file gets a
// placeholder, old enough to be refreshed immediately.

var placeholderTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func isPlaceholder(updated time.Time) bool { return updated.Sub(placeholderTime).Abs() < 48*time.Hour }

// Made with "mihomo convert-ruleset" from m-ui.invalid and 255.255.255.255/32.
var placeholderMRS = map[string]string{
	"domain": "KLUv/QQARQEAhAFNUlMBABABqqqqAAxkaWxhdm5pLml1LW0FAGCgnedoZsEyAa7TAt8eDt8=",
	"ipcidr": "KLUv/QQAFQEAFAFNUlMBAQAAAAD/AP///////wYAoATuEiDAUmCFAAZXBO7Vh1Y=",
}

func placeholderRuleSet(behavior, format string) []byte {
	if format == "mrs" {
		data, _ := base64.StdEncoding.DecodeString(placeholderMRS[behavior])
		return data
	}
	line := map[string]string{"domain": "m-ui.invalid", "ipcidr": "255.255.255.255/32", "classical": "DOMAIN,m-ui.invalid"}[behavior]
	if format == "yaml" {
		return []byte("payload:\n  - '" + line + "'\n")
	}
	return []byte(line + "\n")
}

// placeholderNodes holds one node that goes nowhere. It accepts UDP: a rule whose
// outbound does not is passed over, and the packet would leave by a later rule.
// The parser drops nodes the filters do not let through and refuses an empty
// list, so the name has to match; nil when no such name is found.
func placeholderNodes(filter, exclude string) []byte {
	name := placeholderNodeName(filter, exclude)
	if name == "" {
		return nil
	}
	return []byte(fmt.Sprintf("proxies:\n  - {name: %q, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: none, udp: true}\n", name))
}

func placeholderNodeName(filter, exclude string) string {
	matches := func(patterns, name string) bool {
		for _, pattern := range strings.Split(patterns, "`") {
			if compiled, err := regexp.Compile(pattern); err == nil && compiled.MatchString(name) {
				return true
			}
		}
		return false
	}
	candidates := append([]string{"m-ui"}, regexp.MustCompile("[^\\pL\\pN\\p{So} _-]+").Split(regexp.MustCompile(`\(\?[a-z]+\)|\\[a-zA-Z]`).ReplaceAllString(filter, "|"), -1)...)
	for _, name := range candidates {
		if name = strings.TrimSpace(name); name != "" && (filter == "" || matches(filter, name)) && (exclude == "" || !matches(exclude, name)) {
			return name
		}
	}
	return ""
}

// seedProviderFiles writes the placeholders a configuration needs.
func seedProviderFiles(dataDir string, root map[string]any) {
	write := func(provider map[string]any, content []byte) {
		path := inboundString(provider["path"])
		if path == "" || content == nil {
			return
		}
		path = filepath.Join(dataDir, filepath.FromSlash(path))
		if _, err := os.Stat(path); err == nil || os.MkdirAll(filepath.Dir(path), 0700) != nil {
			return
		}
		if os.WriteFile(path, content, 0600) == nil {
			_ = os.Chtimes(path, placeholderTime, placeholderTime)
		}
	}
	for _, value := range mapValue(root["rule-providers"]) {
		item := mapValue(value)
		write(item, placeholderRuleSet(inboundString(item["behavior"]), inboundString(item["format"])))
	}
	for _, value := range mapValue(root["proxy-providers"]) {
		item := mapValue(value)
		write(item, placeholderNodes(inboundString(item["filter"]), inboundString(item["exclude-filter"])))
	}
}
