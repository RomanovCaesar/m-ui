package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// 带下载链接的订阅模版：手动或定时从链接重新下载，清理后原地替换内容。下载失败或
// 内容不可用时保留旧内容，只记下原因。
//
// 链接里常带 token，所以日志和错误提示都不能出现完整链接。

const (
	subTemplateFetchTimeout  = 30 * time.Second
	subTemplateCheckInterval = 10 * time.Minute
	subTemplateRetryInterval = time.Hour
	subTemplateMaxURL        = 2048
)

// subTemplateIntervals are the automatic update choices; "" turns it off.
var subTemplateIntervals = map[string]time.Duration{"": 0, "daily": 24 * time.Hour, "weekly": 7 * 24 * time.Hour}

var (
	errSubTemplateAddress  = errors.New("链接指向内网地址，已拒绝访问")
	errSubTemplateRedirect = errors.New("链接重定向无效")
	errSubTemplateNoLink   = errors.New("模版没有下载链接")
	errSubTemplateChanged  = errors.New("模版在更新期间被修改，请重试")
)

func cleanSubTemplateURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > subTemplateMaxURL {
		return "", fmt.Errorf("下载链接过长")
	}
	// The parse error quotes the link, so it is not passed on.
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("只支持 http 和 https 链接")
	}
	return raw, nil
}

func cleanSubTemplateInterval(raw string) (string, error) {
	if _, ok := subTemplateIntervals[raw]; !ok {
		return "", fmt.Errorf("自动更新间隔无效")
	}
	return raw, nil
}

// subTemplateRawURL turns the GitHub page of a file, which is HTML, into the
// file itself.
func subTemplateRawURL(link string) string {
	parsed, err := url.Parse(link)
	if err != nil || !strings.EqualFold(parsed.Host, "github.com") {
		return link
	}
	parts := strings.SplitN(strings.TrimPrefix(parsed.EscapedPath(), "/"), "/", 4)
	if len(parts) < 4 || parts[2] != "blob" {
		return link
	}
	return "https://github.com/" + parts[0] + "/" + parts[1] + "/raw/" + parts[3]
}

var (
	// fakeIPPrefix is what Mihomo's fake-ip DNS answers with. A server behind it
	// sees every domain there, so blocking it would block every link.
	fakeIPPrefix     = netip.MustParsePrefix("198.18.0.0/15")
	nat64Prefix      = netip.MustParsePrefix("64:ff9b::/96")
	globalIPv6Prefix = netip.MustParsePrefix("2000::/3")
	blockedIPv6      = []netip.Prefix{
		netip.MustParsePrefix("2001::/32"),     // Teredo
		netip.MustParsePrefix("2001:db8::/32"), // documentation
		netip.MustParsePrefix("2002::/16"),     // 6to4, embeds an IPv4 address
	}
)

// isPublicAddress reports whether an address is on the public internet, so a
// link cannot be used to reach the server's own or its neighbours' services.
func isPublicAddress(address netip.Addr) bool {
	address = address.Unmap().WithZone("")
	if address.Is4() {
		return fakeIPPrefix.Contains(address) || isPublicIPv4(address.String())
	}
	if nat64Prefix.Contains(address) {
		bytes := address.As16()
		return isPublicIPv4(net.IP(bytes[12:]).String())
	}
	if !globalIPv6Prefix.Contains(address) {
		return false
	}
	for _, prefix := range blockedIPv6 {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

// newSubTemplateClient checks the address at connect time, after DNS and on
// every redirect, so neither can lead to a private address. It ignores proxy
// variables: behind a proxy that check would see only the proxy.
func newSubTemplateClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		if allowPrivate {
			return nil
		}
		target, err := netip.ParseAddrPort(address)
		if err != nil || !isPublicAddress(target.Addr()) {
			return errSubTemplateAddress
		}
		return nil
	}}
	return &http.Client{
		Timeout: subTemplateFetchTimeout,
		Transport: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second, DisableKeepAlives: true, ForceAttemptHTTP2: true,
		},
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 || (request.URL.Scheme != "https" && via[len(via)-1].URL.Scheme == "https") {
				return errSubTemplateRedirect
			}
			// Go would send the link, token included, to the next host.
			request.Header.Del("Referer")
			return nil
		},
	}
}

func fetchSubTemplate(ctx context.Context, client *http.Client, link string) ([]byte, error) {
	content, err := fetchLink(ctx, client, link, subTemplateMaxBytes)
	if errors.Is(err, errLinkTooLarge) {
		return nil, fmt.Errorf("模版超过 2 MB")
	}
	return content, err
}

var errLinkTooLarge = errors.New("文件太大")

func fetchLink(ctx context.Context, client *http.Client, link string, limit int64) ([]byte, error) {
	link, err := cleanSubTemplateURL(link)
	if err != nil {
		return nil, err
	}
	if link == "" {
		return nil, errSubTemplateNoLink
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, subTemplateRawURL(link), nil)
	if err != nil {
		return nil, fmt.Errorf("只支持 http 和 https 链接")
	}
	// Subscription services choose the format by client; this asks for Mihomo YAML.
	request.Header.Set("User-Agent", "m-ui/"+strings.TrimPrefix(appVersion, "v")+" clash.meta")
	response, err := client.Do(request)
	if err != nil {
		return nil, subTemplateFetchError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("服务器返回错误状态: HTTP %d", response.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, subTemplateFetchError(err)
	}
	if int64(len(content)) > limit {
		return nil, errLinkTooLarge
	}
	return content, nil
}

// subTemplateFetchError drops everything that could quote the link: *url.Error
// carries it whole, and so may errors about a redirect target.
func subTemplateFetchError(err error) error {
	for _, known := range []error{errSubTemplateAddress, errSubTemplateRedirect} {
		if errors.Is(err, known) {
			return known
		}
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return fmt.Errorf("下载超时")
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return fmt.Errorf("域名解析失败: %s", dns.Name)
	}
	var operation *net.OpError
	if errors.As(err, &operation) {
		return fmt.Errorf("无法连接链接所在的服务器: %w", operation.Err)
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) && !strings.Contains(wrapped.Err.Error(), "/") {
		return fmt.Errorf("无法连接链接所在的服务器: %w", wrapped.Err)
	}
	return fmt.Errorf("无法连接链接所在的服务器")
}

func (m *SubTemplateManager) record(id string) (subTemplateRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if index := m.findLocked(id); index >= 0 {
		return m.disk.Templates[index], true
	}
	return subTemplateRecord{}, false
}

// updateFromLink downloads a template again and replaces its content in place.
// The name and the selection stay. On failure the old content stays too, and
// the reason is stored with the template.
func (m *SubTemplateManager) updateFromLink(ctx context.Context, id string) (changed bool, err error) {
	before, ok := m.record(id)
	if !ok {
		return false, errNotFound
	}
	if before.SourceURL == "" {
		return false, errSubTemplateNoLink
	}
	var cleaned []byte
	raw, failure := fetchSubTemplate(ctx, m.client, before.SourceURL)
	if failure == nil {
		cleaned, _, failure = cleanSubTemplate(raw)
	}
	if failure != nil && ctx.Err() != nil {
		return false, failure // the browser left or the panel is stopping
	}
	err = m.mutate(func(disk *subTemplateDisk) error {
		index := m.findLocked(id)
		if index < 0 {
			return errNotFound
		}
		record := &disk.Templates[index]
		// Someone edited it while the download ran; their version wins.
		if record.SourceURL != before.SourceURL || record.Content != before.Content {
			return errSubTemplateChanged
		}
		now := time.Now().UTC()
		record.CheckedAt = now
		if failure != nil {
			record.LastError = failure.Error()
			return nil
		}
		record.FetchedAt, record.LastError = now, ""
		if changed = record.Content != string(cleaned); changed {
			record.Content, record.UpdatedAt = string(cleaned), now
		}
		return nil
	})
	if failure != nil && !errors.Is(err, errNotFound) && !errors.Is(err, errSubTemplateChanged) {
		return false, failure
	}
	return changed && err == nil, err
}

func (r subTemplateRecord) updateDue(now time.Time) bool {
	interval := subTemplateIntervals[r.AutoUpdate]
	if interval == 0 || r.SourceURL == "" {
		return false
	}
	if r.LastError != "" {
		interval = subTemplateRetryInterval
	}
	// A clock that was set back must not stop updates.
	return r.CheckedAt.After(now) || now.Sub(r.CheckedAt) >= interval
}

func (m *SubTemplateManager) updateDueTemplates(ctx context.Context) {
	now := time.Now()
	for _, record := range m.exportDisk().Templates {
		if ctx.Err() != nil {
			return
		}
		if !record.updateDue(now) {
			continue
		}
		if changed, err := m.updateFromLink(ctx, record.ID); err != nil {
			log.Printf("Subscription template %q was not updated: %s", record.Name, translateMessage(err.Error(), "en"))
		} else if changed {
			log.Printf("Subscription template %q updated from its link", record.Name)
		}
	}
}

func (m *SubTemplateManager) runUpdates(ctx context.Context) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			m.updateDueTemplates(ctx)
			timer.Reset(subTemplateCheckInterval)
		}
	}
}
