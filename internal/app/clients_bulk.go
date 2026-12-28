package app

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// Changes to several clients at once, for the client overview: one save and one
// reload instead of one per client.

const (
	bulkMaxDays = 3650
	bulkMaxGB   = 1 << 20
)

type clientRef struct {
	InboundID string `json:"inboundId"`
	ClientID  string `json:"clientId"`
}

type bulkRequest struct {
	Action  string      `json:"action"` // extend, add-traffic, reset-traffic, enable, disable, delete
	Clients []clientRef `json:"clients"`
	Days    int         `json:"days,omitempty"`
	GB      float64     `json:"gb,omitempty"`
}

type bulkSkipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type bulkResult struct {
	Done    int           `json:"done"`
	Skipped []bulkSkipped `json:"skipped"`
}

var (
	errBulkNoExpiry  = errors.New("没有到期时间")
	errBulkUnlimited = errors.New("没有流量上限")
)

func (request bulkRequest) validate() error {
	if len(request.Clients) == 0 {
		return errors.New("请先选择客户端")
	}
	switch request.Action {
	case "extend":
		if request.Days < 1 || request.Days > bulkMaxDays {
			return fmt.Errorf("天数必须在 1-%d 之间", bulkMaxDays)
		}
	case "add-traffic":
		if !(request.GB > 0 && request.GB <= bulkMaxGB) {
			return fmt.Errorf("流量必须大于 0，且不超过 %d GB", bulkMaxGB)
		}
	case "reset-traffic", "enable", "disable", "delete":
	default:
		return errors.New("请求无效")
	}
	return nil
}

// apply changes one client. Delete is handled by the caller.
func (request bulkRequest) apply(client *Client, now time.Time) error {
	switch request.Action {
	case "extend":
		if client.ExpiryTime <= 0 {
			if client.ExpireAfterDays <= 0 {
				return errBulkNoExpiry
			}
			client.ExpireAfterDays += request.Days // counts from the first use
			return nil
		}
		// An expired client gets the full time from now on.
		client.ExpiryTime = max(client.ExpiryTime, now.UnixMilli()) + int64(request.Days)*86400000
	case "add-traffic":
		if client.Total == 0 {
			return errBulkUnlimited
		}
		client.Total += uint64(request.GB * (1 << 30))
	case "reset-traffic":
		client.Traffic.Up, client.Traffic.Down = 0, 0
	case "enable":
		client.Enabled = true
	case "disable":
		client.Enabled = false
	}
	return nil
}

func (m *CoreManager) changeClients(request bulkRequest, now time.Time) (bulkResult, error) {
	result := bulkResult{Skipped: []bulkSkipped{}}
	if err := request.validate(); err != nil {
		return result, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.state.Inbounds
	inbounds := slices.Clone(previous)
	for index := range inbounds {
		inbounds[index].Clients = slices.Clone(inbounds[index].Clients)
	}
	handled := map[clientRef]bool{}
	for _, ref := range request.Clients {
		if handled[ref] {
			continue
		}
		handled[ref] = true
		inbound := slices.IndexFunc(inbounds, func(item Inbound) bool { return item.ID == ref.InboundID })
		if inbound < 0 {
			result.Skipped = append(result.Skipped, bulkSkipped{ref.ClientID, "客户端不存在"})
			continue
		}
		target := &inbounds[inbound]
		index := slices.IndexFunc(target.Clients, func(item Client) bool { return item.ID == ref.ClientID })
		if index < 0 {
			result.Skipped = append(result.Skipped, bulkSkipped{ref.ClientID, "客户端不存在"})
			continue
		}
		name := target.Name + "/" + target.Clients[index].Name
		var err error
		if request.Action == "delete" {
			if err = checkClientRemovable(*target); err == nil {
				target.Clients = slices.Delete(target.Clients, index, index+1)
			}
		} else {
			err = request.apply(&target.Clients[index], now)
		}
		if err != nil {
			result.Skipped = append(result.Skipped, bulkSkipped{name, err.Error()})
			continue
		}
		result.Done++
	}
	if result.Done == 0 {
		return result, nil
	}
	tokens := m.state.SubscriptionTokens
	m.state.Inbounds = inbounds
	if request.Action == "delete" {
		m.state.SubscriptionTokens = make(map[string]string, len(tokens))
		for name, token := range tokens {
			m.state.SubscriptionTokens[name] = token
		}
		m.pruneSubscriptionTokensLocked(m.state.Inbounds)
	}
	if err := m.saveLocked(); err != nil {
		m.state.Inbounds, m.state.SubscriptionTokens = previous, tokens
		return bulkResult{Skipped: []bulkSkipped{}}, err
	}
	return result, nil
}

// checkClientRemovable refuses to delete the only client of an inbound whose
// listener cannot do without one.
func checkClientRemovable(inbound Inbound) error {
	if (singleSecretType(inbound.Type) || inbound.Type == "shadowsocks") && len(inbound.Clients) == 1 {
		return fmt.Errorf("%s 必须保留一个 %s 客户端，请停用或修改它", inbound.Type, singleSecretLabel(inbound.Type))
	}
	return nil
}

func (a *App) handleClientsBulk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiResponse{Message: "method not allowed"})
		return
	}
	var input bulkRequest
	if err := decodeJSON(r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr("请求无效")})
		return
	}
	result, err := a.manager.changeClients(input, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiResponse{Message: a.tr(err.Error())})
		return
	}
	for index := range result.Skipped {
		result.Skipped[index].Reason = a.tr(result.Skipped[index].Reason)
	}
	if result.Done > 0 {
		a.manager.applySaved()
	}
	writeJSON(w, http.StatusOK, apiResponse{OK: true, Data: result})
}
