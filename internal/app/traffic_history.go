package app

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Traffic by hour, for the charts. One file per day of the panel's time zone, so
// writing never touches older days and dropping them is deleting files. Keys are
// "" for the whole core, an inbound ID, or "inbound ID:client ID".

const (
	trafficHistoryDir   = "traffic"
	trafficHistoryDays  = 90
	trafficHistoryFlush = time.Minute
	trafficDayLayout    = "2006-01-02"
)

type hourTraffic [2]uint64 // up, down

type dayTraffic map[string]map[int]hourTraffic

func (d dayTraffic) add(key string, hour int, up, down uint64) {
	hours := d[key]
	if hours == nil {
		hours = map[int]hourTraffic{}
		d[key] = hours
	}
	value := hours[hour]
	hours[hour] = hourTraffic{value[0] + up, value[1] + down}
}

// trafficHistory holds the current day; CoreManager.mu guards it.
type trafficHistory struct {
	zone     string
	location *time.Location
	date     string
	day      dayTraffic
	dirty    bool
	flushed  time.Time
	failed   bool // the last write failed and was logged
}

// historyLocationLocked is the panel's time zone.
func (m *CoreManager) historyLocationLocked() *time.Location {
	h := &m.history
	if zone := m.state.Settings.TimeLocation; h.location == nil || h.zone != zone {
		location, err := resolveTimeLocation(zone)
		if err != nil {
			location = time.Local
		}
		h.zone, h.location = zone, location
	}
	return h.location
}

func (m *CoreManager) historyFile(date string) string {
	return filepath.Join(m.dataDir, trafficHistoryDir, date+".json")
}

func (m *CoreManager) readHistoryDay(date string) dayTraffic {
	day := dayTraffic{}
	if data, err := os.ReadFile(m.historyFile(date)); err == nil {
		if json.Unmarshal(data, &day) != nil || day == nil {
			day = dayTraffic{} // cut short by a power loss
		}
	}
	return day
}

// recordHistoryLocked adds traffic to the current hour.
func (m *CoreManager) recordHistoryLocked(key string, up, down uint64, now time.Time) {
	if up == 0 && down == 0 {
		return
	}
	now = now.In(m.historyLocationLocked())
	h := &m.history
	if date := now.Format(trafficDayLayout); h.date != date || h.day == nil {
		m.flushHistoryLocked(now, true)
		h.date, h.day = date, m.readHistoryDay(date)
		m.pruneHistory(now)
	}
	h.day.add(key, now.Hour(), up, down)
	h.dirty = true
}

func (m *CoreManager) flushHistoryLocked(now time.Time, force bool) {
	h := &m.history
	if !h.dirty || !force && now.Sub(h.flushed) < trafficHistoryFlush {
		return
	}
	h.flushed = now
	data, err := json.Marshal(h.day)
	if err == nil {
		if err = os.MkdirAll(filepath.Join(m.dataDir, trafficHistoryDir), 0700); err == nil {
			err = writeFileDurable(m.historyFile(h.date), data, 0600)
		}
	}
	if err != nil {
		if !h.failed {
			log.Printf("traffic history: %v", err)
		}
		h.failed = true
		return
	}
	h.dirty, h.failed = false, false
}

// pruneHistory deletes the days before the kept range.
func (m *CoreManager) pruneHistory(now time.Time) {
	entries, err := os.ReadDir(filepath.Join(m.dataDir, trafficHistoryDir))
	if err != nil {
		return
	}
	oldest := now.AddDate(0, 0, -trafficHistoryDays).Format(trafficDayLayout)
	for _, entry := range entries {
		date, ok := strings.CutSuffix(entry.Name(), ".json")
		if _, err := time.Parse(trafficDayLayout, date); ok && err == nil && date < oldest {
			_ = os.Remove(m.historyFile(date))
		}
	}
}

type historyPoint struct {
	Date string `json:"date"`
	Hour int    `json:"hour"` // -1 for a whole day
	Up   uint64 `json:"up"`
	Down uint64 `json:"down"`
}

type historyView struct {
	Points []historyPoint `json:"points"`
	Up     uint64         `json:"up"`
	Down   uint64         `json:"down"`
	// Usage is the traffic of every inbound and client in the range.
	Usage map[string]hourTraffic `json:"usage,omitempty"`
}

// trafficHistoryView returns the last 24 hours (days 1) by hour, or whole days
// including today.
func (m *CoreManager) trafficHistoryView(key string, days int, usage bool, now time.Time) historyView {
	m.mu.Lock()
	now = now.In(m.historyLocationLocked())
	date, current := m.history.date, dayTraffic{}
	for name, hours := range m.history.day {
		copied := make(map[int]hourTraffic, len(hours))
		for hour, value := range hours {
			copied[hour] = value
		}
		current[name] = copied
	}
	m.mu.Unlock()
	cache := map[string]dayTraffic{date: current}
	read := func(date string) dayTraffic {
		if _, ok := cache[date]; !ok {
			cache[date] = m.readHistoryDay(date)
		}
		return cache[date]
	}

	view := historyView{Points: []historyPoint{}}
	if usage {
		view.Usage = map[string]hourTraffic{}
	}
	collect := func(day dayTraffic, wanted func(int) bool) (point historyPoint) {
		for name, hours := range day {
			if name != key && !usage {
				continue
			}
			for hour, value := range hours {
				if !wanted(hour) {
					continue
				}
				if name == key {
					point.Up, point.Down = point.Up+value[0], point.Down+value[1]
				}
				if usage && name != "" {
					sum := view.Usage[name]
					view.Usage[name] = hourTraffic{sum[0] + value[0], sum[1] + value[1]}
				}
			}
		}
		return point
	}
	add := func(point historyPoint, date string, hour int) {
		point.Date, point.Hour = date, hour
		view.Points = append(view.Points, point)
		view.Up, view.Down = view.Up+point.Up, view.Down+point.Down
	}
	if days <= 1 {
		last := ""
		for offset := 23; offset >= 0; offset-- {
			at := now.Add(-time.Duration(offset) * time.Hour)
			date, hour := at.Format(trafficDayLayout), at.Hour()
			// The hour that is repeated when summer time ends is one entry.
			if name := date + strconv.Itoa(hour); name == last {
				continue
			} else {
				last = name
			}
			add(collect(read(date), func(value int) bool { return value == hour }), date, hour)
		}
		return view
	}
	noon := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	for offset := days - 1; offset >= 0; offset-- {
		date := noon.AddDate(0, 0, -offset).Format(trafficDayLayout)
		add(collect(read(date), func(int) bool { return true }), date, -1)
	}
	return view
}

// handleTrafficHistory: GET ?days=1|7|30|90&inboundId=&clientId=&usage=1
func (a *App) handleTrafficHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	query := r.URL.Query()
	days := 1
	if text := query.Get("days"); text != "" {
		value, err := strconv.Atoi(text)
		if err != nil || value < 1 || value > trafficHistoryDays {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求无效")})
			return
		}
		days = value
	}
	key := query.Get("inboundId")
	if client := query.Get("clientId"); client != "" {
		if key == "" {
			writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求无效")})
			return
		}
		key += ":" + client
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: a.manager.trafficHistoryView(key, days, query.Get("usage") == "1", time.Now())})
}
