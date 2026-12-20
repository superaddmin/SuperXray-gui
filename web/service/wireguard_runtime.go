package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/util/json_util"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func isWireGuardInbound(in *model.Inbound) bool {
	return in != nil && strings.EqualFold(string(in.Protocol), string(model.WireGuard))
}

func runtimeAccountEnabled(account map[string]any) bool {
	enabled, exists := account["enable"]
	return !exists || enabled == true
}

// A missing/malformed legacy peer list is not proof that the listener is absent.
func activeWireGuardPeerCount(in *model.Inbound) int {
	if !isWireGuardInbound(in) || !in.Enable {
		return 0
	}
	var settings map[string]any
	if decodeInboundJSON(in.Settings, &settings) != nil {
		return -1
	}
	peers, ok := settings["peers"].([]any)
	if !ok {
		return -1
	}
	count := 0
	for _, item := range peers {
		peer, ok := item.(map[string]any)
		if !ok {
			return -1
		}
		if runtimeAccountEnabled(peer) {
			count++
		}
	}
	return count
}

func shouldRemoveRuntimeInbound(previous *model.Inbound) bool {
	// A disabled last peer removes the listener without changing inbound.Enable.
	// Do not infer absence from a quota or expiry that may just have elapsed.
	return previous != nil && previous.Enable &&
		(!isWireGuardInbound(previous) || activeWireGuardPeerCount(previous) != 0)
}

// Validate the exact projected candidate before committing or removing the
// previous listener. The linked gRPC builder and installed core can differ.
func preflightWireGuardInbound(in *model.Inbound) error {
	if !isWireGuardInbound(in) || !in.Enable {
		return nil
	}
	projected, err := projectRuntimeInbound(in, nil)
	if err != nil {
		return errors.New("wireguard: cannot project peer settings")
	}
	if projected == nil {
		return nil
	}
	cfg, err := projected.BuildXrayInboundConfig()
	if err != nil {
		return errors.New("wireguard: invalid inbound configuration")
	}
	payload, err := json.Marshal(cfg)
	if err != nil {
		return errors.New("wireguard: cannot encode inbound configuration")
	}
	if _, err := xray.BuildAddInboundRequest(payload); err != nil {
		return errors.New("wireguard: invalid Xray API configuration, check listen, port and settings")
	}
	candidate := &xray.Config{
		InboundConfigs:  []xray.InboundConfig{*cfg},
		OutboundConfigs: json_util.RawMessage(`[{"protocol":"freedom"}]`),
	}
	if err := xray.ValidateConfig(candidate); err != nil {
		return fmt.Errorf("wireguard preflight: %w", err)
	}
	return nil
}
