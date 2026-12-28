package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Dates follow the language of the panel, not the one of the browser.
func TestWebDatesFollowThePanelLanguage(t *testing.T) {
	files, err := filepath.Glob("web/*")
	if err != nil {
		t.Fatal(err)
	}
	plain := regexp.MustCompile(`toLocale(Date|Time)?String\(\)`)
	for _, file := range files {
		if ext := filepath.Ext(file); ext != ".js" && ext != ".html" {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := plain.FindString(string(data)); found != "" {
			t.Errorf("%s uses %s instead of muiDateTime()", file, found)
		}
	}
}

func TestClientToolsPagesAreWired(t *testing.T) {
	page := readWebFile(t, "index.html")
	for _, part := range []string{
		`<button data-view="clients">`, `id="view-clients"`, "clients:'nav.clients'", "window.MUIClients?.render()", "window.MUITraffic?.refresh()",
		`<option value="tunnel">tunnel</option>`, "ensureTunnelFields();ensureSimpleAuthFields()", "tunnel:type==='tunnel'?", "system[version+'Private']",
	} {
		if !strings.Contains(page, part) {
			t.Errorf("index.html lost %q", part)
		}
	}
	table := readWebFile(t, "clients.js")
	for _, label := range []string{"clients.colInbound", "table.colStatus", "table.colTraffic", "clients.colRecent", "clients.colExpiry"} {
		if !strings.Contains(table, `data-label="${muiT('`+label+`')}"`) {
			t.Errorf("clients.js: the card layout has no label for %s", label)
		}
	}
}

// Machine translation once left repeated words behind ("Save Save").
func TestTranslationsDoNotRepeatWords(t *testing.T) {
	entry := regexp.MustCompile(`(?m)^      "([^"]+)": "((?:[^"\\]|\\.)*)",?\r?$`)
	for _, match := range entry.FindAllStringSubmatch(readWebFile(t, "i18n-locales.js"), -1) {
		words := strings.Fields(match[2])
		for index := 1; index < len(words); index++ {
			if word := words[index]; word == words[index-1] && len([]rune(word)) > 3 {
				t.Errorf("%s repeats %q: %.80s", match[1], word, match[2])
			}
		}
		if strings.Contains(match[2], "| |") {
			t.Errorf("%s is broken: %.80s", match[1], match[2])
		}
	}
}
