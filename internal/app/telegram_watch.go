package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What the notifier watches for: limits, certificates, peers, unusual traffic,
// the daily summary and the automatic backup.

const (
	telegramWatchFile    = "telegram-state.json"
	telegramExpiringDays = 3 // when the panel's own reminder is off
	certificateNotice    = 14 * 24 * time.Hour
	peerOfflineAfter     = 3 * time.Minute
	abnormalRepeat       = 6 * time.Hour
)

// telegramWatch is remembered across restarts so nothing is reported twice.
type telegramWatch struct {
	Primed     bool                    `json:"primed"`
	Reported   map[string]int64        `json:"reported"` // conditions already reported, until they end
	DailyDate  string                  `json:"dailyDate,omitempty"`
	DailyBase  map[string]TrafficStats `json:"dailyBase,omitempty"` // all-time counters at the last summary
	LastBackup int64                   `json:"lastBackup,omitempty"`

	dirty       bool
	samples     map[string][]trafficPoint
	lastSample  time.Time
	lastCerts   time.Time
	retryBackup time.Time
}

type trafficPoint struct {
	at    time.Time
	total uint64
}

func loadTelegramWatch(dataDir string) telegramWatch {
	watch := telegramWatch{}
	if data, err := os.ReadFile(filepath.Join(dataDir, telegramWatchFile)); err == nil {
		_ = json.Unmarshal(data, &watch)
	}
	if watch.Reported == nil {
		watch.Reported = map[string]int64{}
	}
	watch.samples = map[string][]trafficPoint{}
	return watch
}

// report calls send once when a condition starts and forgets it when it ends.
func (w *telegramWatch) report(key string, active bool, now time.Time, send func()) {
	_, reported := w.Reported[key]
	if active == reported {
		return
	}
	w.dirty = true
	if !active {
		delete(w.Reported, key)
		return
	}
	w.Reported[key] = now.Unix()
	send()
}

func humanBytes(value uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	amount, unit := float64(value), 0
	for amount >= 1024 && unit < len(units)-1 {
		amount /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatUint(value, 10) + " B"
	}
	return strconv.FormatFloat(amount, 'f', 2, 64) + " " + units[unit]
}

func clientRenews(client Client) bool {
	return (client.RenewDays > 0 || client.RenewDay > 0 || client.RenewWeekday > 0) && (client.RenewMax <= 0 || client.RenewCount < client.RenewMax)
}

// limitExpiring and limitLow use the reminder thresholds of the settings.
func limitExpiring(expiry int64, settings Settings, now time.Time) bool {
	days := settings.ExpireDiff
	if days <= 0 {
		days = telegramExpiringDays
	}
	left := expiry - now.UnixMilli()
	return expiry > 0 && left > 0 && left < int64(days)*86400000
}

func trafficLeft(total uint64, traffic TrafficStats) uint64 {
	return total - min(traffic.Up+traffic.Down, total)
}

func limitLow(total uint64, traffic TrafficStats, settings Settings) bool {
	threshold := total / 10
	// A small quota would be below the reminder from the start.
	if reminder := uint64(max(settings.TrafficDiff, 0)) << 30; reminder > 0 && reminder <= total/2 {
		threshold = reminder
	}
	left := trafficLeft(total, traffic)
	return left > 0 && left < threshold
}

func clientExpiring(client Client, settings Settings, now time.Time) bool {
	return client.Enabled && !clientRenews(client) && limitExpiring(client.ExpiryTime, settings, now)
}

func clientLow(client Client, settings Settings) bool {
	return client.Enabled && limitLow(client.Total, client.Traffic, settings)
}

func inboundExpiring(inbound Inbound, settings Settings, now time.Time) bool {
	return inbound.Enabled && limitExpiring(inbound.ExpiryTime, settings, now)
}

func inboundLow(inbound Inbound, settings Settings) bool {
	return inbound.Enabled && limitLow(inbound.Total, inbound.Traffic, settings)
}

// scan looks for new conditions. It runs every 30 seconds.
func (n *telegramNotifier) scan(ctx context.Context, now time.Time) {
	m := n.app.manager
	m.mu.Lock()
	telegram, settings := m.state.Settings.Telegram, m.state.Settings
	inbounds := slices.Clone(m.state.Inbounds)
	for index := range inbounds {
		inbounds[index].Clients = slices.Clone(inbounds[index].Clients)
	}
	m.mu.Unlock()
	watch := &n.watch
	if telegram == nil || !telegram.Enabled {
		// Turning notifications on later must not report old news.
		if watch.Primed {
			watch.Primed, watch.dirty = false, true
			watch.save(m.dataDir)
		}
		return
	}
	location, err := resolveTimeLocation(settings.TimeLocation)
	if err != nil {
		location = time.Local
	}
	moment := func(at time.Time) string { return at.In(location).Format("2006-01-02 15:04") }
	// Whatever was already over when the notifications were turned on is no news.
	news := func(event, text string, args ...string) func() {
		return func() {
			if watch.Primed {
				m.notify(event, text, args...)
			}
		}
	}
	seen := map[string]bool{}
	report := func(key string, active bool, send func()) {
		seen[key] = true
		watch.report(key, active, now, send)
	}
	sample := now.Sub(watch.lastSample) >= 5*time.Minute
	if sample {
		watch.lastSample = now
	}
	abnormal := uint64(max(telegram.AbnormalGB, 1)) << 30
	for _, inbound := range inbounds {
		inboundEnded := "inboundUsedUp"
		if inbound.ExpiryTime > 0 && inbound.ExpiryTime <= now.UnixMilli() {
			inboundEnded = "inboundExpired"
		}
		report("end:"+inbound.ID, inboundLimitReached(inbound, now.UnixMilli()), news("disabled", inboundEnded, "inbound", inbound.Name))
		report("exp:"+inbound.ID, inboundExpiring(inbound, settings, now), func() {
			m.notify("expiring", "inboundExpiring", "inbound", inbound.Name, "time", moment(time.UnixMilli(inbound.ExpiryTime)))
		})
		report("low:"+inbound.ID, inboundLow(inbound, settings), func() {
			m.notify("traffic", "inboundLow", "inbound", inbound.Name, "left", humanBytes(trafficLeft(inbound.Total, inbound.Traffic)), "total", humanBytes(inbound.Total))
		})
		for _, client := range inbound.Clients {
			key, name := inbound.ID+":"+client.ID, inbound.Name+"/"+client.Name
			ended := "usedUp"
			if client.ExpiryTime > 0 && client.ExpiryTime <= now.UnixMilli() {
				ended = "expired"
			}
			report("end:"+key, limitReached(client, now.UnixMilli()), news("disabled", ended, "client", name))
			report("exp:"+key, clientExpiring(client, settings, now), func() {
				m.notify("expiring", "expiring", "client", name, "time", moment(time.UnixMilli(client.ExpiryTime)))
			})
			report("low:"+key, clientLow(client, settings), func() {
				m.notify("traffic", "low", "client", name, "left", humanBytes(trafficLeft(client.Total, client.Traffic)), "total", humanBytes(client.Total))
			})
			total := client.Traffic.AllTimeUp + client.Traffic.AllTimeDown
			points := slices.DeleteFunc(watch.samples[key], func(point trafficPoint) bool { return now.Sub(point.at) > time.Hour || point.total > total })
			if len(points) == 0 || sample {
				points = append(points, trafficPoint{now, total})
			}
			watch.samples[key] = points
			used := total - points[0].total
			since := watch.Reported["use:"+key]
			report("use:"+key, used >= abnormal || since > 0 && now.Unix()-since < int64(abnormalRepeat.Seconds()), func() {
				m.notify("abnormal", "abnormal", "client", name, "used", humanBytes(used), "limit", humanBytes(abnormal))
			})
		}
	}
	for key := range watch.samples {
		if !seen["use:"+key] {
			delete(watch.samples, key)
		}
	}
	if n.app.peers != nil {
		for _, peer := range n.app.peers.view().Peers {
			key := "peer:" + peer.ID
			lastSeen := peer.LastSeen
			if lastSeen.Before(n.started) {
				lastSeen = n.started
			}
			name := valueOr(peer.Name, peer.ID)
			_, offline := watch.Reported[key]
			if peer.Online && offline {
				m.notify("peers", "peerOn", "name", name)
			}
			report(key, !peer.Online && (offline || now.Sub(lastSeen) >= peerOfflineAfter), news("peers", "peerOff", "name", name))
		}
	}
	checked := now.Sub(watch.lastCerts) >= time.Hour
	if checked {
		watch.lastCerts = now
		for _, certificate := range usedCertificates(m.dataDir, settings, inbounds) {
			key := hex.EncodeToString(certificate.fingerprint[:8])
			left := certificate.leaf.NotAfter.Sub(now)
			lifetime := certificate.leaf.NotAfter.Sub(certificate.leaf.NotBefore)
			report("cert:"+key, left > 0 && left < min(certificateNotice, lifetime/5), func() {
				m.notify("certificate", "cert", "name", certificate.name(), "time", moment(certificate.leaf.NotAfter))
			})
			report("gone:"+key, left <= 0, func() { m.notify("certificate", "certGone", "name", certificate.name()) })
		}
	}
	// Forget what no longer exists; certificates are only looked at now and then.
	for key := range watch.Reported {
		if !seen[key] && (checked || !strings.HasPrefix(key, "cert:") && !strings.HasPrefix(key, "gone:")) {
			delete(watch.Reported, key)
			watch.dirty = true
		}
	}
	if !watch.Primed {
		watch.Primed, watch.dirty = true, true
	}
	n.daily(ctx, telegram, settings, inbounds, now.In(location))
	n.backup(ctx, telegram, now.In(location))
	watch.save(m.dataDir)
}

func (w *telegramWatch) save(dataDir string) {
	if !w.dirty {
		return
	}
	if data, err := json.Marshal(w); err == nil && writeFileDurable(filepath.Join(dataDir, telegramWatchFile), data, 0600) == nil {
		w.dirty = false
	}
}

type usedCertificate struct {
	leaf        *x509.Certificate
	fingerprint [sha256.Size]byte
}

func (c usedCertificate) name() string {
	switch {
	case len(c.leaf.DNSNames) > 0:
		return c.leaf.DNSNames[0]
	case len(c.leaf.IPAddresses) > 0:
		return c.leaf.IPAddresses[0].String()
	}
	return valueOr(c.leaf.Subject.CommonName, "?")
}

// usedCertificates reads the certificates of the panel and of enabled inbounds.
func usedCertificates(dataDir string, settings Settings, inbounds []Inbound) []usedCertificate {
	sources := []string{settings.PanelCertFile}
	for _, inbound := range inbounds {
		if inbound.Enabled && inboundLoadsCertificate(inbound) {
			sources = append(sources, inbound.Certificate)
		}
	}
	result := []usedCertificate{}
	for _, source := range sources {
		source = strings.TrimSpace(source)
		if source == "" {
			continue
		}
		data := []byte(source)
		if !strings.Contains(source, "-----BEGIN") {
			if !filepath.IsAbs(source) {
				source = filepath.Join(dataDir, source)
			}
			var err error
			if data, err = os.ReadFile(source); err != nil {
				continue
			}
		}
		chain := parseCertificatesAnyEncoding(data)
		if len(chain) == 0 {
			continue
		}
		fingerprint := sha256.Sum256(chain[0].Raw)
		if !slices.ContainsFunc(result, func(other usedCertificate) bool { return other.fingerprint == fingerprint }) {
			result = append(result, usedCertificate{chain[0], fingerprint})
		}
	}
	return result
}

// daily sends the summary once a day at the chosen hour.
func (n *telegramNotifier) daily(ctx context.Context, telegram *TelegramSettings, settings Settings, inbounds []Inbound, now time.Time) {
	watch, today := &n.watch, now.Format("2006-01-02")
	current := map[string]TrafficStats{}
	m := n.app.manager
	m.mu.Lock()
	current[""] = m.state.Traffic.TrafficStats
	online := map[string]bool{}
	for _, connection := range m.connectionStats {
		if inbound, client := connectionClient(&m.state, connection.InboundName, connection.InboundUser); client != nil {
			online[inbound.ID+":"+client.ID] = true
		}
	}
	running := m.runningLocked()
	m.mu.Unlock()
	names, soon, ended := map[string]string{}, 0, 0
	for _, inbound := range inbounds {
		if inboundLimitReached(inbound, now.UnixMilli()) {
			ended++
		} else if inboundExpiring(inbound, settings, now) || inboundLow(inbound, settings) {
			soon++
		}
		for _, client := range inbound.Clients {
			key := inbound.ID + ":" + client.ID
			names[key], current[key] = inbound.Name+"/"+client.Name, client.Traffic
			if limitReached(client, now.UnixMilli()) {
				ended++
			} else if clientExpiring(client, settings, now) || clientLow(client, settings) {
				soon++
			}
		}
	}
	if watch.DailyDate == "" || watch.DailyBase == nil {
		// The first summary covers the time from now on.
		watch.DailyBase, watch.dirty = current, true
		if watch.DailyDate = today; now.Hour() < telegram.DailyHour {
			watch.DailyDate = now.AddDate(0, 0, -1).Format("2006-01-02")
		}
		return
	}
	if watch.DailyDate == today || now.Hour() < telegram.DailyHour || now.Before(n.wait) {
		return
	}
	since := func(key string) (up, down uint64) {
		base, ok := watch.DailyBase[key]
		if !ok || current[key].AllTimeUp < base.AllTimeUp || current[key].AllTimeDown < base.AllTimeDown {
			base = TrafficStats{}
		}
		return current[key].AllTimeUp - base.AllTimeUp, current[key].AllTimeDown - base.AllTimeDown
	}
	if telegram.on("daily") {
		language := n.app.lang()
		up, down := since("")
		lines := []string{n.app.panelLabel(), telegramText(language, "dailyTitle", "{date}", today), "",
			telegramText(language, "dailyTraffic", "{up}", humanBytes(up), "{down}", humanBytes(down)),
			telegramText(language, "dailyOnline", "{n}", strconv.Itoa(len(online))),
			telegramText(language, "dailyLimits", "{soon}", strconv.Itoa(soon), "{ended}", strconv.Itoa(ended))}
		if running {
			lines = append(lines, telegramText(language, "dailyCore", "{version}", m.coreVersion()))
		} else {
			lines = append(lines, telegramText(language, "dailyCoreOff"))
		}
		type usage struct {
			name  string
			total uint64
		}
		top := []usage{}
		for key, name := range names {
			if up, down := since(key); up+down > 0 {
				top = append(top, usage{name, up + down})
			}
		}
		slices.SortFunc(top, func(a, b usage) int { return cmp.Or(cmp.Compare(b.total, a.total), cmp.Compare(a.name, b.name)) })
		if len(top) > 0 {
			lines = append(lines, "", telegramText(language, "dailyTop"))
			for index, item := range top[:min(len(top), 5)] {
				lines = append(lines, fmt.Sprintf("%d. %s  %s", index+1, item.name, humanBytes(item.total)))
			}
		}
		sendContext, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := telegramSend(sendContext, *telegram, strings.Join(lines, "\n")); err != nil {
			n.failed(err, now)
			return
		}
		n.failure = 0
	}
	watch.DailyDate, watch.DailyBase, watch.dirty = today, current, true
}

// backup sends an encrypted backup every BackupDays days, the first one at once.
func (n *telegramNotifier) backup(ctx context.Context, telegram *TelegramSettings, now time.Time) {
	watch := &n.watch
	if !telegram.on("backup") || telegram.BackupPassword == "" || now.Before(watch.retryBackup) {
		return
	}
	if last := time.Unix(watch.LastBackup, 0).In(now.Location()); watch.LastBackup > 0 {
		due := time.Date(last.Year(), last.Month(), last.Day()+max(telegram.BackupDays, 1), telegram.DailyHour, 0, 0, 0, now.Location())
		if now.Before(due) {
			return
		}
	}
	data, err := n.app.backupArchive()
	if err == nil {
		data, err = encryptBackup(data, telegram.BackupPassword)
	}
	if err == nil {
		sendContext, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		caption := n.app.panelLabel() + "\n" + telegramText(n.app.lang(), "backup", "{time}", now.Format("2006-01-02 15:04"))
		err = telegramSendFile(sendContext, *telegram, "m-ui-backup-"+now.Format("20060102-150405")+".muibak", data, caption)
	}
	if err != nil {
		n.app.manager.addLog("Telegram 自动备份失败: " + err.Error())
		watch.retryBackup = now.Add(time.Hour)
		return
	}
	watch.LastBackup, watch.dirty = now.Unix(), true
}
