package job

import (
	"encoding/json"
	"maps"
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
	scope              ldapScope
	managedInbounds    map[string]int
	referenceEmails    map[string]bool
	directoryConfirmed bool
	settingService     service.SettingService
	inboundService     service.InboundService
	xrayService        service.XrayService
}

type ldapScope struct {
	host, bindDN, baseDN, filter, attr string
	port                               int
	tls                                bool
}

func (j *LdapSyncJob) resetDirectory() {
	j.referenceEmails = nil
	j.directoryConfirmed = false
	j.managedInbounds = nil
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

	// Read the directory and its managed targets from the same snapshot.
	revision := service.SettingsRevision()
	settings, err := j.settingService.GetAllSetting()
	if err != nil || !settings.LdapEnable {
		j.resetDirectory()
		logger.Warning("LDAP disabled or failed to load settings")
		return
	}
	cfg := ldaputil.Config{
		Host:       settings.LdapHost,
		Port:       settings.LdapPort,
		UseTLS:     settings.LdapUseTLS,
		BindDN:     settings.LdapBindDN,
		Password:   settings.LdapPassword,
		BaseDN:     settings.LdapBaseDN,
		UserFilter: settings.LdapUserFilter,
		UserAttr:   settings.LdapUserAttr,
		FlagField:  settings.LdapFlagField,
		TruthyVals: truthyValuesOrDefault(settings.LdapTruthyValues),
		Invert:     settings.LdapInvertFlag,
	}
	if cfg.FlagField == "" {
		cfg.FlagField = settings.LdapVlessField
	}
	scope := ldapScope{host: cfg.Host, port: cfg.Port, tls: cfg.UseTLS, bindDN: cfg.BindDN, baseDN: cfg.BaseDN, filter: cfg.UserFilter, attr: cfg.UserAttr}
	if scope != j.scope || !settings.LdapAutoDelete {
		j.resetDirectory()
		j.scope = scope
	}

	flags, err := fetch(cfg)
	if err != nil {
		logger.Warning("LDAP fetch failed:", err)
		return
	}
	logger.Infof("Fetched %d LDAP flags", len(flags))
	// A slow search can outlive the administrator's authorization. Re-read
	// the snapshot as direct repository writes may bypass SettingsRevision.
	stillAuthorized := func() bool {
		current, err := j.settingService.GetAllSetting()
		if err != nil || revision != service.SettingsRevision() || *current != *settings {
			j.resetDirectory()
			logger.Warning("LDAP sync cancelled: settings changed or unavailable")
			return false
		}
		return true
	}
	if !stillAuthorized() {
		return
	}

	// --- Load all inbounds and all clients once ---
	inboundTags := splitConfiguredTags(settings.LdapInboundTags)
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
	autoCreate := settings.LdapAutoCreate
	defGB := settings.LdapDefaultTotalGB
	defExpiryDays := settings.LdapDefaultExpiryDays
	defLimitIP := settings.LdapDefaultLimitIP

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
	if !settings.LdapAutoDelete || !stillAuthorized() {
		return
	}
	// A prior directory read cannot authorize deletion in a different
	// inbound, including a replacement reusing the old tag.
	targets := make(map[string]int, len(resolvedTags))
	for _, tag := range resolvedTags {
		targets[tag] = inboundMap[tag].Id
	}
	if !maps.Equal(j.managedInbounds, targets) {
		j.resetDirectory()
		j.managedInbounds = targets
	}
	if len(resolvedTags) == 0 || !j.allowAutoDelete(flags, managedEmails) {
		logger.Warningf("LDAP auto-delete skipped: fetched %d users, reference count %d", len(flags), len(j.referenceEmails))
		return
	}
	for _, tag := range resolvedTags {
		j.deleteClientsNotInLDAP(tag, flags, stillAuthorized)
		if !j.directoryConfirmed {
			return
		}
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
func (j *LdapSyncJob) deleteClientsNotInLDAP(inboundTag string, ldapEmails map[string]bool, stillAuthorized func() bool) {
	inbounds, err := j.inboundService.GetAllInbounds()
	if err != nil {
		logger.Warning("Failed to get inbounds for deletion:", err)
		return
	}

	batchSize := 50 //  clients in 1 batch
	restartNeeded := false
	defer func() {
		if restartNeeded {
			j.xrayService.SetToNeedRestart()
			logger.Info("Xray restart scheduled after batch deletion")
		}
	}()

	for _, ib := range inbounds {
		if ib.Tag != inboundTag || ib.Id != j.managedInbounds[inboundTag] {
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

				if !stillAuthorized() {
					return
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
