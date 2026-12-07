package job

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	ldaputil "github.com/superaddmin/SuperXray-gui/v2/util/ldap"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"

	"github.com/google/uuid"
)

var DefaultTruthyValues = []string{"true", "1", "yes", "on"}

type LdapSyncJob struct {
	runMu              sync.Mutex
	referenceEmails    map[string]bool
	directoryConfirmed bool
	settingService     service.SettingService
	inboundService     service.InboundService
	xrayService        service.XrayService
}

// --- Safe setting readers ---
func getStringSetting(fn func() (string, error), name string) (string, bool) {
	v, err := fn()
	if err != nil {
		logger.Warningf("LDAP sync: failed to load %s: %v", name, err)
		return "", false
	}
	return v, true
}

func getIntSetting(fn func() (int, error), name string, fallback int) int {
	v, err := fn()
	if err != nil {
		logger.Warningf("LDAP sync: failed to load %s: %v", name, err)
		return fallback
	}
	return v
}

func getBoolSetting(fn func() (bool, error), name string) bool {
	v, err := fn()
	if err != nil {
		logger.Warningf("LDAP sync: failed to load %s: %v", name, err)
		return false
	}
	return v
}

func getStringSettingOr(fn func() (string, error), fallback string) string {
	v, err := fn()
	if err != nil || v == "" {
		return fallback
	}
	return v
}

func NewLdapSyncJob() *LdapSyncJob {
	return new(LdapSyncJob)
}

func (j *LdapSyncJob) Run() {
	j.run(ldaputil.FetchVlessFlags)
}

func (j *LdapSyncJob) run(fetch func(ldaputil.Config) (map[string]bool, error)) {
	if !j.runMu.TryLock() {
		return
	}
	defer j.runMu.Unlock()
	logger.Info("LDAP sync job started")

	enabled, err := j.settingService.GetLdapEnable()
	if err != nil || !enabled {
		logger.Warning("LDAP disabled or failed to fetch flag")
		return
	}

	// --- LDAP fetch ---
	host, ok := getStringSetting(j.settingService.GetLdapHost, "ldapHost")
	if !ok {
		return
	}
	bindDN, _ := getStringSetting(j.settingService.GetLdapBindDN, "ldapBindDN")
	ldapPass, _ := getStringSetting(j.settingService.GetLdapPassword, "ldapPassword")
	baseDN, ok := getStringSetting(j.settingService.GetLdapBaseDN, "ldapBaseDN")
	if !ok {
		return
	}
	userFilter, _ := getStringSetting(j.settingService.GetLdapUserFilter, "ldapUserFilter")
	userAttr, _ := getStringSetting(j.settingService.GetLdapUserAttr, "ldapUserAttr")
	vlessField, _ := getStringSetting(j.settingService.GetLdapVlessField, "ldapVlessField")
	truthyRaw, _ := getStringSetting(j.settingService.GetLdapTruthyValues, "ldapTruthyValues")

	cfg := ldaputil.Config{
		Host:       host,
		Port:       getIntSetting(j.settingService.GetLdapPort, "ldapPort", 389),
		UseTLS:     getBoolSetting(j.settingService.GetLdapUseTLS, "ldapUseTLS"),
		BindDN:     bindDN,
		Password:   ldapPass,
		BaseDN:     baseDN,
		UserFilter: userFilter,
		UserAttr:   userAttr,
		FlagField:  getStringSettingOr(j.settingService.GetLdapFlagField, vlessField),
		TruthyVals: truthyValuesOrDefault(truthyRaw),
		Invert:     getBoolSetting(j.settingService.GetLdapInvertFlag, "ldapInvertFlag"),
	}

	flags, err := fetch(cfg)
	if err != nil {
		logger.Warning("LDAP fetch failed:", err)
		return
	}
	logger.Infof("Fetched %d LDAP flags", len(flags))

	// --- Load all inbounds and all clients once ---
	inboundTagsRaw, _ := getStringSetting(j.settingService.GetLdapInboundTags, "ldapInboundTags")
	inboundTags := splitConfiguredTags(inboundTagsRaw)
	inbounds, err := j.inboundService.GetAllInbounds()
	if err != nil {
		logger.Warning("Failed to get inbounds:", err)
		return
	}

	allClients := map[string]*model.Client{}  // email -> client
	clientInboundTag := map[string]string{}   // email -> owning managed inbound tag
	inboundMap := map[string]*model.Inbound{} // tag -> inbound
	managedEmails := make(map[string]bool)
	for _, ib := range inbounds {
		inboundMap[ib.Tag] = ib
		clients, err := j.inboundService.GetClients(ib)
		managed := slices.Contains(inboundTags, ib.Tag)
		if err != nil && managed {
			logger.Warningf("LDAP sync skipped: cannot read clients for inbound %s", ib.Tag)
			return
		}
		for i := range clients {
			allClients[clients[i].Email] = &clients[i]
			if managed {
				managedEmails[clients[i].Email] = true
				clientInboundTag[clients[i].Email] = ib.Tag
			}
		}
	}
	resolvedTags := make([]string, 0, len(inboundTags))
	for _, tag := range inboundTags {
		if inboundMap[tag] == nil {
			logger.Warningf("LDAP inbound tag %s does not match any inbound", tag)
			continue
		}
		resolvedTags = append(resolvedTags, tag)
	}

	// --- Prepare batch operations ---
	autoCreate := getBoolSetting(j.settingService.GetLdapAutoCreate, "ldapAutoCreate")
	defGB := getIntSetting(j.settingService.GetLdapDefaultTotalGB, "ldapDefaultTotalGB", 0)
	defExpiryDays := getIntSetting(j.settingService.GetLdapDefaultExpiryDays, "ldapDefaultExpiryDays", 0)
	defLimitIP := getIntSetting(j.settingService.GetLdapDefaultLimitIP, "ldapDefaultLimitIP", 0)

	clientsToCreate := map[string][]model.Client{} // tag -> []new clients
	clientsToEnable := map[string][]string{}       // tag -> []email
	clientsToDisable := map[string][]string{}      // tag -> []email

	for email, allowed := range flags {
		existingClient := allClients[email]
		if existingClient == nil {
			if allowed && autoCreate && len(resolvedTags) > 0 {
				targetTag := resolvedTags[0]
				newClient := j.buildClient(inboundMap[targetTag], email, defGB, defExpiryDays, defLimitIP)
				clientsToCreate[targetTag] = append(clientsToCreate[targetTag], newClient)
				allClients[email] = &newClient
			}
			continue
		}
		owningTag, managed := clientInboundTag[email]
		if !managed {
			continue
		}
		if allowed && !existingClient.Enable {
			clientsToEnable[owningTag] = append(clientsToEnable[owningTag], email)
		} else if !allowed && existingClient.Enable {
			clientsToDisable[owningTag] = append(clientsToDisable[owningTag], email)
		}
	}

	// --- Execute batch create ---
	for tag, newClients := range clientsToCreate {
		if len(newClients) == 0 {
			continue
		}
		payload := &model.Inbound{Id: inboundMap[tag].Id}
		payload.Settings = j.clientsToJSON(newClients)
		if _, err := j.inboundService.AddInboundClient(payload); err != nil {
			logger.Warningf("Failed to add clients for tag %s: %v", tag, err)
		} else {
			logger.Infof("LDAP auto-create: %d clients for %s", len(newClients), tag)
			j.xrayService.SetToNeedRestart()
		}
	}

	// --- Execute enable/disable batch ---
	for tag, emails := range clientsToEnable {
		j.batchSetEnable(inboundMap[tag], emails, true)
	}
	for tag, emails := range clientsToDisable {
		j.batchSetEnable(inboundMap[tag], emails, false)
	}

	// --- Auto delete clients not in LDAP ---
	autoDelete := getBoolSetting(j.settingService.GetLdapAutoDelete, "ldapAutoDelete")
	if !autoDelete {
		j.referenceEmails = nil
		j.directoryConfirmed = false
		return
	}
	if len(resolvedTags) == 0 || !j.allowAutoDelete(flags, managedEmails) {
		logger.Warningf("LDAP auto-delete skipped: fetched %d users, reference count %d", len(flags), len(j.referenceEmails))
		return
	}
	for _, tag := range resolvedTags {
		j.deleteClientsNotInLDAP(tag, flags)
	}
}

// Use the pre-sync local membership until the first credible directory read.
// Never let rejected results or clients they auto-created shift this reference.
func (j *LdapSyncJob) allowAutoDelete(flags, managedEmails map[string]bool) bool {
	if j.referenceEmails == nil {
		j.referenceEmails = managedEmails
	}
	if len(flags) == 0 {
		return false
	}
	retained := 0
	for email := range j.referenceEmails {
		if _, present := flags[email]; present {
			retained++
		}
	}
	if retained < (len(j.referenceEmails)+1)/2 {
		return false
	}
	canDelete := j.directoryConfirmed
	j.referenceEmails = flags
	j.directoryConfirmed = true
	return canDelete
}

func truthyValuesOrDefault(s string) []string {
	if s == "" {
		return append([]string(nil), DefaultTruthyValues...)
	}
	return splitConfiguredTags(s)
}

func splitConfiguredTags(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		v := strings.TrimSpace(p)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// buildClient creates a new client for auto-create
func (j *LdapSyncJob) buildClient(ib *model.Inbound, email string, defGB, defExpiryDays, defLimitIP int) model.Client {
	c := model.Client{
		Email:   email,
		Enable:  true,
		LimitIP: defLimitIP,
		TotalGB: int64(defGB) * 1024 * 1024 * 1024,
	}
	if defExpiryDays > 0 {
		c.ExpiryTime = time.Now().Add(time.Duration(defExpiryDays) * 24 * time.Hour).UnixMilli()
	}
	switch ib.Protocol {
	case model.Trojan, model.Shadowsocks:
		c.Password = uuid.NewString()
	default:
		c.ID = uuid.NewString()
	}
	return c
}

// batchSetEnable enables/disables existing clients via SetClientEnableByEmail.
func (j *LdapSyncJob) batchSetEnable(ib *model.Inbound, emails []string, enable bool) {
	if len(emails) == 0 {
		return
	}

	updated := 0
	restartNeeded := false
	for _, email := range emails {
		changed, needRestart, err := j.inboundService.SetClientEnableByEmail(email, enable)
		if err != nil {
			logger.Warningf("Set enable=%v failed for client %s in inbound %s: %v", enable, email, ib.Tag, err)
			continue
		}
		if changed {
			updated++
		}
		if needRestart {
			restartNeeded = true
		}
	}

	if updated > 0 {
		logger.Infof("Batch set enable=%v for %d/%d clients in inbound %s", enable, updated, len(emails), ib.Tag)
	}
	if restartNeeded {
		j.xrayService.SetToNeedRestart()
	}
}

// deleteClientsNotInLDAP deletes clients not in LDAP using batches and a single restart
func (j *LdapSyncJob) deleteClientsNotInLDAP(inboundTag string, ldapEmails map[string]bool) {
	inbounds, err := j.inboundService.GetAllInbounds()
	if err != nil {
		logger.Warning("Failed to get inbounds for deletion:", err)
		return
	}

	batchSize := 50 //  clients in 1 batch
	restartNeeded := false

	for _, ib := range inbounds {
		if ib.Tag != inboundTag {
			continue
		}
		clients, err := j.inboundService.GetClients(ib)
		if err != nil {
			logger.Warningf("Failed to get clients for inbound %s: %v", ib.Tag, err)
			continue
		}

		// Collect clients for deletion
		toDelete := []model.Client{}
		for _, c := range clients {
			if _, ok := ldapEmails[c.Email]; !ok {
				toDelete = append(toDelete, c)
			}
		}

		if len(toDelete) == 0 {
			continue
		}

		// Delete in batches
		for i := 0; i < len(toDelete); i += batchSize {
			end := min(i+batchSize, len(toDelete))
			batch := toDelete[i:end]

			for _, c := range batch {
				var clientKey string
				switch ib.Protocol {
				case model.Trojan:
					clientKey = c.Password
				case model.Shadowsocks:
					clientKey = c.Email
				case model.Hysteria, model.Hysteria2:
					clientKey = c.Auth
				default: // vless/vmess
					clientKey = c.ID
				}

				if _, err := j.inboundService.DelInboundClient(ib.Id, clientKey); err != nil {
					logger.Warningf("Failed to delete client %s from inbound id=%d(tag=%s): %v",
						c.Email, ib.Id, ib.Tag, err)
				} else {
					logger.Infof("Deleted client %s from inbound id=%d(tag=%s)",
						c.Email, ib.Id, ib.Tag)
					// do not restart here
					restartNeeded = true
				}
			}
		}
	}

	// One time after all batches
	if restartNeeded {
		j.xrayService.SetToNeedRestart()
		logger.Info("Xray restart scheduled after batch deletion")
	}
}

// clientsToJSON serializes an array of clients to JSON
func (j *LdapSyncJob) clientsToJSON(clients []model.Client) string {
	type clientsPayload struct {
		Clients []json.RawMessage `json:"clients"`
	}

	payload := clientsPayload{
		Clients: make([]json.RawMessage, 0, len(clients)),
	}
	for _, c := range clients {
		payload.Clients = append(payload.Clients, json.RawMessage(j.clientToJSON(c)))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		logger.Warningf("failed to serialize LDAP clients: %v", err)
		return `{"clients":[]}`
	}
	return string(data)
}

// clientToJSON serializes minimal client fields to JSON object string without extra deps
func (j *LdapSyncJob) clientToJSON(c model.Client) string {
	payload := map[string]any{
		"email":   c.Email,
		"enable":  c.Enable,
		"limitIp": c.LimitIP,
		"totalGB": c.TotalGB,
	}
	if c.ID != "" {
		payload["id"] = c.ID
	}
	if c.Password != "" {
		payload["password"] = c.Password
	}
	if c.ExpiryTime > 0 {
		payload["expiryTime"] = c.ExpiryTime
	}

	data, err := json.Marshal(payload)
	if err != nil {
		logger.Warningf("failed to serialize LDAP client %q: %v", c.Email, err)
		return `{}`
	}
	return string(data)
}
