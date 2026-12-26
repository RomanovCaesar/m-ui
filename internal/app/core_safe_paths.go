package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Mihomo only opens certificate files below its home directory (the panel's
// data directory) or listed in SAFE_PATHS. The installer keeps certificates in
// /root/cert, so without this every inbound that uses them fails to listen,
// while `mihomo -t` still reports the configuration as valid.
//
// Only the files the configuration names are listed, not their directories and
// not SKIP_SAFE_PATH_CHECK: nodes downloaded from a subscription source must
// not be able to open other files on the server.

var corePathKeys = map[string]bool{
	"certificate": true, "private-key": true, "client-auth-cert": true, "ech-key": true,
}

// coreCommand builds a Mihomo command that may read the certificate files
// config refers to.
func coreCommand(corePath, dataDir string, config []byte, args ...string) *exec.Cmd {
	cmd := exec.Command(corePath, append([]string{"-d", dataDir}, args...)...)
	cmd.Dir = dataDir
	paths := filepath.SplitList(os.Getenv("SAFE_PATHS"))
	paths = append(paths, coreSafePaths(dataDir, config)...)
	if len(paths) > 0 {
		cmd.Env = append(os.Environ(), "SAFE_PATHS="+strings.Join(paths, string(os.PathListSeparator)))
	}
	return cmd
}

// coreSafePaths lists the files outside dataDir that config refers to.
func coreSafePaths(dataDir string, config []byte) []string {
	var root any
	if yaml.Unmarshal(config, &root) != nil {
		return nil
	}
	var result []string
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		// PEM text, and Reality or WireGuard keys, share these field names.
		if value == "" || strings.ContainsAny(value, "\r\n") || strings.Contains(value, "-----BEGIN ") {
			return
		}
		path := value
		if !filepath.IsAbs(path) {
			path = filepath.Join(dataDir, path)
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				return
			}
		}
		path = filepath.Clean(path)
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return
		}
		// A path with the list separator in it cannot be expressed.
		if strings.ContainsRune(path, os.PathListSeparator) || seen[path] {
			return
		}
		if rel, err := filepath.Rel(dataDir, path); err == nil && filepath.IsLocal(rel) {
			return
		}
		seen[path] = true
		result = append(result, path)
	}
	var walk func(any)
	walk = func(value any) {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if text, ok := child.(string); ok && corePathKeys[key] {
					add(text)
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range value {
				walk(child)
			}
		}
	}
	walk(root)
	return result
}
