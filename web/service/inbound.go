// Package service provides business logic services for the SuperXray web panel,
// including inbound/outbound management, user administration, settings, and Xray integration.
package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/common"
	"github.com/superaddmin/SuperXray-gui/v2/util/xraycompat"
	"github.com/superaddmin/SuperXray-gui/v2/xray"

	"gorm.io/gorm"
)

// InboundService provides business logic for managing Xray inbound configurations.
// It handles CRUD operations for inbounds, client management, traffic monitoring,
// and integration with the Xray API for real-time updates.
type InboundService struct {
	xrayApi           xray.XrayAPI
	inboundRepository database.InboundRepository
}

func NewInboundService(inboundRepository database.InboundRepository) *InboundService {
	return &InboundService{
		inboundRepository: inboundRepository,
	}
}

// normalizeInboundXrayCompatibility upgrades fields whose meaning is stable
// across Xray versions before validation or persistence. A rejected legacy
// field is returned to the caller and the inbound remains untouched.
func normalizeInboundXrayCompatibility(inbound *model.Inbound) error {
	if isWireGuardInbound(inbound) {
		inbound.Protocol = model.WireGuard
	}
	settings, stream, _, err := xraycompat.NormalizeInbound(string(inbound.Protocol.XrayProtocol()), inbound.Settings, inbound.StreamSettings)
	if err != nil {
		return common.NewError("Xray configuration is incompatible:", err)
	}
	inbound.Settings, inbound.StreamSettings = settings, stream
	return nil
}

func (s *InboundService) inbounds() database.InboundRepository {
	if s.inboundRepository != nil {
		return s.inboundRepository
	}
	return database.NewRepositories(database.GetDB()).Inbounds
}

var xrayAPISyncMu sync.Mutex

// Keep read-modify-write operations and their runtime sync in the same order.
// This also prevents concurrent client appends from overwriting each other.
var inboundMutationMu sync.Mutex

var ErrInboundConflict = errors.New("inbound configuration changed, refresh before saving")

// Traffic collection and counter resets must not invalidate an open editor.
func inboundRevision(inbound *model.Inbound) string {
	config := *inbound
	config.Revision, config.ClientStats = "", nil
	config.Up, config.Down, config.AllTime, config.LastTrafficResetTime = 0, 0, 0, 0
	data, _ := json.Marshal(config)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func withXrayAPISyncLock(fn func()) {
	xrayAPISyncMu.Lock()
	defer xrayAPISyncMu.Unlock()
	fn()
}

func xrayRuntimeProtocol(protocol model.Protocol) string {
	return string(protocol.XrayProtocol())
}

type CopyClientsResult struct {
	Added   []string `json:"added"`
	Skipped []string `json:"skipped"`
	Errors  []string `json:"errors"`
}

// GetInbounds retrieves all inbounds for a specific user.
// Returns a slice of inbound models with their associated client statistics.
func (s *InboundService) GetInbounds(userId int) ([]*model.Inbound, error) {
	inbounds, err := s.inbounds().ListByUserID(userId)
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	s.enrichClientStats(inbounds)
	return inbounds, nil
}

type InboundOption struct {
	Id             int    `json:"id" example:"1"`
	Remark         string `json:"remark" example:"VLESS-443"`
	Tag            string `json:"tag" example:"in-443-tcp"`
	Protocol       string `json:"protocol" example:"vless"`
	Port           int    `json:"port" example:"443"`
	TlsFlowCapable bool   `json:"tlsFlowCapable" example:"true"`
	SsMethod       string `json:"ssMethod"`
}

func (s *InboundService) GetInboundOptions(userId int) ([]InboundOption, error) {
	records, err := s.inbounds().ListOptionsByUserID(userId)
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	out := make([]InboundOption, 0, len(records))
	for _, record := range records {
		out = append(out, InboundOption{
			Id:             record.ID,
			Remark:         record.Remark,
			Tag:            record.Tag,
			Protocol:       record.Protocol,
			Port:           record.Port,
			TlsFlowCapable: record.TLSFlowCapable,
			SsMethod:       record.SSMethod,
		})
	}
	return out, nil
}

// GetAllInbounds retrieves all inbounds from the database.
// Returns a slice of all inbound models with their associated client statistics.
func (s *InboundService) GetAllInbounds() ([]*model.Inbound, error) {
	inbounds, err := s.inbounds().ListAll()
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	s.enrichClientStats(inbounds)
	return inbounds, nil
}

func (s *InboundService) enrichClientStats(inbounds []*model.Inbound) {
	for _, inbound := range inbounds {
		inbound.Revision = inboundRevision(inbound)
		clients, _ := s.GetClients(inbound)
		if len(clients) == 0 || len(inbound.ClientStats) == 0 {
			continue
		}
		cMap := make(map[string]model.Client, len(clients))
		for _, c := range clients {
			cMap[strings.ToLower(c.Email)] = c
		}
		for i := range inbound.ClientStats {
			email := strings.ToLower(inbound.ClientStats[i].Email)
			if c, ok := cMap[email]; ok {
				inbound.ClientStats[i].UUID = c.ID
				inbound.ClientStats[i].SubId = c.SubID
			}
		}
	}
}

func (s *InboundService) GetInboundsByTrafficReset(period string) ([]*model.Inbound, error) {
	inbounds, err := s.inbounds().ListByTrafficReset(period)
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	return inbounds, nil
}

func (s *InboundService) checkPortExist(listen string, port int, ignoreId int) (bool, error) {
	return s.inbounds().PortExists(listen, port, ignoreId)
}

func (s *InboundService) GetClients(inbound *model.Inbound) ([]model.Client, error) {
	clients, err := parseInboundClients(inbound.Settings)
	if err != nil {
		return nil, err
	}
	return clients, nil
}

func parseInboundClients(rawSettings string) ([]model.Client, error) {
	var settings *struct {
		Clients []model.Client `json:"clients"`
	}
	if err := json.Unmarshal([]byte(rawSettings), &settings); err != nil {
		return nil, err
	}
	if settings == nil {
		return nil, fmt.Errorf("setting is null")
	}

	if settings.Clients == nil {
		return nil, nil
	}
	return settings.Clients, nil
}

func parseInboundSettingsEntry(rawSettings string) (map[string]any, []any, error) {
	var settings map[string]any
	if err := decodeInboundJSON(rawSettings, &settings); err != nil {
		return nil, nil, err
	}
	if settings == nil {
		return nil, nil, fmt.Errorf("settings is null")
	}
	rawClients, ok := settings["clients"]
	if !ok {
		return nil, nil, fmt.Errorf("settings.clients is required")
	}
	clients, ok := rawClients.([]any)
	if !ok {
		return nil, nil, fmt.Errorf("settings.clients must be an array")
	}
	return settings, clients, nil
}

func decodeInboundJSON(raw string, target any) error {
	// Validate the whole document before Decode, which alone accepts trailing
	// JSON values. UseNumber preserves unrecognized extension integers.
	if !json.Valid([]byte(raw)) {
		return errors.New("invalid inbound JSON")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(target)
}

func (s *InboundService) getAllEmails() ([]string, error) {
	return s.inbounds().ListClientEmails()
}

func (s *InboundService) checkEmailsExistForClients(clients []model.Client) (string, error) {
	allEmails, err := s.getAllEmails()
	if err != nil {
		return "", err
	}
	seen := make(map[string]bool, len(allEmails)+len(clients))
	for _, email := range allEmails {
		seen[strings.ToLower(email)] = true
	}
	for _, client := range clients {
		if client.Email != "" {
			key := strings.ToLower(client.Email)
			if seen[key] {
				return client.Email, nil
			}
			seen[key] = true
		}
	}
	return "", nil
}

func (s *InboundService) checkEmailExistForInbound(inbound *model.Inbound) (string, error) {
	clients, err := s.GetClients(inbound)
	if err != nil {
		return "", err
	}
	return s.checkEmailsExistForClients(clients)
}

// AddInbound creates a new inbound configuration.
// It validates port uniqueness, client email uniqueness, and required fields,
// then saves the inbound to the database and optionally adds it to the running Xray instance.
// Returns the created inbound, whether Xray needs restart, and any error.
func (s *InboundService) AddInbound(inbound *model.Inbound) (*model.Inbound, bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	if inbound == nil {
		return nil, false, errors.New("inbound is required")
	}
	// Add/import always creates a new row, including imported traffic history.
	// Never let supplied primary keys turn creation into an update.
	inbound.Id = 0
	for i := range inbound.ClientStats {
		inbound.ClientStats[i].Id = 0
		inbound.ClientStats[i].InboundId = 0
	}
	exist, err := s.checkPortExist(inbound.Listen, inbound.Port, 0)
	if err != nil {
		return inbound, false, err
	}
	if exist {
		return inbound, false, common.NewError("Port already exists:", inbound.Port)
	}
	if err := normalizeShadowsocksInboundSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := normalizeInboundXrayCompatibility(inbound); err != nil {
		return inbound, false, err
	}

	existEmail, err := s.checkEmailExistForInbound(inbound)
	if err != nil {
		return inbound, false, err
	}
	if existEmail != "" {
		return inbound, false, common.NewError("Duplicate email:", existEmail)
	}

	clients, err := s.GetClients(inbound)
	if err != nil {
		return inbound, false, err
	}
	if err := validateInboundProtocolConfig(inbound); err != nil {
		return inbound, false, err
	}
	if err := preflightWireGuardInbound(inbound); err != nil {
		return inbound, false, err
	}
	importedStats := make(map[string]*xray.ClientTraffic, len(inbound.ClientStats))
	for i := range inbound.ClientStats {
		stat := &inbound.ClientStats[i]
		if importedStats[stat.Email] != nil {
			return inbound, false, errors.New("duplicate client traffic record")
		}
		importedStats[stat.Email] = stat
	}

	// Ensure created_at and updated_at on clients in settings
	if len(clients) > 0 {
		settings, rawClients, err := parseInboundSettingsEntry(inbound.Settings)
		if err != nil {
			return inbound, false, err
		}
		now := time.Now().UnixMilli()
		for i, rawClient := range rawClients {
			client, ok := rawClient.(map[string]any)
			if !ok {
				return inbound, false, errors.New("settings.clients must contain objects")
			}
			if clients[i].CreatedAt == 0 {
				client["created_at"] = now
			}
			client["updated_at"] = now
		}
		encoded, err := json.MarshalIndent(settings, "", "  ")
		if err != nil {
			return inbound, false, err
		}
		inbound.Settings = string(encoded)
	}

	// Secure client ID
	for _, client := range clients {
		switch inbound.Protocol {
		case "trojan":
			if client.Password == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		case "shadowsocks":
			if client.Email == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		case "hysteria", "hysteria2":
			if client.Auth == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		default:
			if client.ID == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		}
	}

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := s.inbounds().CreateInbound(tx, inbound); err != nil {
			return err
		}
		for _, client := range clients {
			stat := importedStats[client.Email]
			if stat == nil {
				if err := s.AddClientStat(tx, inbound.Id, &client); err != nil {
					return err
				}
				continue
			}
			delete(importedStats, client.Email)
			stat.InboundId = inbound.Id
			stat.Total, stat.ExpiryTime, stat.Reset = client.TotalGB, client.ExpiryTime, client.Reset
			stat.Enable = stat.Enable && client.Enable
			if err := s.inbounds().CreateClientTraffic(tx, stat); err != nil {
				return err
			}
		}
		if len(importedStats) > 0 {
			return errors.New("client traffic record does not belong to any imported client")
		}
		return nil
	})
	if err != nil {
		return inbound, false, err
	}

	inbound.Revision = inboundRevision(inbound)
	return inbound, s.syncRuntimeInbound(nil, inbound), nil
}

// DelInbound deletes an inbound configuration by ID.
// It removes the inbound from the database and the running Xray instance if active.
// Returns whether Xray needs restart and any error.
func (s *InboundService) DelInbound(id int) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()

	db := database.GetDB()
	inbound, err := s.GetInbound(id)
	if err != nil {
		return false, err
	}

	err = db.Transaction(func(tx *gorm.DB) error {
		return s.delInboundRecordsTx(tx, inbound)
	})
	if err != nil {
		return false, err
	}
	return s.syncRuntimeInbound(inbound, nil), nil
}

func (s *InboundService) delInboundRecordsTx(tx *gorm.DB, inbound *model.Inbound) error {
	if err := s.inbounds().DeleteClientTrafficsByInboundID(tx, inbound.Id); err != nil {
		return err
	}
	clients, err := s.GetClients(inbound)
	if err != nil {
		return err
	}
	for _, client := range clients {
		if client.Email == "" {
			continue
		}
		if err := s.DelClientIPs(tx, client.Email); err != nil {
			return err
		}
	}
	return s.inbounds().DeleteByID(tx, inbound.Id)
}

func (s *InboundService) GetInbound(id int) (*model.Inbound, error) {
	inbound, err := s.inbounds().Get(id)
	if err == nil && inbound != nil {
		inbound.Revision = inboundRevision(inbound)
	}
	return inbound, err
}

// UpdateInbound modifies an existing inbound configuration.
// It validates changes, updates the database, and syncs with the running Xray instance.
// Returns the updated inbound, whether Xray needs restart, and any error.
func (s *InboundService) UpdateInbound(inbound *model.Inbound) (*model.Inbound, bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	if inbound == nil || inbound.Id <= 0 {
		return inbound, false, errors.New("inbound ID is required")
	}
	oldInbound, err := s.GetInbound(inbound.Id)
	if err != nil {
		return inbound, false, err
	}
	if inbound.Revision != "" && inbound.Revision != oldInbound.Revision {
		return inbound, false, ErrInboundConflict
	}
	exist, err := s.checkPortExist(inbound.Listen, inbound.Port, inbound.Id)
	if err != nil {
		return inbound, false, err
	}
	if exist {
		return inbound, false, common.NewError("Port already exists:", inbound.Port)
	}

	if err := normalizeShadowsocksInboundSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := normalizeInboundXrayCompatibility(inbound); err != nil {
		return inbound, false, err
	}
	if err := validateInboundProtocolConfig(inbound); err != nil {
		return inbound, false, err
	}
	if conflictEmail, err := s.checkEmailConflictForUpdate(oldInbound, inbound); err != nil {
		return inbound, false, err
	} else if conflictEmail != "" {
		return inbound, false, common.NewError("Duplicate email:", conflictEmail)
	}

	previousInbound := *oldInbound

	// Ensure created_at and updated_at exist in inbound.Settings clients
	{
		var oldSettings map[string]any
		_ = decodeInboundJSON(oldInbound.Settings, &oldSettings)
		emailToCreated := map[string]int64{}
		emailToUpdated := map[string]int64{}
		if oldSettings != nil {
			if oc, ok := oldSettings["clients"].([]any); ok {
				for _, it := range oc {
					if m, ok2 := it.(map[string]any); ok2 {
						if email, ok3 := m["email"].(string); ok3 {
							switch v := m["created_at"].(type) {
							case json.Number:
								emailToCreated[email], _ = v.Int64()
							case float64:
								emailToCreated[email] = int64(v)
							case int64:
								emailToCreated[email] = v
							}
							switch v := m["updated_at"].(type) {
							case json.Number:
								emailToUpdated[email], _ = v.Int64()
							case float64:
								emailToUpdated[email] = int64(v)
							case int64:
								emailToUpdated[email] = v
							}
						}
					}
				}
			}
		}
		var newSettings map[string]any
		if err2 := decodeInboundJSON(inbound.Settings, &newSettings); err2 == nil && newSettings != nil {
			now := time.Now().Unix() * 1000
			if nSlice, ok := newSettings["clients"].([]any); ok {
				for i := range nSlice {
					if m, ok2 := nSlice[i].(map[string]any); ok2 {
						email, _ := m["email"].(string)
						if _, ok3 := m["created_at"]; !ok3 {
							if v, ok4 := emailToCreated[email]; ok4 && v > 0 {
								m["created_at"] = v
							} else {
								m["created_at"] = now
							}
						}
						// Preserve client's updated_at if present; do not bump on parent inbound update
						if _, hasUpdated := m["updated_at"]; !hasUpdated {
							if v, ok4 := emailToUpdated[email]; ok4 && v > 0 {
								m["updated_at"] = v
							}
						}
						nSlice[i] = m
					}
				}
				newSettings["clients"] = nSlice
				if bs, err3 := json.MarshalIndent(newSettings, "", "  "); err3 == nil {
					inbound.Settings = string(bs)
				}
			}
		}
	}

	oldInbound.Total = inbound.Total
	oldInbound.Remark = inbound.Remark
	oldInbound.Enable = inbound.Enable
	// An explicit update owns the enable state, even when traffic is over quota.
	oldInbound.QuotaDisabled = false
	oldInbound.ExpiryTime = inbound.ExpiryTime
	oldInbound.TrafficReset = inbound.TrafficReset
	oldInbound.Listen = inbound.Listen
	oldInbound.Port = inbound.Port
	oldInbound.Protocol = inbound.Protocol
	oldInbound.Settings = inbound.Settings
	oldInbound.StreamSettings = inbound.StreamSettings
	oldInbound.Sniffing = inbound.Sniffing
	if inbound.Listen == "" || inbound.Listen == "0.0.0.0" || inbound.Listen == "::" || inbound.Listen == "::0" {
		oldInbound.Tag = fmt.Sprintf("inbound-%v", inbound.Port)
	} else {
		oldInbound.Tag = fmt.Sprintf("inbound-%v:%v", inbound.Listen, inbound.Port)
	}

	if err := preflightWireGuardInbound(oldInbound); err != nil {
		return inbound, false, err
	}
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := s.updateClientTraffics(tx, &previousInbound, inbound); err != nil {
			return err
		}
		return s.inbounds().SaveInbound(tx, oldInbound)
	})
	if err != nil {
		return inbound, false, err
	}

	oldInbound.Revision = inboundRevision(oldInbound)
	return oldInbound, s.syncRuntimeInbound(&previousInbound, oldInbound), nil
}

// SetInboundEnabled applies only the requested state. Legacy callers can omit
// revision without copying counters or client configuration from their UI.
func (s *InboundService) SetInboundEnabled(id int, enabled bool, revision string) (*model.Inbound, bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	if id <= 0 {
		return nil, false, errors.New("inbound ID is required")
	}
	current, err := s.GetInbound(id)
	if err != nil {
		return nil, false, err
	}
	if revision != "" && current.Revision != revision {
		return current, false, ErrInboundConflict
	}
	previous := *current
	current.Enable = enabled
	current.QuotaDisabled = false
	if err := preflightWireGuardInbound(current); err != nil {
		return current, false, err
	}
	if err := s.inbounds().SaveInbound(nil, current); err != nil {
		return nil, false, err
	}
	current.Revision = inboundRevision(current)
	return current, s.syncRuntimeInbound(&previous, current), nil
}

// syncRuntimeInbound is called after commit. Any failed RPC schedules a full
// reconciliation, including a failed removal with no replacement to add.
func (s *InboundService) syncRuntimeInbound(previous, current *model.Inbound) (pending bool) {
	if isWireGuardInbound(previous) || isWireGuardInbound(current) {
		started := time.Now()
		defer func() {
			target := current
			if target == nil {
				target = previous
			}
			logger.Infof("WireGuard inbound sync id=%d activePeers=%d pending=%t duration=%s",
				target.Id, activeWireGuardPeerCount(current), pending, time.Since(started))
		}()
	}
	remove := shouldRemoveRuntimeInbound(previous)
	var payload []byte
	var added *xray.InboundConfig
	if current != nil && current.Enable {
		runtimeInbound, err := s.buildRuntimeInboundForAPI(nil, current)
		if err != nil {
			logger.Warning("Unable to prepare runtime inbound:", err)
			return true
		}
		if runtimeInbound != nil {
			cfg, err := runtimeInbound.BuildXrayInboundConfig()
			if err != nil {
				logger.Warning("Unable to build runtime inbound:", err)
				return true
			}
			added = cfg
			payload, err = json.Marshal(cfg)
			if err != nil {
				logger.Warning("Unable to marshal runtime inbound:", err)
				return true
			}
		}
	}
	if !remove && payload == nil {
		return false
	}
	needRestart := false
	withXrayAPISyncLock(func() {
		if err := s.xrayApi.Init(currentXrayAPIPort()); err != nil {
			needRestart = true
			return
		}
		defer s.xrayApi.Close()
		if remove {
			if err := s.xrayApi.DelInbound(previous.Tag); err != nil {
				logger.Debug("Unable to remove old inbound:", err)
				needRestart = true
			} else {
				recordHotListener(previous.Tag, nil)
			}
		}
		if payload != nil {
			if err := s.xrayApi.AddInbound(payload); err != nil {
				logger.Debug("Unable to add runtime inbound:", err)
				needRestart = true
			} else {
				recordHotListener(added.Tag, added)
			}
		}
	})
	return needRestart
}

func (s *InboundService) buildRuntimeInboundForAPI(tx *gorm.DB, inbound *model.Inbound) (*model.Inbound, error) {
	if inbound == nil {
		return nil, fmt.Errorf("inbound is nil")
	}
	stats, err := s.inbounds().ListClientTrafficEnableByInboundID(tx, inbound.Id)
	if err != nil {
		return nil, err
	}
	return projectRuntimeInbound(inbound, stats)
}

// projectRuntimeInbound keeps Xray API additions and complete restarts in
// agreement. The stored settings retain panel metadata and disabled accounts.
func projectRuntimeInbound(inbound *model.Inbound, stats []xray.ClientTraffic) (*model.Inbound, error) {
	now := time.Now().UnixMilli()
	if (inbound.ExpiryTime > 0 && inbound.ExpiryTime <= now) || (inbound.Total > 0 && inbound.Up+inbound.Down >= inbound.Total) {
		return nil, nil
	}
	runtimeInbound := *inbound
	var settings map[string]any
	if err := decodeInboundJSON(inbound.Settings, &settings); err != nil {
		return nil, err
	}
	if inbound.Protocol == model.Shadowsocks {
		normalizeShadowsocksSettingsMap(settings)
	}
	key := "clients"
	if isWireGuardInbound(inbound) {
		key = "peers"
	}
	clients, ok := settings[key].([]any)
	if !ok {
		return &runtimeInbound, nil
	}
	disabled := make(map[string]bool, len(stats))
	for _, stat := range stats {
		disabled[stat.Email] = !clientTrafficActive(stat, now)
	}
	active := make([]any, 0, len(clients))
	for _, item := range clients {
		account, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must contain objects", key)
		}
		if !runtimeAccountEnabled(account) {
			continue
		}
		if key == "peers" {
			for _, field := range []string{"email", "privateKey", "enable", "subId", "comment", "created_at", "updated_at"} {
				delete(account, field)
			}
		} else {
			email, _ := account["email"].(string)
			expiry, _ := jsonToInt64(account["expiryTime"])
			if disabled[email] || (expiry > 0 && expiry <= now) {
				continue
			}
			for _, field := range []string{"enable", "limitIp", "totalGB", "expiryTime", "tgId", "subId", "comment", "reset", "created_at", "updated_at"} {
				delete(account, field)
			}
			if account["flow"] == "xtls-rprx-vision-udp443" {
				account["flow"] = "xtls-rprx-vision"
			}
		}
		active = append(active, account)
	}
	if key == "peers" && len(active) == 0 {
		return nil, nil
	}
	if inbound.Protocol == model.Shadowsocks && len(clients) > 0 && len(active) == 0 {
		// Empty AES-2022 lists select server-key-only authentication.
		// Preserve that mode only for a stored single-user configuration.
		switch settings["method"] {
		case shadowsocks2022AES128GCM, "2022-blake3-aes-256-gcm":
			return nil, nil
		}
	}
	settings[key] = active
	encoded, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	runtimeInbound.Settings = string(encoded)
	return &runtimeInbound, nil
}

func clientTrafficActive(stat xray.ClientTraffic, now int64) bool {
	return stat.Enable && (stat.Total <= 0 || stat.Up+stat.Down < stat.Total) &&
		(stat.ExpiryTime <= 0 || stat.ExpiryTime > now)
}

func isClientFormField(key string) bool {
	switch strings.ToLower(key) {
	case "id", "method", "security", "password", "flow", "auth", "email", "limitip",
		"totalgb", "expirytime", "enable", "tgid", "subid", "comment", "reset", "created_at", "updated_at":
		return true
	}
	return false
}

// AddUser only projects standard account fields. Extensions require a
// complete configuration reload even when the RPC would report success.
func clientNeedsReload(raw any) bool {
	account, ok := raw.(map[string]any)
	if !ok {
		return true
	}
	for key := range account {
		if !isClientFormField(key) {
			return true
		}
	}
	return false
}

func (s *InboundService) updateClientTraffics(tx *gorm.DB, oldInbound *model.Inbound, newInbound *model.Inbound) error {
	oldClients, err := s.GetClients(oldInbound)
	if err != nil {
		return err
	}
	newClients, err := s.GetClients(newInbound)
	if err != nil {
		return err
	}

	// Match existing emails first (credential rotation). A unique stable
	// credential also identifies a renamed account without resetting usage.
	byEmail := make(map[string]model.Client, len(oldClients))
	byKey := make(map[string]string, len(oldClients))
	credential := func(client model.Client) string {
		if oldInbound.Protocol != newInbound.Protocol {
			return ""
		}
		if oldInbound.Protocol == model.Shadowsocks {
			return client.Password
		}
		return s.getClientPrimaryKey(oldInbound.Protocol, client)
	}
	for _, client := range oldClients {
		if client.Email == "" {
			continue
		}
		byEmail[client.Email] = client
		if key := credential(client); key != "" {
			if _, duplicate := byKey[key]; duplicate {
				byKey[key] = ""
			} else {
				byKey[key] = client.Email
			}
		}
	}
	retained := make(map[string]bool, len(newClients))
	for _, client := range newClients {
		retained[client.Email] = true
	}
	for _, client := range newClients {
		if client.Email == "" {
			continue
		}
		old, exists := byEmail[client.Email]
		if !exists {
			if previous := byKey[credential(client)]; previous != "" && !retained[previous] {
				old, exists = byEmail[previous]
			}
		}
		if !exists {
			if err := s.AddClientStat(tx, oldInbound.Id, &client); err != nil {
				return err
			}
			continue
		}
		delete(byEmail, old.Email)
		if old.Email != client.Email {
			if err := s.UpdateClientIPs(tx, old.Email, client.Email); err != nil {
				return err
			}
		}
		if old.Email != client.Email || old.Enable != client.Enable || old.ExpiryTime != client.ExpiryTime ||
			old.TotalGB != client.TotalGB || old.Reset != client.Reset {
			if err := s.UpdateClientStat(tx, old.Email, &client); err != nil {
				return err
			}
		}
	}
	for email := range byEmail {
		if err := s.DelClientStat(tx, email); err != nil {
			return err
		}
		if err := s.DelClientIPs(tx, email); err != nil {
			return err
		}
	}
	return nil
}

func (s *InboundService) AddInboundClient(data *model.Inbound) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	var interfaceClients []any
	var err error
	_, interfaceClients, err = parseInboundSettingsEntry(data.Settings)
	if err != nil {
		return false, err
	}

	oldInbound, err := s.GetInbound(data.Id)
	if err != nil {
		return false, err
	}
	if oldInbound.Protocol == model.Shadowsocks {
		normalizeShadowsocksClientEntries(shadowsocksMethodFromSettings(oldInbound.Settings), interfaceClients)
		normalizedPayload, err := json.Marshal(map[string][]any{"clients": interfaceClients})
		if err != nil {
			return false, err
		}
		data.Settings = string(normalizedPayload)
	}

	clients, err := s.GetClients(data)
	if err != nil {
		return false, err
	}

	// Add timestamps for new clients being appended
	nowTs := time.Now().Unix() * 1000
	for i := range interfaceClients {
		if cm, ok := interfaceClients[i].(map[string]any); ok {
			if _, ok2 := cm["created_at"]; !ok2 {
				cm["created_at"] = nowTs
			}
			cm["updated_at"] = nowTs
			interfaceClients[i] = cm
		}
	}
	existEmail, err := s.checkEmailsExistForClients(clients)
	if err != nil {
		return false, err
	}
	if existEmail != "" {
		return false, common.NewError("Duplicate email:", existEmail)
	}

	if err := validateInboundProtocolClients(oldInbound.Protocol, oldInbound.Settings, oldInbound.StreamSettings, clients); err != nil {
		return false, err
	}

	// Secure client ID
	for _, client := range clients {
		switch oldInbound.Protocol {
		case "trojan":
			if client.Password == "" {
				return false, common.NewError("empty client ID")
			}
		case "shadowsocks":
			if client.Email == "" {
				return false, common.NewError("empty client ID")
			}
		case "hysteria", "hysteria2":
			if client.Auth == "" {
				return false, common.NewError("empty client ID")
			}
		default:
			if client.ID == "" {
				return false, common.NewError("empty client ID")
			}
		}
	}

	var oldSettings map[string]any
	var oldClients []any
	oldSettings, oldClients, err = parseInboundSettingsEntry(oldInbound.Settings)
	if err != nil {
		return false, err
	}

	oldClients = append(oldClients, interfaceClients...)

	oldSettings["clients"] = oldClients
	if oldInbound.Protocol == model.Shadowsocks {
		normalizeShadowsocksSettingsMap(oldSettings)
	}

	newSettings, err := json.MarshalIndent(oldSettings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)

	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		for _, client := range clients {
			if client.Email != "" {
				if err := s.AddClientStat(tx, data.Id, &client); err != nil {
					return err
				}
			}
		}
		return s.inbounds().SaveInbound(tx, oldInbound)
	})
	if err != nil {
		return false, err
	}

	if !oldInbound.Enable {
		return false, nil
	}
	for i, client := range clients {
		if client.Enable && clientNeedsReload(interfaceClients[i]) {
			return true, nil
		}
	}
	needRestart := false
	withXrayAPISyncLock(func() {
		if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
			logger.Debug("Unable to init xray api:", err1)
			needRestart = true
		} else {
			defer s.xrayApi.Close()
		}
		for _, client := range clients {
			if len(client.Email) > 0 {
				if client.Enable && (client.ExpiryTime <= 0 || client.ExpiryTime > time.Now().UnixMilli()) && !needRestart {
					cipher := ""
					if oldInbound.Protocol == "shadowsocks" {
						cipher, _ = oldSettings["method"].(string)
					}
					err1 := s.xrayApi.AddUser(xrayRuntimeProtocol(oldInbound.Protocol), oldInbound.Tag, map[string]any{
						"email":    client.Email,
						"id":       client.ID,
						"auth":     client.Auth,
						"security": client.Security,
						"flow":     client.Flow,
						"password": client.Password,
						"cipher":   cipher,
					})
					if err1 == nil {
						logger.Debug("Client added by api:", client.Email)
					} else {
						logger.Debug("Error in adding client by api:", err1)
						needRestart = true
					}
				}
			} else {
				needRestart = true
			}
		}
	})
	return needRestart, nil
}

func (s *InboundService) getClientPrimaryKey(protocol model.Protocol, client model.Client) string {
	switch protocol {
	case model.Trojan:
		return client.Password
	case model.Shadowsocks:
		return client.Email
	case model.Hysteria, model.Hysteria2:
		return client.Auth
	default:
		return client.ID
	}
}

func (s *InboundService) getClientPrimaryKeyByEmail(protocol model.Protocol, clients []model.Client, email string) string {
	for _, client := range clients {
		if client.Email == email {
			return s.getClientPrimaryKey(protocol, client)
		}
	}
	return ""
}

func (s *InboundService) writeBackClientSubID(sourceInboundID int, sourceProtocol model.Protocol, client model.Client, subID string) (bool, error) {
	client.SubID = subID
	client.UpdatedAt = time.Now().UnixMilli()
	clientID := s.getClientPrimaryKey(sourceProtocol, client)
	if clientID == "" {
		return false, common.NewError("empty client ID")
	}

	// #nosec G117 -- Xray client settings must include protocol credential fields in trusted config JSON.
	settingsBytes, err := json.Marshal(map[string][]model.Client{
		"clients": {client},
	})
	if err != nil {
		return false, err
	}

	updatePayload := &model.Inbound{
		Id:       sourceInboundID,
		Settings: string(settingsBytes),
	}
	return s.UpdateInboundClient(updatePayload, clientID)
}

func (s *InboundService) generateRandomCredential(targetProtocol model.Protocol) string {
	switch targetProtocol {
	case model.VMESS, model.VLESS:
		return uuid.NewString()
	default:
		return randomURLSafeCredential(generatedCredentialBytes)
	}
}

func (s *InboundService) buildTargetClientFromSource(source model.Client, targetInbound *model.Inbound, email string, flow string) (model.Client, error) {
	if targetInbound == nil {
		return model.Client{}, common.NewError("target inbound is required")
	}

	nowTs := time.Now().UnixMilli()
	target := source
	target.Email = email
	target.CreatedAt = nowTs
	target.UpdatedAt = nowTs

	target.ID = ""
	target.Method = ""
	target.Password = ""
	target.Auth = ""
	target.Flow = ""

	targetProtocol := targetInbound.Protocol
	switch targetProtocol {
	case model.VMESS:
		target.ID = s.generateRandomCredential(targetProtocol)
	case model.VLESS:
		target.ID = s.generateRandomCredential(targetProtocol)
		if flow == "xtls-rprx-vision" || flow == "xtls-rprx-vision-udp443" {
			target.Flow = flow
		}
	case model.Trojan:
		target.Password = s.generateRandomCredential(targetProtocol)
	case model.Shadowsocks:
		method := shadowsocksMethodFromSettings(targetInbound.Settings)
		target.Password = randomShadowsocksCredential(method)
		if !isShadowsocks2022Method(method) {
			target.Method = method
		}
	case model.Hysteria, model.Hysteria2:
		target.Auth = s.generateRandomCredential(targetProtocol)
	default:
		target.ID = s.generateRandomCredential(targetProtocol)
	}

	return target, nil
}

func (s *InboundService) nextAvailableCopiedEmail(originalEmail string, targetID int, occupied map[string]struct{}) string {
	base := fmt.Sprintf("%s_%d", originalEmail, targetID)
	candidate := base
	suffix := 0
	for {
		if _, exists := occupied[strings.ToLower(candidate)]; !exists {
			occupied[strings.ToLower(candidate)] = struct{}{}
			return candidate
		}
		suffix++
		candidate = fmt.Sprintf("%s_%d", base, suffix)
	}
}

func (s *InboundService) CopyInboundClients(targetInboundID int, sourceInboundID int, clientEmails []string, flow string) (*CopyClientsResult, bool, error) {
	result := &CopyClientsResult{
		Added:   []string{},
		Skipped: []string{},
		Errors:  []string{},
	}
	if targetInboundID == sourceInboundID {
		return result, false, common.NewError("source and target inbounds must be different")
	}

	targetInbound, err := s.GetInbound(targetInboundID)
	if err != nil {
		return result, false, err
	}
	sourceInbound, err := s.GetInbound(sourceInboundID)
	if err != nil {
		return result, false, err
	}

	sourceClients, err := s.GetClients(sourceInbound)
	if err != nil {
		return result, false, err
	}
	if len(sourceClients) == 0 {
		return result, false, nil
	}

	allowedEmails := map[string]struct{}{}
	if len(clientEmails) > 0 {
		for _, email := range clientEmails {
			allowedEmails[strings.ToLower(strings.TrimSpace(email))] = struct{}{}
		}
	}

	occupiedEmails := map[string]struct{}{}
	allEmails, err := s.getAllEmails()
	if err != nil {
		return result, false, err
	}
	for _, email := range allEmails {
		clean := strings.Trim(email, "\"")
		if clean != "" {
			occupiedEmails[strings.ToLower(clean)] = struct{}{}
		}
	}

	newClients := make([]model.Client, 0)
	needRestart := false
	for _, sourceClient := range sourceClients {
		originalEmail := strings.TrimSpace(sourceClient.Email)
		if originalEmail == "" {
			continue
		}
		if len(allowedEmails) > 0 {
			if _, ok := allowedEmails[strings.ToLower(originalEmail)]; !ok {
				continue
			}
		}

		if sourceClient.SubID == "" {
			newSubID := uuid.NewString()
			subNeedRestart, subErr := s.writeBackClientSubID(sourceInbound.Id, sourceInbound.Protocol, sourceClient, newSubID)
			if subErr != nil {
				result.Errors = append(result.Errors, fmt.Sprintf("%s: failed to write source subId: %v", originalEmail, subErr))
				continue
			}
			if subNeedRestart {
				needRestart = true
			}
			sourceClient.SubID = newSubID
		}

		targetEmail := s.nextAvailableCopiedEmail(originalEmail, targetInboundID, occupiedEmails)
		targetClient, buildErr := s.buildTargetClientFromSource(sourceClient, targetInbound, targetEmail, flow)
		if buildErr != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", originalEmail, buildErr))
			continue
		}
		newClients = append(newClients, targetClient)
		result.Added = append(result.Added, targetEmail)
	}

	if len(newClients) == 0 {
		return result, needRestart, nil
	}

	// #nosec G117 -- Xray client settings must include protocol credential fields in trusted config JSON.
	settingsPayload, err := json.Marshal(map[string][]model.Client{
		"clients": newClients,
	})
	if err != nil {
		return result, needRestart, err
	}

	addNeedRestart, err := s.AddInboundClient(&model.Inbound{
		Id:       targetInboundID,
		Settings: string(settingsPayload),
	})
	if err != nil {
		return result, needRestart, err
	}
	if addNeedRestart {
		needRestart = true
	}

	return result, needRestart, nil
}

func (s *InboundService) checkEmailConflictForUpdate(oldInbound *model.Inbound, newInbound *model.Inbound) (string, error) {
	newClients, err := s.GetClients(newInbound)
	if err != nil {
		return "", err
	}
	oldClients, err := s.GetClients(oldInbound)
	if err != nil {
		return "", err
	}
	oldEmails := make(map[string]struct{}, len(oldClients))
	for _, c := range oldClients {
		if c.Email != "" {
			oldEmails[c.Email] = struct{}{}
		}
	}
	allEmails, err := s.getAllEmails()
	if err != nil {
		return "", err
	}
	allSet := make(map[string]struct{}, len(allEmails))
	for _, e := range allEmails {
		if e != "" {
			allSet[e] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(newClients))
	for _, c := range newClients {
		if c.Email == "" {
			continue
		}
		if _, dup := seen[c.Email]; dup {
			return c.Email, nil
		}
		seen[c.Email] = struct{}{}
		if _, wasInOld := oldEmails[c.Email]; !wasInOld {
			if _, existsElsewhere := allSet[c.Email]; existsElsewhere {
				return c.Email, nil
			}
		}
	}
	return "", nil
}

func (s *InboundService) DelInboundClient(inboundId int, clientId string) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()

	oldInbound, err := s.GetInbound(inboundId)
	if err != nil {
		logger.Error("Load Old Data Error")
		return false, err
	}
	var settings map[string]any
	var interfaceClients []any
	settings, interfaceClients, err = parseInboundSettingsEntry(oldInbound.Settings)
	if err != nil {
		return false, err
	}

	email := ""
	client_key := "id"
	switch oldInbound.Protocol {
	case "trojan":
		client_key = "password"
	case "shadowsocks":
		client_key = "email"
	case "hysteria", "hysteria2":
		client_key = "auth"
	}

	var newClients []any
	needApiDel := false
	found := false
	for _, client := range interfaceClients {
		c, ok := client.(map[string]any)
		if !ok {
			newClients = append(newClients, client)
			continue
		}
		cID, _ := c[client_key].(string)
		if cID == clientId {
			found = true
			email, _ = c["email"].(string)
			needApiDel, _ = c["enable"].(bool)
		} else {
			newClients = append(newClients, client)
		}
	}

	if !found {
		return false, common.NewError("client not found in inbound")
	}
	if len(newClients) == 0 {
		return false, common.NewError("no client remained in Inbound")
	}

	settings["clients"] = newClients
	newSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)

	db := database.GetDB()
	needRestart := false
	notDepleted := false

	err = db.Transaction(func(tx *gorm.DB) error {
		if len(email) > 0 {
			if err := s.DelClientIPs(tx, email); err != nil {
				logger.Error("Error in delete client IPs")
				return err
			}
			var err error
			notDepleted, err = s.inbounds().IsClientTrafficEnabledByEmail(tx, email)
			if err != nil {
				logger.Error("Get stats error")
				return err
			}
			if err := s.DelClientStat(tx, email); err != nil {
				logger.Error("Delete stats Data Error")
				return err
			}
		}
		return s.inbounds().SaveInbound(tx, oldInbound)
	})
	if err != nil {
		return false, err
	}

	if len(email) > 0 && needApiDel && notDepleted {
		withXrayAPISyncLock(func() {
			if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
				logger.Debug("Unable to init xray api:", err1)
				needRestart = true
			} else {
				err1 := s.xrayApi.RemoveUser(oldInbound.Tag, email)
				if err1 == nil {
					logger.Debug("Client deleted by api:", email)
					needRestart = false
				} else {
					if strings.Contains(err1.Error(), fmt.Sprintf("User %s not found.", email)) {
						logger.Debug("User is already deleted. Nothing to do more...")
					} else {
						logger.Debug("Error in deleting client by api:", err1)
						needRestart = true
					}
				}
				s.xrayApi.Close()
			}
		})
	}
	return needRestart, nil
}

func (s *InboundService) UpdateInboundClient(data *model.Inbound, clientId string) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	if data == nil || data.Id <= 0 {
		return false, errors.New("inbound ID is required")
	}
	var interfaceClients []any
	var err error
	_, interfaceClients, err = parseInboundSettingsEntry(data.Settings)
	if err != nil {
		return false, err
	}

	oldInbound, err := s.GetInbound(data.Id)
	if err != nil {
		return false, err
	}
	if data.Revision != "" && data.Revision != oldInbound.Revision {
		return false, ErrInboundConflict
	}
	if oldInbound.Protocol == model.Shadowsocks {
		normalizeShadowsocksClientEntries(shadowsocksMethodFromSettings(oldInbound.Settings), interfaceClients)
		normalizedPayload, err := json.Marshal(map[string][]any{"clients": interfaceClients})
		if err != nil {
			return false, err
		}
		data.Settings = string(normalizedPayload)
	}

	clients, err := s.GetClients(data)
	if err != nil {
		return false, err
	}
	if len(clients) == 0 {
		return false, common.NewError("empty client ID")
	}
	if err := validateInboundProtocolClients(oldInbound.Protocol, oldInbound.Settings, oldInbound.StreamSettings, clients); err != nil {
		return false, err
	}

	oldClients, err := s.GetClients(oldInbound)
	if err != nil {
		return false, err
	}

	oldEmail := ""
	newClientId := ""
	clientIndex := -1
	for index, oldClient := range oldClients {
		oldClientId := ""
		switch oldInbound.Protocol {
		case "trojan":
			oldClientId = oldClient.Password
			newClientId = clients[0].Password
		case "shadowsocks":
			oldClientId = oldClient.Email
			newClientId = clients[0].Email
		case "hysteria", "hysteria2":
			oldClientId = oldClient.Auth
			newClientId = clients[0].Auth
		default:
			oldClientId = oldClient.ID
			newClientId = clients[0].ID
		}
		if clientId == oldClientId {
			oldEmail = oldClient.Email
			clientIndex = index
			break
		}
	}

	// Validate new client ID
	if newClientId == "" || clientIndex == -1 {
		return false, common.NewError("empty client ID")
	}

	if len(clients[0].Email) > 0 && clients[0].Email != oldEmail {
		existEmail, err := s.checkEmailsExistForClients(clients)
		if err != nil {
			return false, err
		}
		if existEmail != "" {
			return false, common.NewError("Duplicate email:", existEmail)
		}
	}

	var oldSettings map[string]any
	var settingsClients []any
	oldSettings, settingsClients, err = parseInboundSettingsEntry(oldInbound.Settings)
	if err != nil {
		return false, err
	}
	// Preserve created_at and set updated_at for the replacing client
	var preservedCreated any
	if clientIndex >= 0 && clientIndex < len(settingsClients) {
		if oldMap, ok := settingsClients[clientIndex].(map[string]any); ok {
			if v, ok2 := oldMap["created_at"]; ok2 {
				preservedCreated = v
			}
		}
	}
	if len(interfaceClients) > 0 {
		if newMap, ok := interfaceClients[0].(map[string]any); ok {
			// A single-account form replaces all model.Client fields, including
			// optional values it clears by omission. Keep unrepresented Xray
			// extensions unless the request explicitly supplies a replacement.
			if oldMap, ok := settingsClients[clientIndex].(map[string]any); ok {
				for key, value := range oldMap {
					if isClientFormField(key) {
						continue
					}
					if _, provided := newMap[key]; !provided {
						newMap[key] = value
					}
				}
			}
			if preservedCreated == nil {
				preservedCreated = time.Now().Unix() * 1000
			}
			newMap["created_at"] = preservedCreated
			newMap["updated_at"] = time.Now().Unix() * 1000
			interfaceClients[0] = newMap
		}
	}
	settingsClients[clientIndex] = interfaceClients[0]
	oldSettings["clients"] = settingsClients
	if oldInbound.Protocol == model.Shadowsocks {
		normalizeShadowsocksSettingsMap(oldSettings)
	}

	newSettings, err := json.MarshalIndent(oldSettings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if len(clients[0].Email) > 0 {
			if len(oldEmail) > 0 {
				if err := s.UpdateClientStat(tx, oldEmail, &clients[0]); err != nil {
					return err
				}
				if err := s.UpdateClientIPs(tx, oldEmail, clients[0].Email); err != nil {
					return err
				}
			} else if err := s.AddClientStat(tx, data.Id, &clients[0]); err != nil {
				return err
			}
		} else {
			if err := s.DelClientStat(tx, oldEmail); err != nil {
				return err
			}
			if err := s.DelClientIPs(tx, oldEmail); err != nil {
				return err
			}
		}
		return s.inbounds().SaveInbound(tx, oldInbound)
	})
	if err != nil {
		return false, err
	}
	if !oldInbound.Enable {
		return false, nil
	}
	active := clients[0].Enable
	if active && clients[0].Email != "" {
		stat, err := s.inbounds().GetClientTrafficByEmail(clients[0].Email)
		if err != nil || stat == nil || stat.InboundId != oldInbound.Id {
			return true, nil
		}
		active = clientTrafficActive(*stat, time.Now().UnixMilli())
	}
	reloadAccount := active && clientNeedsReload(interfaceClients[0])
	needRestart := false
	if len(oldEmail) > 0 {
		withXrayAPISyncLock(func() {
			if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
				logger.Debug("Unable to init xray api:", err1)
				needRestart = true
			} else {
				defer s.xrayApi.Close()
			}
			if oldClients[clientIndex].Enable && !needRestart {
				err1 := s.xrayApi.RemoveUser(oldInbound.Tag, oldEmail)
				if err1 == nil {
					logger.Debug("Old client deleted by api:", oldEmail)
				} else {
					if strings.Contains(err1.Error(), fmt.Sprintf("User %s not found.", oldEmail)) {
						logger.Debug("User is already deleted. Nothing to do more...")
					} else {
						logger.Debug("Error in deleting client by api:", err1)
						needRestart = true
					}
				}
			}
			if active && !needRestart && !reloadAccount {
				cipher := ""
				if oldInbound.Protocol == "shadowsocks" {
					cipher, _ = oldSettings["method"].(string)
				}
				err1 := s.xrayApi.AddUser(xrayRuntimeProtocol(oldInbound.Protocol), oldInbound.Tag, map[string]any{
					"email":    clients[0].Email,
					"id":       clients[0].ID,
					"security": clients[0].Security,
					"flow":     clients[0].Flow,
					"auth":     clients[0].Auth,
					"password": clients[0].Password,
					"cipher":   cipher,
				})
				if err1 == nil {
					logger.Debug("Client edited by api:", clients[0].Email)
				} else {
					logger.Debug("Error in adding client by api:", err1)
					needRestart = true
				}
			}
		})
	} else {
		logger.Debug("Client old email not found")
		needRestart = true
	}
	return needRestart || reloadAccount, nil
}

func (s *InboundService) AddTraffic(inboundTraffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic) (error, bool) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.addTrafficLocked(inboundTraffics, clientTraffics)
}

func (s *InboundService) addTrafficLocked(inboundTraffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic) (error, bool) {
	var needRestart bool
	var runtimeMutationAttempted bool
	var renewedClients int64
	var disabledClients int64
	var disabledInbounds int64

	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := s.addInboundTraffic(tx, inboundTraffics); err != nil {
			return fmt.Errorf("add inbound traffic: %w", err)
		}
		if err := s.addClientTraffic(tx, clientTraffics); err != nil {
			return fmt.Errorf("add client traffic: %w", err)
		}

		stepRestart, count, err := s.autoRenewClientsTracked(tx, &runtimeMutationAttempted)
		needRestart = needRestart || stepRestart
		if err != nil {
			return fmt.Errorf("renew clients: %w", err)
		}
		renewedClients = count

		stepRestart, count, err = s.disableInvalidClientsTracked(tx, &runtimeMutationAttempted)
		needRestart = needRestart || stepRestart
		if err != nil {
			return fmt.Errorf("disable invalid clients: %w", err)
		}
		disabledClients = count

		stepRestart, count, err = s.disableInvalidInboundsTracked(tx, &runtimeMutationAttempted)
		needRestart = needRestart || stepRestart
		if err != nil {
			return fmt.Errorf("disable invalid inbounds: %w", err)
		}
		disabledInbounds = count
		return nil
	})
	if err != nil {
		if runtimeMutationAttempted {
			needRestart = true
		}
		return err, needRestart
	}

	if renewedClients > 0 {
		logger.Debugf("%v clients renewed", renewedClients)
	}
	if disabledClients > 0 {
		logger.Debugf("%v clients disabled", disabledClients)
	}
	if disabledInbounds > 0 {
		logger.Debugf("%v inbounds disabled", disabledInbounds)
	}
	return nil, needRestart
}

func (s *InboundService) addInboundTraffic(tx *gorm.DB, traffics []*xray.Traffic) error {
	if len(traffics) == 0 {
		return nil
	}

	var err error

	for _, traffic := range traffics {
		if traffic.IsInbound {
			err = s.inbounds().AddInboundTrafficByTag(tx, traffic.Tag, traffic.Up, traffic.Down)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *InboundService) addClientTraffic(tx *gorm.DB, traffics []*xray.ClientTraffic) (err error) {
	if len(traffics) == 0 {
		// Empty onlineUsers
		if p := currentXrayProcess(); p != nil {
			p.SetOnlineClients(make([]string, 0))
		}
		return nil
	}

	onlineClients := make([]string, 0)

	emails := make([]string, 0, len(traffics))
	deltas := make(map[string]xray.ClientTraffic, len(traffics))
	for _, traffic := range traffics {
		delta, exists := deltas[traffic.Email]
		if !exists {
			emails = append(emails, traffic.Email)
		}
		delta.Up += traffic.Up
		delta.Down += traffic.Down
		deltas[traffic.Email] = delta
	}
	dbClientTraffics, err := s.inbounds().ListClientTrafficsByEmailsTx(tx, emails)
	if err != nil {
		return err
	}

	// Avoid empty slice error
	if len(dbClientTraffics) == 0 {
		return nil
	}

	dbClientTraffics, err = s.adjustTraffics(tx, dbClientTraffics)
	if err != nil {
		return err
	}

	now := time.Now().UnixMilli()
	for _, row := range dbClientTraffics {
		delta := deltas[row.Email]
		row.Up += delta.Up
		row.Down += delta.Down
		row.AllTime += delta.Up + delta.Down
		if delta.Up+delta.Down > 0 {
			onlineClients = append(onlineClients, row.Email)
			row.LastOnline = now
		}
	}

	err = s.inbounds().SaveClientTraffics(tx, dbClientTraffics)
	if err != nil {
		logger.Warning("AddClientTraffic update data ", err)
		return err
	}

	// Set onlineUsers after the database update succeeds.
	if p := currentXrayProcess(); p != nil {
		p.SetOnlineClients(onlineClients)
	}

	return nil
}

func jsonToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case json.Number:
		parsed, err := n.Int64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func (s *InboundService) adjustTraffics(tx *gorm.DB, dbClientTraffics []*xray.ClientTraffic) ([]*xray.ClientTraffic, error) {
	inboundIds := make([]int, 0, len(dbClientTraffics))
	for _, dbClientTraffic := range dbClientTraffics {
		if dbClientTraffic.ExpiryTime < 0 {
			inboundIds = append(inboundIds, dbClientTraffic.InboundId)
		}
	}

	if len(inboundIds) > 0 {
		inbounds, err := s.inbounds().ListInboundsByIDs(tx, inboundIds)
		if err != nil {
			return nil, err
		}
		for inbound_index := range inbounds {
			settings := map[string]any{}
			if err := decodeInboundJSON(inbounds[inbound_index].Settings, &settings); err != nil {
				return nil, err
			}
			clients, ok := settings["clients"].([]any)
			if ok {
				newClients := make([]any, 0, len(clients))
				for client_index := range clients {
					c, ok := clients[client_index].(map[string]any)
					if !ok {
						newClients = append(newClients, clients[client_index])
						continue
					}
					cEmail, _ := c["email"].(string)
					for traffic_index := range dbClientTraffics {
						if dbClientTraffics[traffic_index].ExpiryTime < 0 && cEmail == dbClientTraffics[traffic_index].Email {
							oldExpiryTime, _ := jsonToInt64(c["expiryTime"])
							newExpiryTime := (time.Now().Unix() * 1000) - oldExpiryTime
							c["expiryTime"] = newExpiryTime
							c["updated_at"] = time.Now().Unix() * 1000
							dbClientTraffics[traffic_index].ExpiryTime = newExpiryTime
							break
						}
					}
					// Backfill created_at and updated_at
					if _, ok := c["created_at"]; !ok {
						c["created_at"] = time.Now().Unix() * 1000
					}
					c["updated_at"] = time.Now().Unix() * 1000
					newClients = append(newClients, any(c))
				}
				settings["clients"] = newClients
				modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
				if err != nil {
					return nil, err
				}

				inbounds[inbound_index].Settings = string(modifiedSettings)
			}
		}
		err = s.inbounds().SaveInbounds(tx, inbounds)
		if err != nil {
			logger.Warning("AddClientTraffic update inbounds ", err)
			return nil, err
		}
	}

	return dbClientTraffics, nil
}

func (s *InboundService) autoRenewClients(tx *gorm.DB) (bool, int64, error) {
	return s.autoRenewClientsTracked(tx, nil)
}

func (s *InboundService) autoRenewClientsTracked(tx *gorm.DB, runtimeMutationAttempted *bool) (bool, int64, error) {
	// check for time expired
	now := time.Now().Unix() * 1000
	var err, err1 error

	traffics, err := s.inbounds().ListRenewableClientTraffics(tx, now)
	if err != nil {
		return false, 0, err
	}
	// return if there is no client to renew
	if len(traffics) == 0 {
		return false, 0, nil
	}

	var inbound_ids []int
	var inbounds []*model.Inbound
	needRestart := false
	var clientsToAdd []struct {
		protocol string
		tag      string
		client   map[string]any
	}

	for _, traffic := range traffics {
		inbound_ids = append(inbound_ids, traffic.InboundId)
	}
	inbounds, err = s.inbounds().ListInboundsByIDs(tx, inbound_ids)
	if err != nil {
		return false, 0, err
	}
	for inbound_index := range inbounds {
		settings := map[string]any{}
		if err := decodeInboundJSON(inbounds[inbound_index].Settings, &settings); err != nil {
			return false, 0, err
		}
		clients, ok := settings["clients"].([]any)
		if !ok {
			continue
		}
		ssMethod, _ := settings["method"].(string)
		for client_index := range clients {
			c, ok := clients[client_index].(map[string]any)
			if !ok {
				continue
			}
			cEmail, _ := c["email"].(string)
			for traffic_index, traffic := range traffics {
				if traffic.Email == cEmail {
					newExpiryTime := traffic.ExpiryTime
					for newExpiryTime <= now {
						newExpiryTime += (int64(traffic.Reset) * 86400000)
					}
					c["expiryTime"] = newExpiryTime
					traffics[traffic_index].ExpiryTime = newExpiryTime
					traffics[traffic_index].Down = 0
					traffics[traffic_index].Up = 0
					clientEnabled, _ := c["enable"].(bool)
					if clientEnabled {
						traffics[traffic_index].Enable = true
						// An already-enabled row may have been excluded by the
						// runtime expiry filter. Reconcile even in that case.
						if !inbounds[inbound_index].Enable {
							break
						}
						if clientNeedsReload(c) {
							needRestart = true
							break
						}
						apiClient := make(map[string]any, len(c)+1)
						for k, v := range c {
							apiClient[k] = v
						}
						if inbounds[inbound_index].Protocol == model.Shadowsocks {
							apiClient["cipher"] = ssMethod
						}
						clientsToAdd = append(clientsToAdd,
							struct {
								protocol string
								tag      string
								client   map[string]any
							}{
								protocol: xrayRuntimeProtocol(inbounds[inbound_index].Protocol),
								tag:      inbounds[inbound_index].Tag,
								client:   apiClient,
							})
					}
					clients[client_index] = any(c)
					break
				}
			}
		}
		settings["clients"] = clients
		newSettings, err := json.MarshalIndent(settings, "", "  ")
		if err != nil {
			return false, 0, err
		}
		inbounds[inbound_index].Settings = string(newSettings)
	}
	err = s.inbounds().SaveInbounds(tx, inbounds)
	if err != nil {
		return false, 0, err
	}
	err = s.inbounds().SaveClientTraffics(tx, traffics)
	if err != nil {
		return false, 0, err
	}
	if p := currentXrayProcess(); p != nil && len(clientsToAdd) > 0 {
		withXrayAPISyncLock(func() {
			err1 = s.xrayApi.Init(currentXrayAPIPort())
			if err1 != nil {
				needRestart = true
				return
			}
			defer s.xrayApi.Close()
			for _, clientToAdd := range clientsToAdd {
				if runtimeMutationAttempted != nil {
					*runtimeMutationAttempted = true
				}
				err1 = s.xrayApi.AddUser(clientToAdd.protocol, clientToAdd.tag, clientToAdd.client)
				if err1 != nil {
					needRestart = true
				}
			}
		})
	}
	return needRestart && currentXrayProcess() != nil, int64(len(traffics)), nil
}

func (s *InboundService) disableInvalidInbounds(tx *gorm.DB) (bool, int64, error) {
	return s.disableInvalidInboundsTracked(tx, nil)
}

func (s *InboundService) disableInvalidInboundsTracked(tx *gorm.DB, runtimeMutationAttempted *bool) (bool, int64, error) {
	now := time.Now().Unix() * 1000
	needRestart := false

	if p := currentXrayProcess(); p != nil {
		listeners, err := s.inbounds().ListInvalidInboundListeners(tx, now)
		if err != nil {
			return false, 0, err
		}
		var tags []string
		for i := range listeners {
			if shouldRemoveRuntimeInbound(&listeners[i]) {
				tags = append(tags, listeners[i].Tag)
			}
		}
		withXrayAPISyncLock(func() {
			if len(tags) == 0 {
				return
			}
			if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
				logger.Debug("Unable to init xray api:", err1)
				needRestart = true
			} else {
				defer s.xrayApi.Close()
				for _, tag := range tags {
					if runtimeMutationAttempted != nil {
						*runtimeMutationAttempted = true
					}
					err1 := s.xrayApi.DelInbound(tag)
					if err1 == nil {
						logger.Debug("Inbound disabled by api:", tag)
					} else {
						logger.Debug("Error in disabling inbound by api:", err1)
						needRestart = true
					}
				}
			}
		})
	}

	count, err := s.inbounds().DisableInvalidInbounds(tx, now)
	return needRestart, count, err
}

func (s *InboundService) disableInvalidClients(tx *gorm.DB) (bool, int64, error) {
	return s.disableInvalidClientsTracked(tx, nil)
}

func (s *InboundService) disableInvalidClientsTracked(tx *gorm.DB, runtimeMutationAttempted *bool) (bool, int64, error) {
	now := time.Now().Unix() * 1000
	needRestart := false

	if p := currentXrayProcess(); p != nil {
		results, err := s.inbounds().ListInvalidClientTrafficTargets(tx, now)
		if err != nil {
			return false, 0, err
		}
		withXrayAPISyncLock(func() {
			if len(results) == 0 {
				return
			}
			if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
				logger.Debug("Unable to init xray api:", err1)
				needRestart = true
			} else {
				defer s.xrayApi.Close()
				for _, result := range results {
					if runtimeMutationAttempted != nil {
						*runtimeMutationAttempted = true
					}
					err1 := s.xrayApi.RemoveUser(result.Tag, result.Email)
					if err1 == nil {
						logger.Debug("Client disabled by api:", result.Email)
					} else if strings.Contains(err1.Error(), fmt.Sprintf("User %s not found.", result.Email)) {
						logger.Debug("User is already disabled. Nothing to do more...")
					} else {
						logger.Debug("Error in disabling client by api:", err1)
						needRestart = true
					}
				}
			}
		})
	}
	count, err := s.inbounds().DisableInvalidClientTraffics(tx, now)
	return needRestart, count, err
}

func (s *InboundService) GetInboundTags() (string, error) {
	inboundTags, err := s.inbounds().ListTags()
	if err != nil && err != gorm.ErrRecordNotFound {
		return "", err
	}
	tags, _ := json.Marshal(inboundTags)
	return string(tags), nil
}

func (s *InboundService) MigrationRemoveOrphanedTraffics() {
	_ = s.inbounds().DeleteOrphanedClientTraffics()
}

func (s *InboundService) AddClientStat(tx *gorm.DB, inboundId int, client *model.Client) error {
	clientTraffic := xray.ClientTraffic{}
	clientTraffic.InboundId = inboundId
	clientTraffic.Email = client.Email
	clientTraffic.Total = client.TotalGB
	clientTraffic.ExpiryTime = client.ExpiryTime
	clientTraffic.Enable = client.Enable
	clientTraffic.Up = 0
	clientTraffic.Down = 0
	clientTraffic.Reset = client.Reset
	return s.inbounds().CreateClientTraffic(tx, &clientTraffic)
}

func (s *InboundService) UpdateClientStat(tx *gorm.DB, email string, client *model.Client) error {
	return s.inbounds().UpdateClientTrafficByEmail(tx, email, client)
}

func (s *InboundService) UpdateClientIPs(tx *gorm.DB, oldEmail string, newEmail string) error {
	return s.inbounds().UpdateInboundClientIPs(tx, oldEmail, newEmail)
}

func (s *InboundService) DelClientStat(tx *gorm.DB, email string) error {
	return s.inbounds().DeleteClientTrafficByEmail(tx, email)
}

func (s *InboundService) DelClientIPs(tx *gorm.DB, email string) error {
	return s.inbounds().DeleteInboundClientIPsByEmail(tx, email)
}

func (s *InboundService) GetClientInboundByTrafficID(trafficId int) (traffic *xray.ClientTraffic, inbound *model.Inbound, err error) {
	traffic, err = s.inbounds().GetClientTrafficByID(trafficId)
	if err != nil {
		logger.Warningf("Error retrieving ClientTraffic with trafficId %d: %v", trafficId, err)
		return nil, nil, err
	}
	if traffic != nil {
		inbound, err = s.GetInbound(traffic.InboundId)
		return traffic, inbound, err
	}
	return nil, nil, nil
}

func (s *InboundService) GetClientInboundByEmail(email string) (traffic *xray.ClientTraffic, inbound *model.Inbound, err error) {
	traffic, err = s.inbounds().GetClientTrafficByEmail(email)
	if err != nil {
		logger.Warningf("Error retrieving ClientTraffic with email %s: %v", email, err)
		return nil, nil, err
	}
	if traffic != nil {
		inbound, err = s.GetInbound(traffic.InboundId)
		return traffic, inbound, err
	}
	return nil, nil, nil
}

func (s *InboundService) GetClientByEmail(clientEmail string) (*xray.ClientTraffic, *model.Client, error) {
	traffic, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return nil, nil, err
	}
	if inbound == nil {
		return nil, nil, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	clients, err := s.GetClients(inbound)
	if err != nil {
		return nil, nil, err
	}

	for _, client := range clients {
		if client.Email == clientEmail {
			return traffic, &client, nil
		}
	}

	return nil, nil, common.NewError("Client Not Found In Inbound For Email:", clientEmail)
}

func (s *InboundService) SetClientTelegramUserID(trafficId int, tgId int64) (bool, error) {
	traffic, inbound, err := s.GetClientInboundByTrafficID(trafficId)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Traffic ID:", trafficId)
	}

	clientEmail := traffic.Email

	oldClients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}

	clientId := s.getClientPrimaryKeyByEmail(inbound.Protocol, oldClients, clientEmail)

	if len(clientId) == 0 {
		return false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = decodeInboundJSON(inbound.Settings, &settings)
	if err != nil {
		return false, err
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return false, common.NewError("invalid clients format in inbound settings")
	}
	var newClients []any
	for client_index := range clients {
		c, ok := clients[client_index].(map[string]any)
		if !ok {
			continue
		}
		if c["email"] == clientEmail {
			c["tgId"] = tgId
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	inbound.Settings = string(modifiedSettings)
	needRestart, err := s.UpdateInboundClient(inbound, clientId)
	return needRestart, err
}

func (s *InboundService) checkIsEnabledByEmail(clientEmail string) (bool, error) {
	_, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	clients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}

	isEnable := false

	for _, client := range clients {
		if client.Email == clientEmail {
			isEnable = client.Enable
			break
		}
	}

	return isEnable, err
}

func (s *InboundService) ToggleClientEnableByEmail(clientEmail string) (bool, bool, error) {
	_, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, false, err
	}
	if inbound == nil {
		return false, false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	oldClients, err := s.GetClients(inbound)
	if err != nil {
		return false, false, err
	}

	clientId := s.getClientPrimaryKeyByEmail(inbound.Protocol, oldClients, clientEmail)
	clientOldEnabled := false

	for _, oldClient := range oldClients {
		if oldClient.Email == clientEmail {
			clientOldEnabled = oldClient.Enable
			break
		}
	}

	if len(clientId) == 0 {
		return false, false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = decodeInboundJSON(inbound.Settings, &settings)
	if err != nil {
		return false, false, err
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return false, false, common.NewError("invalid clients format in inbound settings")
	}
	var newClients []any
	for client_index := range clients {
		c, ok := clients[client_index].(map[string]any)
		if !ok {
			continue
		}
		if c["email"] == clientEmail {
			c["enable"] = !clientOldEnabled
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, false, err
	}
	inbound.Settings = string(modifiedSettings)

	needRestart, err := s.UpdateInboundClient(inbound, clientId)
	if err != nil {
		return false, needRestart, err
	}

	return !clientOldEnabled, needRestart, nil
}

// SetClientEnableByEmail sets client enable state to desired value; returns (changed, needRestart, error)
func (s *InboundService) SetClientEnableByEmail(clientEmail string, enable bool) (bool, bool, error) {
	current, err := s.checkIsEnabledByEmail(clientEmail)
	if err != nil {
		return false, false, err
	}
	if current == enable {
		return false, false, nil
	}
	newEnabled, needRestart, err := s.ToggleClientEnableByEmail(clientEmail)
	if err != nil {
		return false, needRestart, err
	}
	return newEnabled == enable, needRestart, nil
}

func (s *InboundService) ResetClientIpLimitByEmail(clientEmail string, count int) (bool, error) {
	_, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	oldClients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}

	clientId := s.getClientPrimaryKeyByEmail(inbound.Protocol, oldClients, clientEmail)

	if len(clientId) == 0 {
		return false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = decodeInboundJSON(inbound.Settings, &settings)
	if err != nil {
		return false, err
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return false, common.NewError("invalid clients format in inbound settings")
	}
	var newClients []any
	for client_index := range clients {
		c, ok := clients[client_index].(map[string]any)
		if !ok {
			continue
		}
		if c["email"] == clientEmail {
			c["limitIp"] = count
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	inbound.Settings = string(modifiedSettings)
	needRestart, err := s.UpdateInboundClient(inbound, clientId)
	return needRestart, err
}

func (s *InboundService) ResetClientExpiryTimeByEmail(clientEmail string, expiry_time int64) (bool, error) {
	_, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	oldClients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}

	clientId := s.getClientPrimaryKeyByEmail(inbound.Protocol, oldClients, clientEmail)

	if len(clientId) == 0 {
		return false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = decodeInboundJSON(inbound.Settings, &settings)
	if err != nil {
		return false, err
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return false, common.NewError("invalid clients format in inbound settings")
	}
	var newClients []any
	for client_index := range clients {
		c, ok := clients[client_index].(map[string]any)
		if !ok {
			continue
		}
		if c["email"] == clientEmail {
			c["expiryTime"] = expiry_time
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	inbound.Settings = string(modifiedSettings)
	needRestart, err := s.UpdateInboundClient(inbound, clientId)
	return needRestart, err
}

func (s *InboundService) ResetClientTrafficLimitByEmail(clientEmail string, totalGB int) (bool, error) {
	if totalGB < 0 {
		return false, common.NewError("totalGB must be >= 0")
	}
	_, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	oldClients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}

	clientId := s.getClientPrimaryKeyByEmail(inbound.Protocol, oldClients, clientEmail)

	if len(clientId) == 0 {
		return false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = decodeInboundJSON(inbound.Settings, &settings)
	if err != nil {
		return false, err
	}
	clients, ok := settings["clients"].([]any)
	if !ok {
		return false, common.NewError("invalid clients format in inbound settings")
	}
	var newClients []any
	for client_index := range clients {
		c, ok := clients[client_index].(map[string]any)
		if !ok {
			continue
		}
		if c["email"] == clientEmail {
			c["totalGB"] = int64(totalGB) * 1024 * 1024 * 1024
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	inbound.Settings = string(modifiedSettings)
	needRestart, err := s.UpdateInboundClient(inbound, clientId)
	return needRestart, err
}

func (s *InboundService) ResetClientTrafficByEmail(clientEmail string) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.inbounds().ResetClientTrafficByEmail(clientEmail)
}

func (s *InboundService) ResetClientTraffic(id int, clientEmail string) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	needRestart := false

	traffic, inbound, err := s.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if traffic == nil || inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}
	if id > 0 && traffic.InboundId != id {
		return false, common.NewError("client does not belong to inbound:", id)
	}

	nowMs := time.Now().UnixMilli()
	canEnableTraffic := true
	clients, err := s.GetClients(inbound)
	if err != nil {
		return false, err
	}
	for _, client := range clients {
		if client.Email == clientEmail {
			if client.ExpiryTime > 0 && client.ExpiryTime <= nowMs {
				canEnableTraffic = traffic.Enable
			}
			if !traffic.Enable && client.Enable && canEnableTraffic {
				_, rawClients, parseErr := parseInboundSettingsEntry(inbound.Settings)
				if parseErr != nil {
					return false, parseErr
				}
				for _, raw := range rawClients {
					if entry, ok := raw.(map[string]any); ok && entry["email"] == clientEmail && clientNeedsReload(entry) {
						needRestart = true
						break
					}
				}
				if needRestart {
					break
				}
				withXrayAPISyncLock(func() {
					if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
						logger.Debug("Unable to init xray api:", err1)
						needRestart = true
					} else {
						defer s.xrayApi.Close()
						cipher := ""
						if string(inbound.Protocol) == "shadowsocks" {
							var oldSettings map[string]any
							err = json.Unmarshal([]byte(inbound.Settings), &oldSettings)
							if err != nil {
								needRestart = true
								return
							}
							cipher, _ = oldSettings["method"].(string)
						}
						err1 := s.xrayApi.AddUser(xrayRuntimeProtocol(inbound.Protocol), inbound.Tag, map[string]any{
							"email":    client.Email,
							"id":       client.ID,
							"auth":     client.Auth,
							"security": client.Security,
							"flow":     client.Flow,
							"password": client.Password,
							"cipher":   cipher,
						})
						if err1 == nil {
							logger.Debug("Client enabled due to reset traffic:", clientEmail)
						} else {
							logger.Debug("Error in enabling client by api:", err1)
							needRestart = true
						}
					}
				})
				if err != nil {
					return false, err
				}
			}
			break
		}
	}

	traffic.Up = 0
	traffic.Down = 0
	traffic.Enable = canEnableTraffic

	if err := s.inbounds().SaveClientTraffic(traffic); err != nil {
		return false, err
	}

	return needRestart, nil
}

func (s *InboundService) ResetAllClientTraffics(id int) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.inbounds().ResetAllClientTraffics(id)
}

func (s *InboundService) ResetAllTraffics(userID int) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.inbounds().ResetAllTraffics(userID)
}

func (s *InboundService) ResetUserInboundTraffic(userID, id int) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.inbounds().ResetUserInboundTraffic(userID, id)
}

func (s *InboundService) ResetInboundTraffic(id int) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	return s.inbounds().ResetInboundTraffic(id)
}

func (s *InboundService) DelDepletedClients(id int) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()

	db := database.GetDB()
	now := time.Now().Unix() * 1000
	var reconcile bool
	err := db.Transaction(func(tx *gorm.DB) error {
		depletedClients, err := s.inbounds().ListDepletedClientGroups(tx, id, now)
		if err != nil {
			return err
		}

		for _, depletedClient := range depletedClients {
			inbounds, err := s.inbounds().ListInboundsByIDs(tx, []int{depletedClient.InboundID})
			if err != nil {
				return err
			}
			if len(inbounds) == 0 {
				return gorm.ErrRecordNotFound
			}
			oldInbound := inbounds[0]
			var oldSettings map[string]any
			if err := decodeInboundJSON(oldInbound.Settings, &oldSettings); err != nil {
				return err
			}

			oldClients, ok := oldSettings["clients"].([]any)
			if !ok {
				continue
			}
			depletedSet := make(map[string]struct{}, len(depletedClient.Emails))
			for _, email := range depletedClient.Emails {
				depletedSet[email] = struct{}{}
			}
			var newClients []any
			for _, client := range oldClients {
				c, ok := client.(map[string]any)
				if !ok {
					newClients = append(newClients, client)
					continue
				}
				cEmail, _ := c["email"].(string)
				if _, isDepleted := depletedSet[cEmail]; !isDepleted {
					newClients = append(newClients, client)
				} else if err := s.DelClientIPs(tx, cEmail); err != nil {
					return err
				}
			}
			if len(newClients) == len(oldClients) {
				continue
			}
			reconcile = reconcile || oldInbound.Enable
			if len(newClients) > 0 {
				oldSettings["clients"] = newClients

				newSettings, err := json.MarshalIndent(oldSettings, "", "  ")
				if err != nil {
					return err
				}

				oldInbound.Settings = string(newSettings)
				if err := s.inbounds().SaveInbound(tx, oldInbound); err != nil {
					return err
				}
			} else {
				// Delete inbound inside the same tx to avoid SQLite lock deadlocks.
				if err := s.delInboundRecordsTx(tx, oldInbound); err != nil {
					return err
				}
			}
		}

		// Delete stats only for truly depleted clients
		return s.inbounds().DeleteDepletedClientTraffics(tx, id, now)
	})
	if err != nil {
		return err
	}

	if reconcile {
		(&XrayService{}).SetToNeedRestart()
	}

	return nil
}

func (s *InboundService) GetClientTrafficTgBot(tgId int64) ([]*xray.ClientTraffic, error) {
	inbounds, err := s.GetAllInbounds()
	if err != nil {
		return nil, err
	}

	var emails []string
	clientByEmail := make(map[string]model.Client)
	for _, inbound := range inbounds {
		clients, err := s.GetClients(inbound)
		if err != nil {
			logger.Errorf("Error retrieving clients for inbound %d: %v", inbound.Id, err)
			continue
		}
		for _, client := range clients {
			if client.TgID == tgId && client.Email != "" {
				clientByEmail[strings.ToLower(client.Email)] = client
				emails = append(emails, client.Email)
			}
		}
	}

	if len(emails) == 0 {
		return nil, nil
	}

	traffics, err := s.inbounds().ListClientTrafficsByEmails(emails)
	if err != nil {
		logger.Errorf("Error retrieving ClientTraffic for emails %v: %v", emails, err)
		return nil, err
	}

	result := make([]*xray.ClientTraffic, 0, len(traffics))
	// Populate UUID and other client data for each traffic record
	for i := range traffics {
		traffic := &traffics[i]
		if client, ok := clientByEmail[strings.ToLower(traffic.Email)]; ok {
			traffic.Enable = traffic.Enable && client.Enable
			traffic.UUID = client.ID
			traffic.SubId = client.SubID
		}
		result = append(result, traffic)
	}

	return result, nil
}

func (s *InboundService) GetClientTrafficByEmail(email string) (traffic *xray.ClientTraffic, err error) {
	// Prefer retrieving along with client to reflect actual enabled state from inbound settings
	t, client, err := s.GetClientByEmail(email)
	if err != nil {
		logger.Warningf("Error retrieving ClientTraffic with email %s: %v", email, err)
		return nil, err
	}
	if t != nil && client != nil {
		t.UUID = client.ID
		t.SubId = client.SubID
		return t, nil
	}
	return nil, nil
}

func (s *InboundService) UpdateClientTrafficByEmail(email string, upload int64, download int64) error {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	err := s.inbounds().UpdateClientTrafficUsageByEmail(email, upload, download)
	if err != nil {
		logger.Warningf("Error updating ClientTraffic with email %s: %v", email, err)
		return err
	}
	return nil
}

func (s *InboundService) GetClientTrafficByID(id string) ([]xray.ClientTraffic, error) {
	traffics, err := s.inbounds().ListClientTrafficsByClientID(id)
	if err != nil {
		logger.Debug(err)
		return nil, err
	}
	// Reconcile enable flag with client settings per email to avoid stale DB value
	for i := range traffics {
		if ct, client, e := s.GetClientByEmail(traffics[i].Email); e == nil && ct != nil && client != nil {
			traffics[i].Enable = ct.Enable && client.Enable
			traffics[i].UUID = client.ID
			traffics[i].SubId = client.SubID
		}
	}
	return traffics, err
}

func (s *InboundService) SearchClientTraffic(query string) (traffic *xray.ClientTraffic, err error) {
	inbound, err := s.inbounds().FindInboundBySettingsContains(query)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Warningf("Inbound settings containing query %s not found: %v", query, err)
			return nil, err
		}
		logger.Errorf("Error searching for inbound settings with query %s: %v", query, err)
		return nil, err
	}
	traffic = &xray.ClientTraffic{}

	traffic.InboundId = inbound.Id

	clients, err := parseInboundClients(inbound.Settings)
	if err != nil {
		logger.Errorf("Error unmarshalling inbound settings for inbound ID %d: %v", inbound.Id, err)
		return nil, err
	}

	for _, client := range clients {
		if (client.ID == query || client.Password == query) && client.Email != "" {
			traffic.Email = client.Email
			break
		}
	}

	if traffic.Email == "" {
		logger.Warningf("No client found with query %s in inbound ID %d", query, inbound.Id)
		return nil, gorm.ErrRecordNotFound
	}

	traffic, err = s.inbounds().GetClientTrafficByEmail(traffic.Email)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			logger.Warningf("ClientTraffic for email %s not found: %v", traffic.Email, err)
			return nil, err
		}
		logger.Errorf("Error retrieving ClientTraffic for email %s: %v", traffic.Email, err)
		return nil, err
	}

	return traffic, nil
}

func (s *InboundService) GetInboundClientIps(clientEmail string) (string, error) {
	InboundClientIps, err := s.inbounds().FindInboundClientIps(clientEmail)
	if err != nil {
		return "", err
	}

	if InboundClientIps.Ips == "" {
		return "", nil
	}

	// Try to parse as new format (with timestamps)
	type IPWithTimestamp struct {
		IP        string `json:"ip"`
		Timestamp int64  `json:"timestamp"`
	}

	var ipsWithTime []IPWithTimestamp
	err = json.Unmarshal([]byte(InboundClientIps.Ips), &ipsWithTime)

	// If successfully parsed as new format, return with timestamps
	if err == nil && len(ipsWithTime) > 0 {
		return InboundClientIps.Ips, nil
	}

	// Otherwise, assume it's old format (simple string array)
	// Try to parse as simple array and convert to new format
	var oldIps []string
	err = json.Unmarshal([]byte(InboundClientIps.Ips), &oldIps)
	if err == nil && len(oldIps) > 0 {
		// Convert old format to new format with current timestamp
		newIpsWithTime := make([]IPWithTimestamp, len(oldIps))
		for i, ip := range oldIps {
			newIpsWithTime[i] = IPWithTimestamp{
				IP:        ip,
				Timestamp: time.Now().Unix(),
			}
		}
		result, _ := json.Marshal(newIpsWithTime)
		return string(result), nil
	}

	// Return as-is if parsing fails
	return InboundClientIps.Ips, nil
}

func (s *InboundService) ClearClientIps(clientEmail string) error {
	err := s.inbounds().ClearInboundClientIps(clientEmail)
	if err != nil {
		return err
	}
	return nil
}

func (s *InboundService) SearchInbounds(query string) ([]*model.Inbound, error) {
	return s.inbounds().SearchByRemark(query)
}

func (s *InboundService) MigrationRequirements() error {
	return database.GetDB().Transaction(s.migrationRequirementsOn)
}

// migrationRequirementsOn applies the historical inbound/client data fixes to
// the supplied transaction. Keeping the transaction injectable allows an
// imported database candidate to be migrated and validated before it replaces
// the active database.
func (s *InboundService) migrationRequirementsOn(tx *gorm.DB) (err error) {
	if tx == nil {
		return fmt.Errorf("migration transaction is nil")
	}

	// Calculate and backfill all_time from up+down for inbounds and clients
	err = tx.Exec(`
		UPDATE inbounds
		SET all_time = IFNULL(up, 0) + IFNULL(down, 0)
		WHERE IFNULL(all_time, 0) = 0 AND (IFNULL(up, 0) + IFNULL(down, 0)) > 0
	`).Error
	if err != nil {
		return
	}
	err = tx.Exec(`
		UPDATE client_traffics
		SET all_time = IFNULL(up, 0) + IFNULL(down, 0)
		WHERE IFNULL(all_time, 0) = 0 AND (IFNULL(up, 0) + IFNULL(down, 0)) > 0
	`).Error

	if err != nil {
		return
	}

	// Fix inbounds based problems
	var inbounds []*model.Inbound
	err = tx.Model(model.Inbound{}).Where("protocol IN (?)", []string{"vmess", "vless", "trojan"}).Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return
	}
	for inbound_index := range inbounds {
		settings := map[string]any{}
		decoder := json.NewDecoder(strings.NewReader(inbounds[inbound_index].Settings))
		decoder.UseNumber()
		err = decoder.Decode(&settings)
		if err != nil {
			return
		}
		if value, exists := settings["clients"]; exists && value == nil {
			settings["clients"] = []any{}
		}
		clients, ok := settings["clients"].([]any)
		if ok {
			// Fix Client configuration problems
			newClients := make([]any, 0, len(clients))
			for client_index := range clients {
				c, ok := clients[client_index].(map[string]any)
				if !ok {
					return fmt.Errorf("inbound %d contains a client with invalid JSON shape", inbounds[inbound_index].Id)
				}

				// Add email='' if it is not exists
				if _, ok := c["email"]; !ok {
					c["email"] = ""
				}

				// Convert string tgId to int64
				if _, ok := c["tgId"]; ok {
					var tgId any = c["tgId"]
					if tgIdStr, ok2 := tgId.(string); ok2 {
						tgIdInt64, err := strconv.ParseInt(strings.ReplaceAll(tgIdStr, " ", ""), 10, 64)
						if err == nil {
							c["tgId"] = tgIdInt64
						}
					}
				}

				// Remove "flow": "xtls-rprx-direct"
				if _, ok := c["flow"]; ok {
					if c["flow"] == "xtls-rprx-direct" {
						c["flow"] = ""
					}
				}
				// Backfill created_at and updated_at
				if _, ok := c["created_at"]; !ok {
					c["created_at"] = time.Now().Unix() * 1000
				}
				if _, ok := c["updated_at"]; !ok {
					c["updated_at"] = c["created_at"]
				}
				newClients = append(newClients, any(c))
			}
			settings["clients"] = newClients
			modifiedSettings, marshalErr := json.MarshalIndent(settings, "", "  ")
			err = marshalErr
			if err != nil {
				return
			}

			inbounds[inbound_index].Settings = string(modifiedSettings)
		}

		// Add client traffic row for all clients which has email
		modelClients, clientsErr := s.GetClients(inbounds[inbound_index])
		err = clientsErr
		if err != nil {
			return
		}
		for _, modelClient := range modelClients {
			if len(modelClient.Email) > 0 {
				var count int64
				err = tx.Model(xray.ClientTraffic{}).Where("email = ?", modelClient.Email).Count(&count).Error
				if err != nil {
					return
				}
				if count == 0 {
					err = s.AddClientStat(tx, inbounds[inbound_index].Id, &modelClient)
					if err != nil {
						return
					}
				}
			}
		}
	}
	err = s.inbounds().SaveInbounds(tx, inbounds)
	if err != nil {
		return
	}

	// Remove orphaned traffics
	err = tx.Where("inbound_id = 0").Delete(xray.ClientTraffic{}).Error
	if err != nil {
		return
	}

	// Migrate old MultiDomain to External Proxy
	var externalProxy []struct {
		Id             int
		Port           int
		StreamSettings []byte
	}
	err = tx.Raw(`select id, port, stream_settings
	from inbounds
	WHERE protocol in ('vmess','vless','trojan')
	  AND json_extract(stream_settings, '$.security') = 'tls'
	  AND json_extract(stream_settings, '$.tlsSettings.settings.domains') IS NOT NULL`).Scan(&externalProxy).Error
	if err != nil {
		return
	}

	for _, ep := range externalProxy {
		var stream map[string]any
		decoder := json.NewDecoder(strings.NewReader(string(ep.StreamSettings)))
		decoder.UseNumber()
		err = decoder.Decode(&stream)
		if err != nil {
			return
		}
		if tlsSettings, ok := stream["tlsSettings"].(map[string]any); ok {
			if settings, ok := tlsSettings["settings"].(map[string]any); ok {
				proxies, mergeErr := mergeLegacyExternalProxies(settings["domains"], stream["externalProxy"], ep.Port)
				if mergeErr != nil {
					return fmt.Errorf("inbound %d: %w", ep.Id, mergeErr)
				}
				stream["externalProxy"] = proxies
				delete(settings, "domains")
			}
		}
		newStream, streamErr := json.MarshalIndent(stream, " ", "  ")
		err = streamErr
		if err != nil {
			return
		}
		err = tx.Model(model.Inbound{}).Where("id = ?", ep.Id).Update("stream_settings", newStream).Error
		if err != nil {
			return
		}
	}

	// Tags are stable identifiers referenced by routing and user templates.
	// Keep legacy listen prefixes rather than renaming only the inbound row.
	return nil
}

// mergeLegacyExternalProxies preserves existing endpoints and unknown fields.
// Only identical JSON entries are deduplicated; different TLS/port choices
// remain distinct. Unsupported shapes fail the enclosing migration transaction.
func mergeLegacyExternalProxies(legacy, existing any, port int) ([]any, error) {
	domains, ok := legacy.([]any)
	if !ok {
		return nil, fmt.Errorf("legacy TLS domains must be an array")
	}
	var proxies []any
	if existing != nil {
		proxies, ok = existing.([]any)
		if !ok {
			return nil, fmt.Errorf("externalProxy must be an array before migrating TLS domains")
		}
	}
	merged := make([]any, 0, len(proxies)+len(domains))
	seen := make(map[string]bool, len(proxies)+len(domains))
	appendUnique := func(value any) error {
		if _, ok := value.(map[string]any); !ok {
			return fmt.Errorf("externalProxy entries must be objects")
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if !seen[string(encoded)] {
			seen[string(encoded)] = true
			merged = append(merged, value)
		}
		return nil
	}
	for _, proxy := range proxies {
		if err := appendUnique(proxy); err != nil {
			return nil, err
		}
	}
	for _, domain := range domains {
		fields, ok := domain.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("legacy TLS domain entries must be objects")
		}
		name, ok := fields["domain"].(string)
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("legacy TLS domain must contain a non-empty string domain")
		}
		proxy := make(map[string]any, len(fields)+2)
		for key, value := range fields {
			proxy[key] = value
		}
		delete(proxy, "domain")
		proxy["dest"], proxy["port"], proxy["forceTls"] = name, port, "same"
		if err := appendUnique(proxy); err != nil {
			return nil, err
		}
	}
	return merged, nil
}

func (s *InboundService) MigrateDB() error {
	return database.GetDB().Transaction(migratePanelDatabase)
}

// migrationRemoveOrphanedClientTrafficsOn removes client traffic rows whose
// email no longer exists in any inbound client list, using the caller's
// transaction so candidate imports can roll back atomically.
func migrationRemoveOrphanedClientTrafficsOn(tx *gorm.DB) error {
	if tx == nil {
		return fmt.Errorf("migration transaction is nil")
	}
	return tx.Exec(`
		DELETE FROM client_traffics
		WHERE email NOT IN (
			SELECT JSON_EXTRACT(client.value, '$.email')
			FROM inbounds,
				JSON_EACH(JSON_EXTRACT(inbounds.settings, '$.clients')) AS client
		)
	`).Error
}

func (s *InboundService) GetOnlineClients() []string {
	if p := currentXrayProcess(); p != nil {
		return p.GetOnlineClients()
	}
	return nil
}

func (s *InboundService) GetClientsLastOnline() (map[string]int64, error) {
	rows, err := s.inbounds().ListClientTrafficsLastOnline()
	if err != nil {
		return nil, err
	}
	result := make(map[string]int64, len(rows))
	for _, r := range rows {
		result[r.Email] = r.LastOnline
	}
	return result, nil
}

func (s *InboundService) FilterAndSortClientEmails(emails []string) ([]string, []string, error) {
	clients, err := s.inbounds().ListClientTrafficsByEmails(emails)
	if err != nil {
		return nil, nil, err
	}

	// Step 2: Sort clients by (Up + Down) descending
	sort.Slice(clients, func(i, j int) bool {
		return (clients[i].Up + clients[i].Down) > (clients[j].Up + clients[j].Down)
	})

	// Step 3: Extract sorted valid emails and track found ones
	validEmails := make([]string, 0, len(clients))
	found := make(map[string]bool)
	for _, client := range clients {
		validEmails = append(validEmails, client.Email)
		found[client.Email] = true
	}

	// Step 4: Identify emails that were not found in the database
	extraEmails := make([]string, 0)
	for _, email := range emails {
		if !found[email] {
			extraEmails = append(extraEmails, email)
		}
	}

	return validEmails, extraEmails, nil
}
func (s *InboundService) DelInboundClientByEmail(inboundId int, email string) (bool, error) {
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()

	oldInbound, err := s.GetInbound(inboundId)
	if err != nil {
		logger.Error("Load Old Data Error")
		return false, err
	}

	var settings map[string]any
	if err := decodeInboundJSON(oldInbound.Settings, &settings); err != nil {
		return false, err
	}

	interfaceClients, ok := settings["clients"].([]any)
	if !ok {
		return false, common.NewError("invalid clients format in inbound settings")
	}

	var newClients []any
	needApiDel := false
	found := false

	for _, client := range interfaceClients {
		c, ok := client.(map[string]any)
		if !ok {
			newClients = append(newClients, client)
			continue
		}
		if cEmail, ok := c["email"].(string); ok && cEmail == email {
			// matched client, drop it
			found = true
			needApiDel, _ = c["enable"].(bool)
		} else {
			newClients = append(newClients, client)
		}
	}

	if !found {
		return false, common.NewError(fmt.Sprintf("client with email %s not found", email))
	}
	if len(newClients) == 0 {
		return false, common.NewError("no client remained in Inbound")
	}

	settings["clients"] = newClients
	newSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)

	db := database.GetDB()
	needRestart := false

	err = db.Transaction(func(tx *gorm.DB) error {
		if len(email) > 0 {
			if err := s.DelClientIPs(tx, email); err != nil {
				logger.Error("Error in delete client IPs")
				return err
			}
			var trafficCount int64
			if err := tx.Model(&xray.ClientTraffic{}).Where("email = ?", email).Count(&trafficCount).Error; err != nil {
				return err
			}
			if trafficCount > 0 {
				if err := s.DelClientStat(tx, email); err != nil {
					logger.Error("Delete stats Data Error")
					return err
				}
			}
		}
		return s.inbounds().SaveInbound(tx, oldInbound)
	})
	if err != nil {
		return false, err
	}

	if len(email) > 0 && needApiDel {
		withXrayAPISyncLock(func() {
			if err1 := s.xrayApi.Init(currentXrayAPIPort()); err1 != nil {
				logger.Debug("Unable to init xray api:", err1)
				needRestart = true
			} else {
				if err1 := s.xrayApi.RemoveUser(oldInbound.Tag, email); err1 == nil {
					logger.Debug("Client deleted by api:", email)
					needRestart = false
				} else {
					if strings.Contains(err1.Error(), fmt.Sprintf("User %s not found.", email)) {
						logger.Debug("User is already deleted. Nothing to do more...")
					} else {
						logger.Debug("Error in deleting client by api:", err1)
						needRestart = true
					}
				}
				s.xrayApi.Close()
			}
		})
	}

	return needRestart, nil
}
