package app

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func readWebFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("web/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The phone layout comes after the theme files, so it wins, and it belongs to
// all three themes.
func TestMobileLayoutLoadsLastForEveryTheme(t *testing.T) {
	for _, name := range []string{"index.html", "login.html"} {
		page := readWebFile(t, name)
		mobile := strings.Index(page, `<link rel="stylesheet" href="static/mobile.css">`)
		if mobile < 0 {
			t.Fatalf("%s does not load mobile.css for every theme", name)
		}
		if last := strings.LastIndex(page, `<link rel="stylesheet"`); last != mobile {
			t.Fatalf("%s loads another stylesheet after mobile.css", name)
		}
	}
}

// A rule once hid the third and fourth column of every table on phones, which
// took away the inbound's name and switch and the rule's payload and target.
func TestPhonesKeepEveryTableColumn(t *testing.T) {
	hidden := regexp.MustCompile(`(?m)^\s*table t[hd]:nth-child[^{]*\{\s*display:\s*none`)
	for _, name := range []string{"index.html", "mobile.css", "mihomo-settings.css"} {
		if hidden.MatchString(readWebFile(t, name)) {
			t.Fatalf("%s hides table columns", name)
		}
	}
	for name, labels := range map[string][]string{
		"index.html":         {"drawer.port", "drawer.protocolSection", "inbounds.clients", "table.colTraffic", "table.colAllTimeTraffic", "drawer.duration"},
		"mihomo-settings.js": {"mh.colKind", "mh.colStrategy", "mh.colMembers", "mh.colTestResult", "mh.colTest", "mh.colPayload", "mh.colOutbound", "mh.colOptions"},
		"multi-control.js":   {"mc.colIssuer", "mc.colAddress", "mc.colStatus", "mc.colLastSeen"},
	} {
		page := readWebFile(t, name)
		for _, label := range labels {
			if !strings.Contains(page, `data-label="${muiT('`+label+`')}"`) {
				t.Fatalf("%s: the card layout has no label for %s", name, label)
			}
		}
	}
}

func TestPhoneLayoutBasics(t *testing.T) {
	css := readWebFile(t, "mobile.css")
	for what, rule := range map[string]string{
		"five glass tabs fit a phone":          "html body .settings-tabbar.has-liquid-tabbar { --lt-seg-h: 46px; }",
		"the IP badge leaves the buttons free": "html body .client-online:has(.client-ips) { gap: 4px; font-size: 0; }",
		"the top bar stays while scrolling":    "html body .content { height: max-content; min-height: 100%; }",
		"iOS does not zoom into form fields":   "font-size: 16px !important;",
		"short screens (iPhone Duo 594x368)":   "@media (max-height: 480px)",
	} {
		if !strings.Contains(css, rule) {
			t.Fatalf("mobile.css lost: %s", what)
		}
	}
}
