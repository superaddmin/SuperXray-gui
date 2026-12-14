package job

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/pathutil"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
	"gorm.io/gorm"
)

// IPWithTimestamp tracks an IP address with its last seen timestamp
type IPWithTimestamp struct {
	IP        string `json:"ip"`
	Timestamp int64  `json:"timestamp"`
}

// CheckClientIpJob monitors client IP addresses from access logs and manages IP blocking based on configured limits.
type CheckClientIpJob struct {
	runMu         sync.Mutex
	cursor        accessLogCursor
	archive       accessLogArchive
	pending       *accessLogBatch
	lastClear     int64
	disAllowedIps []string
}

// Keep only uncommitted users across transient failures. The fixed end
// cursor ensures appends during recovery are handled by the next scan.
type accessLogBatch struct {
	end       accessLogCursor
	remaining map[string]map[string]int64
	clear     bool
}

type accessLogCursor struct {
	file   os.FileInfo
	offset int64
	tail   []byte
}

const defaultXrayAPIPort = 62789

// ipStaleAfterSeconds controls how long a client IP kept in the
// per-client tracking table (model.InboundClientIps.Ips) is considered
// still "active" before it's evicted during the next scan.
//
// Without this eviction, an IP that connected once and then went away
// keeps sitting in the table with its old timestamp. Because the
// excess-IP selector sorts ascending ("oldest wins, newest loses") to
// protect the original/current connections, that stale entry keeps
// occupying a slot and the IP that is *actually* currently using the
// config gets classified as "new excess" and banned by fail2ban on
// every single run — producing the continuous ban loop from #4077.
//
// 30 minutes is chosen so an actively-streaming client (where xray
// emits a fresh `accepted` log line whenever it opens a new TCP) will
// always refresh its timestamp well within the window, but a client
// that has really stopped using the config will drop out of the table
// in a bounded time and free its slot.
const ipStaleAfterSeconds = int64(30 * 60)
const liveIPWindowSeconds = int64(120)

// NewCheckClientIpJob creates a new client IP monitoring job instance.
func NewCheckClientIpJob() *CheckClientIpJob {
	return new(CheckClientIpJob)
}

func (j *CheckClientIpJob) Run() {
	if !j.runMu.TryLock() {
		return
	}
	defer j.runMu.Unlock()
	if j.lastClear == 0 {
		j.lastClear = time.Now().Unix()
	}
	accessPath, err := xray.GetAccessLogPath()
	if err != nil || accessPath == "" || accessPath == "none" {
		return
	}
	shouldClear := false
	monitor := j.hasLimitIp()
	if monitor && runtime.GOOS != "windows" && !j.checkFail2BanInstalled() {
		logger.Warning("[LimitIP] Fail2Ban is not installed, Please install Fail2Ban from the x-ui bash menu.")
		monitor = false
	}
	if monitor {
		shouldClear, err = j.processLogFile(accessPath)
		if err != nil {
			logger.Warning("[LimitIP] cannot process access log:", err)
			return
		}
	}
	if shouldClear || j.archive.file != nil || time.Now().Unix()-j.lastClear > 3600 {
		var scanned *accessLogCursor
		if monitor {
			scanned = &j.cursor
		}
		if err := j.archive.appendSnapshot(accessPath, xray.GetAccessPersistentLogPath(), scanned); err != nil {
			logger.Warning("[LimitIP] access log retained:", err)
			return
		}
		j.lastClear = time.Now().Unix()
		j.cursor = accessLogCursor{}
		j.pending = nil
	}
}

func (j *CheckClientIpJob) hasLimitIp() bool {
	db := database.GetDB()
	var inbounds []*model.Inbound

	err := db.Model(model.Inbound{}).Find(&inbounds).Error
	if err != nil {
		return false
	}

	for _, inbound := range inbounds {
		if inbound.Settings == "" {
			continue
		}

		clients, ok, err := parseLimitClientsFromSettings(inbound.Settings)
		if err != nil {
			logger.Warning("failed to parse inbound settings while checking IP limits:", err)
			continue
		}
		if !ok {
			continue
		}

		for _, client := range clients {
			limitIp := client.LimitIP
			if limitIp > 0 {
				return true
			}
		}
	}

	return false
}

func parseLimitClientsFromSettings(settingsText string) ([]model.Client, bool, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal([]byte(settingsText), &settings); err != nil {
		return nil, false, err
	}

	rawClients, ok := settings["clients"]
	if !ok {
		return nil, false, nil
	}

	var clients []model.Client
	if err := json.Unmarshal(rawClients, &clients); err != nil {
		return nil, true, fmt.Errorf("clients: %w", err)
	}
	return clients, true, nil
}

// Verify a short boundary marker as well as file identity. Copy-truncation
// can refill the same file beyond the saved offset before the next tick.
func (c *accessLogCursor) matches(file *os.File, info os.FileInfo) bool {
	if c.file == nil || !os.SameFile(c.file, info) || info.Size() < c.offset {
		return false
	}
	buf := make([]byte, len(c.tail))
	_, err := file.ReadAt(buf, c.offset-int64(len(buf)))
	return err == nil && bytes.Equal(buf, c.tail)
}

var (
	ipRegex        = regexp.MustCompile(`from (?:tcp:|udp:)?\[?([0-9a-fA-F\.:]+)\]?:\d+ accepted`)
	emailRegex     = regexp.MustCompile(`email: (.+)$`)
	timestampRegex = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})`)
)

func (j *CheckClientIpJob) processLogFile(accessLogPath string) (bool, error) {
	file, err := pathutil.OpenUnder(filepath.Dir(accessLogPath), accessLogPath)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if j.pending != nil {
		if j.pending.end.matches(file, info) {
			return j.commitAccessLogBatch()
		}
		// A replaced log must never inherit partially applied progress.
		j.pending = nil
	}
	offset := int64(0)
	if j.cursor.matches(file, info) {
		offset = j.cursor.offset
	}
	inboundClientIps := make(map[string]map[string]int64, 100)
	// Read a bounded snapshot. Leave an incomplete last line for the next run.
	reader := bufio.NewReaderSize(io.NewSectionReader(file, offset, info.Size()-offset), 64*1024)
	var skipped int64
	for {
		raw, err := reader.ReadSlice('\n')
		if err == io.EOF {
			break
		}
		if err == bufio.ErrBufferFull {
			skipped += int64(len(raw))
			continue
		}
		if err != nil {
			return false, err
		}
		offset += skipped + int64(len(raw))
		if skipped > 0 {
			skipped = 0
			continue
		}
		line := strings.TrimRight(string(raw), "\r\n")

		ipMatches := ipRegex.FindStringSubmatch(line)
		if len(ipMatches) < 2 {
			continue
		}

		ip := ipMatches[1]

		if ip == "127.0.0.1" || ip == "::1" {
			continue
		}

		emailMatches := emailRegex.FindStringSubmatch(line)
		if len(emailMatches) < 2 {
			continue
		}
		email := emailMatches[1]

		// Extract timestamp from log line
		var timestamp int64
		timestampMatches := timestampRegex.FindStringSubmatch(line)
		if len(timestampMatches) >= 2 {
			t, err := time.ParseInLocation("2006/01/02 15:04:05", timestampMatches[1], time.Local)
			if err == nil {
				timestamp = t.Unix()
			} else {
				timestamp = time.Now().Unix()
			}
		} else {
			timestamp = time.Now().Unix()
		}

		if _, exists := inboundClientIps[email]; !exists {
			inboundClientIps[email] = make(map[string]int64)
		}
		// Update timestamp - keep the latest
		if existingTime, ok := inboundClientIps[email][ip]; !ok || timestamp > existingTime {
			inboundClientIps[email][ip] = timestamp
		}
	}

	next := accessLogCursor{file: info, offset: offset, tail: make([]byte, min(64, offset))}
	if _, err := file.ReadAt(next.tail, offset-int64(len(next.tail))); err != nil {
		return false, err
	}

	j.pending = &accessLogBatch{end: next, remaining: inboundClientIps}
	return j.commitAccessLogBatch()
}

func (j *CheckClientIpJob) commitAccessLogBatch() (bool, error) {
	batch := j.pending
	var failures error
	for email, ipTimestamps := range batch.remaining {

		// Convert to IPWithTimestamp slice
		ipsWithTime := make([]IPWithTimestamp, 0, len(ipTimestamps))
		for ip, timestamp := range ipTimestamps {
			ipsWithTime = append(ipsWithTime, IPWithTimestamp{IP: ip, Timestamp: timestamp})
		}

		clientIpsRecord, err := j.getInboundClientIps(email)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			clientIpsRecord = &model.InboundClientIps{ClientEmail: email}
		} else if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		clear, err := j.updateInboundClientIps(clientIpsRecord, email, ipsWithTime)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		delete(batch.remaining, email)
		batch.clear = batch.clear || clear
	}
	if failures != nil {
		return false, failures
	}
	j.cursor = batch.end
	j.pending = nil
	return batch.clear, nil
}

// mergeClientIps combines the persisted (old) and freshly observed (new)
// IP-with-timestamp lists for a single client into a map. An entry is
// dropped if its last-seen timestamp is older than staleCutoff.
//
// Extracted as a helper so updateInboundClientIps can stay DB-oriented
// and the merge policy can be exercised by a unit test.
func mergeClientIps(old, new []IPWithTimestamp, staleCutoff int64) map[string]int64 {
	ipMap := make(map[string]int64, len(old)+len(new))
	for _, ipTime := range old {
		if ipTime.Timestamp < staleCutoff {
			continue
		}
		ipMap[ipTime.IP] = ipTime.Timestamp
	}
	for _, ipTime := range new {
		if ipTime.Timestamp < staleCutoff {
			continue
		}
		if existingTime, ok := ipMap[ipTime.IP]; !ok || ipTime.Timestamp > existingTime {
			ipMap[ipTime.IP] = ipTime.Timestamp
		}
	}
	return ipMap
}

// partitionLiveIps splits the merged ip map into live (seen in the
// current scan) and historical (only in the db blob, still inside the
// staleness window).
//
// only live ips count toward the per-client limit. historical ones stay
// in the db so the panel keeps showing them, but they must not take a
// protected slot. the 30min cutoff alone isn't tight enough: an ip that
// stopped connecting a few minutes ago still looks fresh to
// mergeClientIps, and since the over-limit picker sorts ascending and
// keeps the oldest, those idle entries used to win the slot while the
// ip actually connecting got classified as excess and sent to fail2ban
// every tick. see #4077 / #4091.
//
// live is sorted ascending so the "protect original, ban newcomer"
// rule still holds when several ips are really connecting at once.
func partitionLiveIps(ipMap map[string]int64, observedThisScan map[string]bool) (live, historical []IPWithTimestamp) {
	live = make([]IPWithTimestamp, 0, len(observedThisScan))
	historical = make([]IPWithTimestamp, 0, len(ipMap))
	now := time.Now().Unix()
	for ip, ts := range ipMap {
		entry := IPWithTimestamp{IP: ip, Timestamp: ts}
		// Consider an IP "live" if it was seen locally in this scan, OR if its
		// timestamp from the synced database is very recent (e.g. within 2 minutes).
		// This ensures cluster-wide limits work even if the IP was seen on another node.
		if observedThisScan[ip] || now-ts < liveIPWindowSeconds {
			live = append(live, entry)
		} else {
			historical = append(historical, entry)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Timestamp < live[j].Timestamp })
	sort.Slice(historical, func(i, j int) bool { return historical[i].Timestamp < historical[j].Timestamp })
	return live, historical
}

func (j *CheckClientIpJob) checkFail2BanInstalled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "fail2ban-client", "-h").Run() == nil
}

func (j *CheckClientIpJob) getInboundClientIps(clientEmail string) (*model.InboundClientIps, error) {
	db := database.GetDB()
	InboundClientIps := &model.InboundClientIps{}
	err := db.Model(model.InboundClientIps{}).Where("client_email = ?", clientEmail).First(InboundClientIps).Error
	if err != nil {
		return nil, err
	}
	return InboundClientIps, nil
}

func (j *CheckClientIpJob) updateInboundClientIps(inboundClientIps *model.InboundClientIps, clientEmail string, newIpsWithTime []IPWithTimestamp) (bool, error) {
	inbound, err := j.getInboundByEmail(clientEmail)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	clients, ok, err := parseLimitClientsFromSettings(inbound.Settings)
	if err != nil {
		logger.Warningf("failed to parse inbound settings for %s: %v", clientEmail, err)
		return false, nil
	}
	if !ok {
		return false, nil
	}

	// Find the client's IP limit
	var limitIp int
	var clientFound bool
	for _, client := range clients {
		if client.Email == clientEmail {
			limitIp = client.LimitIP
			clientFound = true
			break
		}
	}

	// Parse old IPs from database
	var oldIpsWithTime []IPWithTimestamp
	if inboundClientIps.Ips != "" {
		if err := json.Unmarshal([]byte(inboundClientIps.Ips), &oldIpsWithTime); err != nil {
			logger.Warningf("failed to parse stored IPs for %s: %v", clientEmail, err)
			oldIpsWithTime = nil
		}
	}

	// Merge old and new IPs, evicting entries that haven't been
	// re-observed in a while. See mergeClientIps / #4077 for why.
	ipMap := mergeClientIps(oldIpsWithTime, newIpsWithTime, time.Now().Unix()-ipStaleAfterSeconds)

	// A first scan after restart or rotation can include an hour of old
	// records. Only observations within the cluster live window count.
	observedThisScan := make(map[string]bool, len(newIpsWithTime))
	now := time.Now().Unix()
	for _, ipTime := range newIpsWithTime {
		if now-ipTime.Timestamp < liveIPWindowSeconds {
			observedThisScan[ipTime.IP] = true
		}
	}
	liveIps, historicalIps := partitionLiveIps(ipMap, observedThisScan)

	j.disAllowedIps = nil
	var banned []IPWithTimestamp
	if clientFound && inbound.Enable && limitIp > 0 && len(liveIps) > limitIp {
		banned = liveIps[limitIp:]
		liveIps = liveIps[:limitIp]
	}

	// Every scan contains only a delta, even when limits are disabled.
	// Commit the merged history before notifying fail2ban or disconnecting.
	dbIps := make([]IPWithTimestamp, 0, len(liveIps)+len(historicalIps))
	dbIps = append(dbIps, liveIps...)
	dbIps = append(dbIps, historicalIps...)
	jsonIps, err := json.Marshal(dbIps)
	if err != nil {
		return false, err
	}
	inboundClientIps.Ips = string(jsonIps)
	if err := database.GetDB().Save(inboundClientIps).Error; err != nil {
		return false, err
	}
	if len(banned) == 0 {
		return false, nil
	}
	if err := logExcessIPs(clientEmail, banned); err != nil {
		return false, err
	}
	for _, ip := range banned {
		j.disAllowedIps = append(j.disAllowedIps, ip.IP)
	}
	j.disconnectClientTemporarily(inbound, clientEmail, clients)
	logger.Infof("[LIMIT_IP] Client %s: Kept %d live IPs, queued %d new IPs for fail2ban", clientEmail, len(liveIps), len(banned))
	return true, nil
}

// Append one complete user batch in the format consumed by x-ui.sh's jail.
func logExcessIPs(clientEmail string, banned []IPWithTimestamp) error {
	var lines bytes.Buffer
	ipLogger := log.New(&lines, "", log.LstdFlags)
	for _, ip := range banned {
		ipLogger.Printf("[LIMIT_IP] Email = %s || Disconnecting OLD IP = %s || Timestamp = %d", clientEmail, ip.IP, ip.Timestamp)
	}
	logRotationMu.Lock()
	defer logRotationMu.Unlock()
	path := xray.GetIPLimitLogPath()
	file, err := pathutil.OpenFileUnder(filepath.Dir(path), path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(lines.Bytes())
	if closeErr := file.Close(); closeErr != nil {
		logger.Warning("failed to close IP limit log file:", closeErr)
	}
	return err
}

// disconnectClientTemporarily removes and re-adds a client to force disconnect banned connections
func (j *CheckClientIpJob) disconnectClientTemporarily(inbound *model.Inbound, clientEmail string, clients []model.Client) {
	var xrayAPI xray.XrayAPI
	apiPort := j.resolveXrayAPIPort()

	err := xrayAPI.Init(apiPort)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to init Xray API for disconnection: %v", err)
		return
	}
	defer xrayAPI.Close()

	// Find the client config
	var clientConfig map[string]any
	for _, client := range clients {
		if client.Email == clientEmail {
			// Convert client to map for API
			// #nosec G117 -- protocol credential fields are required in the in-memory Xray API payload.
			clientBytes, err := json.Marshal(client)
			if err != nil {
				logger.Warningf("[LIMIT_IP] Failed to marshal client %s: %v", clientEmail, err)
				return
			}
			if err := json.Unmarshal(clientBytes, &clientConfig); err != nil {
				logger.Warningf("[LIMIT_IP] Failed to convert client %s: %v", clientEmail, err)
				return
			}
			break
		}
	}

	if clientConfig == nil {
		return
	}

	// Only perform remove/re-add for protocols supported by XrayAPI.AddUser
	protocol := string(inbound.Protocol)
	switch protocol {
	case "vmess", "vless", "trojan", "shadowsocks":
		// supported protocols, continue
	default:
		logger.Warningf("[LIMIT_IP] Temporary disconnect is not supported for protocol %s on inbound %s", protocol, inbound.Tag)
		return
	}

	// For Shadowsocks, ensure the required "cipher" field is present by
	// reading it from the inbound settings (e.g., settings["method"]).
	if string(inbound.Protocol) == "shadowsocks" {
		var inboundSettings map[string]any
		if err := json.Unmarshal([]byte(inbound.Settings), &inboundSettings); err != nil {
			logger.Warningf("[LIMIT_IP] Failed to parse inbound settings for shadowsocks cipher: %v", err)
		} else {
			if method, ok := inboundSettings["method"].(string); ok && method != "" {
				clientConfig["cipher"] = method
			}
		}
	}

	// Remove user to disconnect all connections
	err = xrayAPI.RemoveUser(inbound.Tag, clientEmail)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to remove user %s: %v", clientEmail, err)
		return
	}

	// Wait a moment for disconnection to take effect
	time.Sleep(100 * time.Millisecond)

	// Re-add user to allow new connections
	err = xrayAPI.AddUser(protocol, inbound.Tag, clientConfig)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to re-add user %s: %v", clientEmail, err)
	}
}

// resolveXrayAPIPort returns the API inbound port from running config, then template config, then default.
func (j *CheckClientIpJob) resolveXrayAPIPort() int {
	var configErr error
	var templateErr error

	if port, err := getAPIPortFromConfigPath(xray.GetConfigPath()); err == nil {
		return port
	} else {
		configErr = err
	}

	db := database.GetDB()
	var template model.Setting
	if err := db.Where("key = ?", "xrayTemplateConfig").First(&template).Error; err == nil {
		if port, parseErr := getAPIPortFromConfigData([]byte(template.Value)); parseErr == nil {
			return port
		} else {
			templateErr = parseErr
		}
	} else {
		templateErr = err
	}

	logger.Warningf(
		"[LIMIT_IP] Could not determine Xray API port from config or template; falling back to default port %d (config error: %v, template error: %v)",
		defaultXrayAPIPort,
		configErr,
		templateErr,
	)

	return defaultXrayAPIPort
}

func getAPIPortFromConfigPath(configPath string) (int, error) {
	configData, err := pathutil.ReadFileUnder(filepath.Dir(configPath), configPath)
	if err != nil {
		return 0, err
	}

	return getAPIPortFromConfigData(configData)
}

func getAPIPortFromConfigData(configData []byte) (int, error) {
	xrayConfig := &xray.Config{}
	if err := json.Unmarshal(configData, xrayConfig); err != nil {
		return 0, err
	}

	for _, inboundConfig := range xrayConfig.InboundConfigs {
		if inboundConfig.Tag == "api" && inboundConfig.Port > 0 {
			return inboundConfig.Port, nil
		}
	}

	return 0, errors.New("api inbound port not found")
}

func (j *CheckClientIpJob) getInboundByEmail(clientEmail string) (*model.Inbound, error) {
	db := database.GetDB()
	inbound := &model.Inbound{}

	err := db.Model(&model.Inbound{}).Where(`EXISTS (
		SELECT 1 FROM json_each(CASE WHEN json_valid(inbounds.settings) THEN inbounds.settings END, '$.clients') AS c
		WHERE c.type = 'object' AND json_extract(c.value, '$.email') = ?
	)`, clientEmail).First(inbound).Error
	if err != nil {
		return nil, err
	}

	return inbound, nil
}
