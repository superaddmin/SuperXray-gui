package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/superaddmin/SuperXray-gui/v2/config"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/json_util"
	"github.com/superaddmin/SuperXray-gui/v2/util/xraycompat"
	"github.com/superaddmin/SuperXray-gui/v2/xray"

	"go.uber.org/atomic"
)

var (
	p                 *xray.Process
	appliedSource     string
	hotListeners      = make(map[string]runtimeListener)
	appliedTemplate   [sha256.Size]byte // Published together with the process that loaded the template.
	xrayProcessMu     sync.RWMutex
	lock              sync.Mutex
	isNeedXrayRestart atomic.Bool // Indicates that restart was requested for Xray
	xrayTemplateDirty atomic.Bool // Tracks whether xrayTemplateConfig was saved after last Xray start
	isManuallyStopped atomic.Bool // Indicates that Xray was stopped manually from the panel
)

func currentXrayProcess() *xray.Process {
	xrayProcessMu.RLock()
	defer xrayProcessMu.RUnlock()
	return p
}

func setXrayProcess(process *xray.Process, template string) {
	digest := templateDigest(template)
	xrayProcessMu.Lock()
	p = process
	appliedTemplate = digest
	appliedSource = template
	clear(hotListeners)
	xrayProcessMu.Unlock()
}

// Ignore editor formatting and object key order without rounding large numbers.
func templateDigest(template string) [sha256.Size]byte {
	var object map[string]any
	decoder := json.NewDecoder(strings.NewReader(template))
	decoder.UseNumber()
	if !json.Valid([]byte(template)) || decoder.Decode(&object) != nil || object == nil {
		return [sha256.Size]byte{}
	}
	canonical, _ := json.Marshal(object) // The decoder only produces JSON-compatible values.
	return sha256.Sum256(canonical)
}

// XrayTemplateStatus compares the saved template with the managed runtime.
type XrayTemplateStatus struct {
	State    string `json:"state"`
	Revision string `json:"revision"`
}

func templateApplicationState(template string) string {
	saved := templateDigest(template)
	if saved == ([sha256.Size]byte{}) {
		return "unknown"
	}
	xrayProcessMu.RLock()
	defer xrayProcessMu.RUnlock()
	if p == nil || !p.IsRunning() {
		return "pending"
	}
	switch appliedTemplate {
	case [sha256.Size]byte{}:
		return "unknown"
	case saved:
		return "applied"
	default:
		return "pending"
	}
}

// TemplateStatus returns a status and opaque editor revision without exposing the template.
func (s *XrayService) TemplateStatus(template, testURL string) XrayTemplateStatus {
	// The test URL belongs to the editor, but does not require a core restart.
	revision := sha256.Sum256([]byte(template + "\x00" + testURL))
	return XrayTemplateStatus{State: templateApplicationState(template), Revision: hex.EncodeToString(revision[:])}
}

// A zero port lets the API report an ordinary initialization error while the
// core is absent, instead of dereferencing a nil global process.
func currentXrayAPIPort() int {
	if process := currentXrayProcess(); process != nil {
		return process.GetAPIPort()
	}
	return 0
}

// XrayService provides business logic for Xray process management.
// It handles starting, stopping, restarting Xray, and managing its configuration.
type XrayService struct {
	inboundService InboundService
	settingService SettingService
}

// IsXrayRunning checks if the Xray process is currently running.
func (s *XrayService) IsXrayRunning() bool {
	p := currentXrayProcess()
	return p != nil && p.IsRunning()
}

// GetXrayErr returns the error from the Xray process, if any.
func (s *XrayService) GetXrayErr() error {
	p := currentXrayProcess()
	if p == nil {
		return nil
	}

	err := p.GetErr()
	if err == nil {
		return nil
	}

	if runtime.GOOS == "windows" && err.Error() == "exit status 1" {
		// exit status 1 on Windows means that Xray process was killed
		// as we kill process to stop in on Windows, this is not an error
		return nil
	}

	return err
}

// GetXrayResult returns the result string from the Xray process.
func (s *XrayService) GetXrayResult() string {
	p := currentXrayProcess()
	if p == nil || p.IsRunning() {
		return ""
	}

	result := p.GetResult()

	if runtime.GOOS == "windows" && result == "exit status 1" {
		// exit status 1 on Windows means that Xray process was killed
		// as we kill process to stop in on Windows, this is not an error
		return ""
	}

	return result
}

// GetXrayVersion returns the version of the running Xray process.
func (s *XrayService) GetXrayVersion() string {
	p := currentXrayProcess()
	if p == nil {
		return "Unknown"
	}
	return p.GetVersion()
}

// RemoveIndex removes an element at the specified index from a slice.
// Returns a new slice with the element removed.
func RemoveIndex(s []any, index int) []any {
	return append(s[:index], s[index+1:]...)
}

// GetXrayConfig retrieves and builds the Xray configuration from settings and inbounds.
func (s *XrayService) GetXrayConfig() (*xray.Config, error) {
	return s.getXrayConfig(false)
}

// Only a restart may perform quota maintenance while holding inboundMutationMu.
func (s *XrayService) getXrayConfig(updateTraffic bool) (*xray.Config, error) {
	templateConfig, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	return s.buildXrayConfig(templateConfig, updateTraffic)
}

func (s *XrayService) buildXrayConfig(templateConfig string, updateTraffic bool) (*xray.Config, error) {
	normalizedTemplate, _, normalizeErr := xraycompat.NormalizeConfig(templateConfig)
	if normalizeErr != nil {
		return nil, fmt.Errorf("invalid Xray template: %w", normalizeErr)
	}
	xrayConfig := &xray.Config{}
	err := json.Unmarshal([]byte(normalizedTemplate), xrayConfig)
	if err != nil {
		return nil, err
	}
	xrayConfig.LogConfig = resolveXrayLogPaths(xrayConfig.LogConfig)
	for i := range xrayConfig.InboundConfigs {
		inbound := &xrayConfig.InboundConfigs[i]
		stream, err := xraycompat.InboundRuntimeStream(string(inbound.StreamSettings))
		if err != nil {
			return nil, fmt.Errorf("template inbound %q cannot be built: %w", inbound.Tag, err)
		}
		inbound.StreamSettings = json_util.RawMessage(stream)
	}

	if updateTraffic {
		if err, _ := s.inboundService.addTrafficLocked(nil, nil); err != nil {
			return nil, err
		}
	}

	inbounds, err := s.inboundService.GetAllInbounds()
	if err != nil {
		return nil, err
	}
	for _, storedInbound := range inbounds {
		inbound := *storedInbound
		if !inbound.Enable {
			continue
		}
		normalizedSettings, normalizedStream, _, normalizeErr := xraycompat.NormalizeInbound(string(inbound.Protocol.XrayProtocol()), inbound.Settings, inbound.StreamSettings)
		if normalizeErr != nil {
			return nil, fmt.Errorf("inbound %q is incompatible with Xray: %w", inbound.Tag, normalizeErr)
		}
		inbound.Settings = normalizedSettings
		inbound.StreamSettings = normalizedStream
		projected, err := projectRuntimeInbound(&inbound, inbound.ClientStats)
		if err != nil {
			return nil, err
		}
		if projected == nil {
			continue
		}
		inbound = *projected

		if len(inbound.StreamSettings) > 0 {
			// Unmarshal stream JSON
			var stream map[string]any
			decoder := json.NewDecoder(strings.NewReader(inbound.StreamSettings))
			decoder.UseNumber()
			if err := decoder.Decode(&stream); err != nil {
				return nil, err
			}

			// Remove the "settings" field under "tlsSettings" and "realitySettings"
			tlsSettings, ok1 := stream["tlsSettings"].(map[string]any)
			realitySettings, ok2 := stream["realitySettings"].(map[string]any)
			if ok1 || ok2 {
				if ok1 {
					delete(tlsSettings, "settings")
				} else if ok2 {
					delete(realitySettings, "settings")
				}
			}

			delete(stream, "externalProxy")

			newStream, err := json.MarshalIndent(stream, "", "  ")
			if err != nil {
				return nil, err
			}
			inbound.StreamSettings = string(newStream)
		}

		inboundConfig, buildErr := inbound.BuildXrayInboundConfig()
		if buildErr != nil {
			return nil, fmt.Errorf("inbound %q cannot be built: %w", inbound.Tag, buildErr)
		}
		xrayConfig.InboundConfigs = append(xrayConfig.InboundConfigs, *inboundConfig)
	}
	return xrayConfig, nil
}

// resolveXrayLogPaths confines Xray log.access/log.error values to the panel
// log folder. This preserves "" and "none" as disabled values, but reduces any
// user-provided path to its basename to prevent absolute-path or traversal
// writes outside config.GetLogFolder().
func resolveXrayLogPaths(logCfg json_util.RawMessage) json_util.RawMessage {
	if len(logCfg) == 0 {
		return logCfg
	}

	var parsed map[string]any
	if err := json.Unmarshal(logCfg, &parsed); err != nil {
		return logCfg
	}

	changed := false
	for _, key := range []string{"access", "error"} {
		value, ok := parsed[key].(string)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(value)
		if trimmed == "" || strings.EqualFold(trimmed, "none") {
			continue
		}

		base := path.Base(filepath.ToSlash(trimmed))
		if base == "" || base == "." || base == ".." || base == "/" {
			continue
		}

		confined := filepath.Join(config.GetLogFolder(), base)
		if confined == value {
			continue
		}
		parsed[key] = confined
		changed = true
	}

	if !changed {
		return logCfg
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return logCfg
	}
	return out
}

// GetXrayTraffic fetches the current traffic statistics from the running Xray process.
func (s *XrayService) GetXrayTraffic() ([]*xray.Traffic, []*xray.ClientTraffic, error) {
	p := currentXrayProcess()
	if p == nil || !p.IsRunning() {
		err := errors.New("xray is not running")
		logger.Debug("Attempted to fetch Xray traffic, but Xray is not running:", err)
		return nil, nil, err
	}
	apiPort := p.GetAPIPort()
	var api xray.XrayAPI
	if err := api.Init(apiPort); err != nil {
		logger.Debug("Failed to initialize Xray API:", err)
		return nil, nil, err
	}
	defer api.Close()

	traffic, clientTraffic, err := api.GetTraffic(true)
	if err != nil {
		logger.Debug("Failed to fetch Xray traffic:", err)
		return nil, nil, err
	}
	return traffic, clientTraffic, nil
}

type runtimeListener struct {
	tag, protocol, listen string
	port                  int
}

func listenerKey(c xray.InboundConfig) runtimeListener {
	return runtimeListener{c.Tag, c.Protocol, string(c.Listen), c.Port}
}

// Remember only successful RPCs. Keep no credentials from historical calls.
func recordHotListener(tag string, added *xray.InboundConfig) {
	xrayProcessMu.Lock()
	defer xrayProcessMu.Unlock()
	if added == nil {
		delete(hotListeners, tag)
	} else {
		hotListeners[tag] = listenerKey(*added)
	}
}

// Only keep listeners from the last successful start or hot update. The current projection
// supplies credentials so recovery cannot re-enable a deleted client.
func retainStartedListeners(recovery, started *xray.Config) {
	known := make(map[runtimeListener]bool, len(started.InboundConfigs))
	for _, c := range started.InboundConfigs {
		known[listenerKey(c)] = true
	}
	xrayProcessMu.RLock()
	for _, k := range hotListeners {
		known[k] = true
	}
	xrayProcessMu.RUnlock()
	kept := recovery.InboundConfigs[:0]
	for _, c := range recovery.InboundConfigs {
		if known[listenerKey(c)] {
			kept = append(kept, c)
		}
	}
	recovery.InboundConfigs = kept
}

// RestartXray reconciles runtime state. Only an explicit start overrides a manual stop.
func (s *XrayService) RestartXray(isForce bool) error {
	runtimeMaintenanceMu.Lock()
	defer runtimeMaintenanceMu.Unlock()
	return s.restartXray(isForce)
}

// RecoverCrashedXray rechecks health after any in-flight manual start or stop.
func (s *XrayService) RecoverCrashedXray() error {
	runtimeMaintenanceMu.Lock()
	defer runtimeMaintenanceMu.Unlock()
	if !s.DidXrayCrash() {
		return nil
	}
	return s.restartXray(false)
}

// RestartXrayIfNeeded checks the request under the same lock as manual starts.
func (s *XrayService) RestartXrayIfNeeded() error {
	runtimeMaintenanceMu.Lock()
	defer runtimeMaintenanceMu.Unlock()
	if isManuallyStopped.Load() || !isNeedXrayRestart.Load() {
		return nil
	}
	return s.restartXray(false)
}

func (s *XrayService) restartXray(isForce bool) (err error) {
	lock.Lock()
	defer lock.Unlock()
	defer func() {
		if err != nil {
			isNeedXrayRestart.Store(true)
		}
	}()
	if !isForce && isManuallyStopped.Load() {
		isNeedXrayRestart.Store(true)
		return nil
	}
	// Consume only requests preceding this snapshot. Failure requeues above;
	// requests arriving while the process starts must survive success.
	isNeedXrayRestart.Swap(false)
	// An explicit start supersedes a previous manual stop even when preflight
	// fails. The monitor can now report the failure and retry the request.
	isManuallyStopped.Store(false)
	logger.Debug("restart Xray, force:", isForce)

	template, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return err
	}
	// Serialize DB snapshots and process publication with hot updates.
	inboundMutationMu.Lock()
	defer inboundMutationMu.Unlock()
	xrayConfig, err := s.buildXrayConfig(template, true)
	if err != nil {
		return err
	}

	previous := currentXrayProcess()
	wasRunning := previous != nil && previous.IsRunning()
	// A successful hot edit does not change the launch snapshot. Never
	// skip a requested repair solely because that snapshot equals the DB.
	// Parsing/building with the installed core must succeed before stopping a
	// healthy instance; syntactically valid JSON alone does not validate Xray.
	if err := xray.ValidateConfig(xrayConfig); err != nil {
		return fmt.Errorf("preflight Xray restart: %w", err)
	}
	var restore *xray.Process
	var previousTemplate string
	if wasRunning {
		xrayProcessMu.RLock()
		previousTemplate = appliedSource
		xrayProcessMu.RUnlock()
		// Keep the last applied template, but re-project the latest committed
		// clients. Rolling back a template must never undo a revocation.
		recoveryConfig, buildErr := s.buildXrayConfig(previousTemplate, false)
		if buildErr != nil {
			return fmt.Errorf("build recovery configuration: %w", buildErr)
		}
		retainStartedListeners(recoveryConfig, previous.GetConfig())
		restore = previous
		if !previous.GetConfig().Equals(recoveryConfig) {
			if err := xray.ValidateConfig(recoveryConfig); err != nil {
				return fmt.Errorf("preflight Xray recovery: %w", err)
			}
			restore = xray.NewProcess(recoveryConfig)
		}
		if err := previous.Stop(); err != nil {
			return err
		}
	}

	next := xray.NewProcess(xrayConfig)
	err = next.Start()
	if err != nil {
		// A valid configuration can still fail to start because of a transient
		// listener/resource error. Restore the previous process before returning
		// the failure so a restart never leaves the panel without its old core.
		if wasRunning {
			if restoreErr := restore.Start(); restoreErr != nil {
				return errors.Join(err, fmt.Errorf("restore previous Xray process: %w", restoreErr))
			}
			setXrayProcess(restore, previousTemplate)
		} else {
			setXrayProcess(next, "")
		}
		return err
	}
	setXrayProcess(next, template)
	xrayTemplateDirty.Store(false)

	return nil
}

// ErrXrayNotRunning means there is no running Xray process to stop.
var ErrXrayNotRunning = errors.New("xray is not running")

// StopXray stops the running Xray process.
func (s *XrayService) StopXray() error {
	runtimeMaintenanceMu.Lock()
	defer runtimeMaintenanceMu.Unlock()
	return s.stopXray()
}

func (s *XrayService) stopXray() error {
	lock.Lock()
	defer lock.Unlock()
	isManuallyStopped.Store(true)
	logger.Debug("Attempting to stop Xray...")
	p := currentXrayProcess()
	if p != nil && p.IsRunning() {
		return p.Stop()
	}
	return ErrXrayNotRunning
}

// SetToNeedRestart marks that Xray needs to be restarted.
func (s *XrayService) SetToNeedRestart() {
	isNeedXrayRestart.Store(true)
}

// IsNeedRestartAndSetFalse checks if restart is needed and resets the flag to false.
func (s *XrayService) IsNeedRestartAndSetFalse() bool {
	if isManuallyStopped.Load() {
		return false
	}
	return isNeedXrayRestart.CompareAndSwap(true, false)
}

// IsXrayTemplateRestartPending reports whether xrayTemplateConfig was saved or
// an Xray restart was marked pending since the last successful Xray start.
func IsXrayTemplateRestartPending() bool {
	return xrayTemplateDirty.Load() || isNeedXrayRestart.Load()
}
func (s *XrayService) DidXrayCrash() bool {
	return !s.IsXrayRunning() && !isManuallyStopped.Load()
}
