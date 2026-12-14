package sub

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/json_util"
	"github.com/superaddmin/SuperXray-gui/v2/util/random"
	"github.com/superaddmin/SuperXray-gui/v2/util/xraycompat"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

//go:embed default.json
var defaultJson string

// SubJsonService handles JSON subscription configuration generation and management.
type SubJsonService struct {
	configJson       map[string]any
	defaultOutbounds []json_util.RawMessage
	fragmentOrNoises bool
	mux              string

	inboundService service.InboundService
	SubService     *SubService
}

// NewSubJsonService creates a new JSON subscription service with the given configuration.
func NewSubJsonService(fragment string, noises string, mux string, rules string, subService *SubService) *SubJsonService {
	var configJson map[string]any
	var defaultOutbounds []json_util.RawMessage
	if !decodeJSONString(defaultJson, &configJson, "default subscription config") {
		configJson = map[string]any{}
	}
	if outboundSlices, ok := configJson["outbounds"].([]any); ok {
		for _, defaultOutbound := range outboundSlices {
			jsonBytes, _ := json.Marshal(defaultOutbound)
			defaultOutbounds = append(defaultOutbounds, jsonBytes)
		}
	}

	fragmentOrNoises := false
	if fragment != "" || noises != "" {
		fragmentOrNoises = true
		defaultOutboundsSettings := map[string]interface{}{
			"domainStrategy": "UseIP",
			"redirect":       "",
		}

		if fragment != "" && json.Valid([]byte(fragment)) {
			defaultOutboundsSettings["fragment"] = json_util.RawMessage(fragment)
		}

		if noises != "" && json.Valid([]byte(noises)) {
			defaultOutboundsSettings["noises"] = json_util.RawMessage(noises)
		}

		defaultDirectOutbound := map[string]interface{}{
			"protocol": "freedom",
			"settings": defaultOutboundsSettings,
			"tag":      "direct_out",
		}
		jsonBytes, _ := json.MarshalIndent(defaultDirectOutbound, "", "  ")
		defaultOutbounds = append(defaultOutbounds, jsonBytes)
	}

	if rules != "" {
		var newRules []any
		routing, _ := configJson["routing"].(map[string]any)
		defaultRules, _ := routing["rules"].([]any)
		if !decodeJSONString(rules, &newRules, "subscription routing rules") {
			newRules = nil
		}
		defaultRules = append(newRules, defaultRules...)
		routing["rules"] = defaultRules
		configJson["routing"] = routing
	}

	validatedMux := ""
	mux = strings.TrimSpace(mux)
	if strings.HasPrefix(mux, "{") && json.Valid([]byte(mux)) {
		validatedMux = mux
	}

	return &SubJsonService{
		configJson:       configJson,
		defaultOutbounds: defaultOutbounds,
		fragmentOrNoises: fragmentOrNoises,
		mux:              validatedMux,
		SubService:       subService,
	}
}

// GetJson generates a JSON subscription configuration for the given subscription ID and host.
func (s *SubJsonService) GetJson(subId string, host string) (string, string, error) {
	inbounds, err := s.SubService.getInboundsBySubId(subId)
	if err != nil || len(inbounds) == 0 {
		return "", "", err
	}

	configArray, traffic := s.buildJSONConfigs(inbounds, subId, host)
	if len(configArray) == 0 {
		return "", "", nil
	}
	var payload any = configArray
	if len(configArray) == 1 {
		payload = configArray[0]
	}
	finalJSON, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", "", err
	}
	header := fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", traffic.Up, traffic.Down, traffic.Total, traffic.ExpiryTime/1000)
	return string(finalJSON), header, nil
}

func (s *SubJsonService) buildJSONConfigs(inbounds []*model.Inbound, subId, host string) ([]json_util.RawMessage, xray.ClientTraffic) {
	var traffic xray.ClientTraffic
	var clientTraffics []xray.ClientTraffic
	var configArray []json_util.RawMessage

	// Prepare Inbounds
	for _, inbound := range inbounds {
		if inbound.Protocol == model.WireGuard {
			if len(inbound.Listen) > 0 && inbound.Listen[0] == '@' {
				listen, port, streamSettings, err := s.SubService.getFallbackMaster(inbound.Listen, inbound.StreamSettings)
				if err == nil {
					inbound.Listen = listen
					inbound.Port = port
					inbound.StreamSettings = streamSettings
				}
			}
			peers, err := wireguardPeersBySubID(inbound, subId)
			if err != nil {
				logger.Error("SubJsonService - WireGuard peers: Unable to get peers from inbound")
				continue
			}
			for _, peer := range peers {
				if config := s.genWireguard(inbound, peer, host); config != nil {
					newConfigJson := make(map[string]any)
					maps.Copy(newConfigJson, s.configJson)
					newConfigJson["outbounds"] = append([]json_util.RawMessage{config}, s.defaultOutbounds...)
					newConfigJson["remarks"] = s.SubService.genRemark(inbound, peer.Email, "")
					newConfig, _ := json.MarshalIndent(newConfigJson, "", "  ")
					configArray = append(configArray, newConfig)
				}
			}
			continue
		}
		if isProxyAccountProtocol(inbound.Protocol) {
			accounts, err := proxyAccountsBySubID(inbound, subId)
			if err != nil {
				logger.Error("SubJsonService - Proxy accounts: Unable to get accounts from inbound")
				continue
			}
			for _, account := range accounts {
				newConfigs := s.getProxyAccountConfigs(inbound, account, host)
				configArray = append(configArray, newConfigs...)
			}
			continue
		}

		clients, err := s.inboundService.GetClients(inbound)
		if err != nil {
			logger.Error("SubJsonService - GetClients: Unable to get clients from inbound")
		}
		if clients == nil {
			continue
		}
		workingInbound := *inbound
		workingInbound.ClientStats = subscriptionClientStats(clients, inbound.ClientStats)
		inbound = &workingInbound
		if len(inbound.Listen) > 0 && inbound.Listen[0] == '@' {
			listen, port, streamSettings, err := s.SubService.getFallbackMaster(inbound.Listen, inbound.StreamSettings)
			if err == nil {
				inbound.Listen = listen
				inbound.Port = port
				inbound.StreamSettings = streamSettings
			}
		}

		for _, client := range clients {
			if client.Enable && client.SubID == subId {
				clientTraffics = append(clientTraffics, s.SubService.getClientTraffics(inbound.ClientStats, client.Email))
				newConfigs := s.getConfig(inbound, client, host)
				configArray = append(configArray, newConfigs...)
			}
		}
	}

	// Prepare statistics
	for index, clientTraffic := range clientTraffics {
		if index == 0 {
			traffic.Up = clientTraffic.Up
			traffic.Down = clientTraffic.Down
			traffic.Total = clientTraffic.Total
			if clientTraffic.ExpiryTime > 0 {
				traffic.ExpiryTime = clientTraffic.ExpiryTime
			}
		} else {
			traffic.Up += clientTraffic.Up
			traffic.Down += clientTraffic.Down
			if traffic.Total == 0 || clientTraffic.Total == 0 {
				traffic.Total = 0
			} else {
				traffic.Total += clientTraffic.Total
			}
			if clientTraffic.ExpiryTime != traffic.ExpiryTime {
				traffic.ExpiryTime = 0
			}
		}
	}

	return configArray, traffic
}

func (s *SubJsonService) getConfig(inbound *model.Inbound, client model.Client, host string) []json_util.RawMessage {
	var newJsonArray []json_util.RawMessage
	stream, unsupportedTLS := s.streamData(inbound.StreamSettings)
	if stream == nil {
		return nil
	}

	externalProxies, ok := stream["externalProxy"].([]any)
	if !ok || len(externalProxies) == 0 {
		externalProxies = []any{
			map[string]any{
				"forceTls": "same",
				"dest":     resolveTargetAddress(inbound.Listen, host),
				"port":     float64(inbound.Port),
				"remark":   "",
			},
		}
	}

	delete(stream, "externalProxy")

	for _, ep := range externalProxies {
		entry, ok := parseExternalProxyEntry(ep)
		if !ok {
			continue
		}
		workingInbound := *inbound
		workingInbound.Listen = entry.Dest
		workingInbound.Port = entry.Port
		newStream := cloneMap(stream)
		switch entry.ForceTLS {
		case "tls":
			if newStream["security"] != "tls" {
				newStream["security"] = "tls"
				newStream["tlsSettings"] = map[string]any{}
				delete(newStream, "realitySettings")
			}
		case "none":
			if newStream["security"] != "none" {
				newStream["security"] = "none"
				delete(newStream, "tlsSettings")
				delete(newStream, "realitySettings")
			}
		}
		if newStream["security"] == "tls" {
			tls, _ := newStream["tlsSettings"].(map[string]any)
			tls = cloneMap(tls)
			if tls == nil {
				tls = map[string]any{}
			}
			if suites, ok := entry.Raw["cipherSuites"].(string); ok && suites != "" {
				tls["cipherSuites"] = suites
			}
			if fingerprint, ok := entry.Raw["fingerprint"].(string); ok {
				tls["fingerprint"] = fingerprint
			}
			if suites, _ := tls["cipherSuites"].(string); suites != "" {
				if fingerprint, _ := tls["fingerprint"].(string); fingerprint == "" {
					tls["fingerprint"] = "unsafe"
				}
			}
			newStream["tlsSettings"] = tls
		}
		if unsupportedTLS && (newStream["security"] == "tls" || workingInbound.Protocol == model.Hysteria || workingInbound.Protocol == model.Hysteria2) {
			logger.Warning("SubJsonService: skipped TLS node because target Xray no longer supports allowInsecure=true; configure certificate verification or pinnedPeerCertSha256 before exporting Xray JSON")
			continue
		}
		streamSettings, _ := json.MarshalIndent(newStream, "", "  ")

		var newOutbounds []json_util.RawMessage

		switch workingInbound.Protocol {
		case "vmess":
			newOutbounds = append(newOutbounds, s.genVnext(&workingInbound, streamSettings, client))
		case "vless":
			outbound := s.genVless(&workingInbound, streamSettings, client)
			if outbound == nil {
				continue
			}
			newOutbounds = append(newOutbounds, outbound)
		case "trojan", "shadowsocks":
			newOutbounds = append(newOutbounds, s.genServer(&workingInbound, streamSettings, client))
		case "hysteria", "hysteria2":
			outbound := s.genHy(&workingInbound, newStream, client)
			if outbound == nil {
				continue
			}
			newOutbounds = append(newOutbounds, outbound)
		}

		newOutbounds = append(newOutbounds, s.defaultOutbounds...)
		newConfigJson := make(map[string]any)
		maps.Copy(newConfigJson, s.configJson)

		newConfigJson["outbounds"] = newOutbounds
		newConfigJson["remarks"] = s.SubService.genRemark(&workingInbound, client.Email, entry.Remark)

		newConfig, _ := json.MarshalIndent(newConfigJson, "", "  ")
		newJsonArray = append(newJsonArray, newConfig)
	}

	return newJsonArray
}

func (s *SubJsonService) getProxyAccountConfigs(inbound *model.Inbound, account proxyAccount, host string) []json_util.RawMessage {
	var newJsonArray []json_util.RawMessage
	workingInbound := *inbound
	workingInbound.Listen = resolveTargetAddress(workingInbound.Listen, host)

	var newOutbounds []json_util.RawMessage
	switch workingInbound.Protocol {
	case model.HTTP:
		newOutbounds = append(newOutbounds, s.genHTTPOutbound(&workingInbound, account))
	case model.Mixed:
		newOutbounds = append(newOutbounds, s.genSocksOutbound(&workingInbound, account))
	default:
		return nil
	}
	newOutbounds = append(newOutbounds, s.defaultOutbounds...)

	newConfigJson := make(map[string]any)
	maps.Copy(newConfigJson, s.configJson)
	newConfigJson["outbounds"] = newOutbounds
	newConfigJson["remarks"] = s.SubService.genProxyAccountRemark(&workingInbound, account, "")

	newConfig, _ := json.MarshalIndent(newConfigJson, "", "  ")
	newJsonArray = append(newJsonArray, newConfig)
	return newJsonArray
}

func (s *SubJsonService) streamData(stream string) (map[string]any, bool) {
	var streamSettings map[string]any
	if !decodeJSONString(stream, &streamSettings, "json subscription stream settings") {
		return nil, false
	}
	unsupportedTLS := false
	security, _ := streamSettings["security"].(string)
	// Only export the active, client-facing projection. Imported settings can
	// retain credentials in an inactive server transport block.
	tlsSettings, _ := streamSettings["tlsSettings"].(map[string]any)
	realitySettings, _ := streamSettings["realitySettings"].(map[string]any)
	for key := range streamSettings {
		if strings.EqualFold(key, "tlsSettings") || strings.EqualFold(key, "realitySettings") {
			delete(streamSettings, key)
		}
	}
	switch security {
	case "tls":
		clientSettings, _ := tlsSettings["settings"].(map[string]any)
		legacyInsecure, _ := tlsSettings["allowInsecure"].(bool)
		clientInsecure, _ := clientSettings["allowInsecure"].(bool)
		unsupportedTLS = legacyInsecure || clientInsecure
		streamSettings["tlsSettings"] = s.tlsData(tlsSettings)
	case "reality":
		streamSettings["realitySettings"] = s.realityData(realitySettings)
	}
	delete(streamSettings, "sockopt")
	if finalmask, ok := streamSettings["finalmask"].(map[string]any); ok {
		clientMask := xraycompat.ClientFinalMask(finalmask)
		if len(clientMask) == 0 {
			delete(streamSettings, "finalmask")
		} else {
			streamSettings["finalmask"] = clientMask
		}
	}
	if drive, ok := streamSettings["xdriveSettings"].(map[string]any); ok && drive["service"] == "Google Drive" {
		drive["service"] = "google-drive"
	}

	if s.fragmentOrNoises {
		streamSettings["sockopt"] = json_util.RawMessage(`{"dialerProxy": "direct_out", "tcpKeepAliveIdle": 100}`)
	}

	// remove proxy protocol
	network, _ := streamSettings["network"].(string)
	switch network {
	case "tcp":
		streamSettings["tcpSettings"] = s.removeAcceptProxy(streamSettings["tcpSettings"])
	case "ws":
		streamSettings["wsSettings"] = s.removeAcceptProxy(streamSettings["wsSettings"])
	case "httpupgrade":
		streamSettings["httpupgradeSettings"] = s.removeAcceptProxy(streamSettings["httpupgradeSettings"])
	}
	return streamSettings, unsupportedTLS
}

func (s *SubJsonService) removeAcceptProxy(setting any) map[string]any {
	netSettings, ok := setting.(map[string]any)
	if ok {
		delete(netSettings, "acceptProxyProtocol")
	}
	return netSettings
}

func (s *SubJsonService) tlsData(tData map[string]any) map[string]any {
	tlsData := make(map[string]any, 1)
	tlsClientSettings, _ := tData["settings"].(map[string]any)

	tlsData["serverName"] = tData["serverName"]
	tlsData["alpn"] = tData["alpn"]
	if fingerprint, ok := tlsClientSettings["fingerprint"].(string); ok {
		tlsData["fingerprint"] = fingerprint
	}
	if ciphers, ok := tData["cipherSuites"].(string); ok && strings.TrimSpace(ciphers) != "" {
		tlsData["cipherSuites"] = ciphers
		if fingerprint, _ := tlsData["fingerprint"].(string); fingerprint == "" {
			tlsData["fingerprint"] = "unsafe"
		}
	}
	if pins, ok := pinnedSha256List(tlsClientSettings); ok {
		// Current Xray clients parse this as a comma-separated string. Keeping
		// the panel's legacy array input here preserves imports on older cores.
		tlsData["pinnedPeerCertSha256"] = strings.Join(pins, ",")
	}
	return tlsData
}

func pinnedSha256List(settings map[string]any) ([]string, bool) {
	raw, ok := settings["pinnedPeerCertSha256"]
	if !ok || raw == nil {
		return nil, false
	}
	var values []string
	switch pins := raw.(type) {
	case string:
		for _, value := range strings.Split(pins, ",") {
			if value = strings.TrimSpace(value); value != "" {
				values = append(values, value)
			}
		}
	case []string:
		values = append(values, pins...)
	case []any:
		for _, value := range pins {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				values = append(values, strings.TrimSpace(text))
			}
		}
	}
	return values, len(values) > 0
}

func (s *SubJsonService) realityData(rData map[string]any) map[string]any {
	rltyData := make(map[string]any, 1)
	rltyClientSettings, _ := rData["settings"].(map[string]any)

	rltyData["show"] = false
	rltyData["publicKey"] = rltyClientSettings["publicKey"]
	rltyData["fingerprint"] = rltyClientSettings["fingerprint"]
	rltyData["mldsa65Verify"] = rltyClientSettings["mldsa65Verify"]

	// Set random data
	rltyData["spiderX"] = "/" + random.Seq(15)
	shortIds := subscriptionStrings(rData["shortIds"])
	if len(shortIds) > 0 {
		rltyData["shortId"] = shortIds[random.Num(len(shortIds))]
	} else {
		rltyData["shortId"] = ""
	}
	serverNames := subscriptionStrings(rData["serverNames"])
	if len(serverNames) > 0 {
		rltyData["serverName"] = serverNames[random.Num(len(serverNames))]
	} else {
		rltyData["serverName"] = ""
	}

	return rltyData
}

func (s *SubJsonService) genVnext(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}
	usersData := make([]UserVnext, 1)

	usersData[0].ID = client.ID
	usersData[0].Email = client.Email
	usersData[0].Security = client.Security
	vnextData := make([]VnextSetting, 1)
	vnextData[0] = VnextSetting{
		Address: inbound.Listen,
		Port:    inbound.Port,
		Users:   usersData,
	}

	outbound.Protocol = string(inbound.Protocol)
	outbound.Tag = "proxy"
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings
	outbound.Settings = map[string]any{
		"vnext": vnextData,
	}

	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genVless(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}
	outbound.Protocol = string(inbound.Protocol)
	outbound.Tag = "proxy"
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings

	// Add encryption for VLESS outbound from inbound settings
	var inboundSettings map[string]any
	if !decodeJSONString(inbound.Settings, &inboundSettings, "json subscription inbound settings") {
		inboundSettings = map[string]any{}
	}
	encryption, _ := inboundSettings["encryption"].(string)
	if encryption == "" {
		encryption = "none"
	}

	user := map[string]any{
		"id":         client.ID,
		"level":      8,
		"encryption": encryption,
	}
	network := ""
	security := ""
	var stream map[string]any
	if json.Unmarshal(streamSettings, &stream) == nil {
		network, _ = stream["network"].(string)
		security, _ = stream["security"].(string)
	}
	if network == "xdrive" {
		if encryption == "none" {
			logger.Warning("SubJsonService: skipped XDRIVE node without VLESS client encryption")
			return nil
		}
		if !xraycompat.XDriveMuxValid(s.mux) {
			outbound.Mux = json_util.RawMessage(`{"enabled":true}`)
		}
	}
	if client.Flow != "" && strings.EqualFold(network, "tcp") &&
		(strings.EqualFold(security, "tls") || strings.EqualFold(security, "reality")) {
		user["flow"] = client.Flow
		if outbound.Mux != nil {
			var mux map[string]any
			if json.Unmarshal(outbound.Mux, &mux) == nil && mux != nil {
				mux["concurrency"] = -1
				if raw, err := json.Marshal(mux); err == nil {
					outbound.Mux = raw
				}
			}
		}
	}

	vnext := map[string]any{
		"address": inbound.Listen,
		"port":    inbound.Port,
		"users":   []any{user},
	}

	outbound.Settings = map[string]any{
		"vnext": []any{vnext},
	}
	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genServer(inbound *model.Inbound, streamSettings json_util.RawMessage, client model.Client) json_util.RawMessage {
	outbound := Outbound{}

	serverData := make([]ServerSetting, 1)
	serverData[0] = ServerSetting{
		Address:  inbound.Listen,
		Port:     inbound.Port,
		Level:    8,
		Password: client.Password,
	}

	if inbound.Protocol == model.Shadowsocks {
		var inboundSettings map[string]any
		if !decodeJSONString(inbound.Settings, &inboundSettings, "json subscription shadowsocks settings") {
			inboundSettings = map[string]any{}
		}
		method, _ := inboundSettings["method"].(string)
		serverData[0].Method = method

		// server password in multi-user 2022 protocols
		if strings.HasPrefix(method, "2022") {
			if serverPassword, ok := inboundSettings["password"].(string); ok {
				serverData[0].Password = fmt.Sprintf("%s:%s", serverPassword, client.Password)
			}
		}
	}

	outbound.Protocol = string(inbound.Protocol)
	outbound.Tag = "proxy"
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	outbound.StreamSettings = streamSettings
	outbound.Settings = map[string]any{
		"servers": serverData,
	}

	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genHy(inbound *model.Inbound, newStream map[string]any, client model.Client) json_util.RawMessage {
	outbound := Outbound{}

	outbound.Protocol = string(inbound.Protocol.XrayProtocol())
	outbound.Tag = "proxy"

	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}

	var settings, stream map[string]any
	if !decodeJSONString(inbound.Settings, &settings, "json subscription hysteria settings") {
		settings = map[string]any{}
	}
	version, _ := settings["version"].(float64)
	outbound.Settings = map[string]any{
		"version": int(version),
		"address": inbound.Listen,
		"port":    inbound.Port,
	}

	if !decodeJSONString(inbound.StreamSettings, &stream, "json subscription hysteria stream settings") {
		return nil
	}
	hyStream, _ := stream["hysteriaSettings"].(map[string]any)
	outHyStream := map[string]any{
		"version": int(version),
		"auth":    client.Auth,
	}
	if udpIdleTimeout, ok := hyStream["udpIdleTimeout"].(float64); ok {
		outHyStream["udpIdleTimeout"] = int(udpIdleTimeout)
	}
	newStream["hysteriaSettings"] = outHyStream

	if finalmask, ok := hyStream["finalmask"].(map[string]any); ok {
		newStream["finalmask"] = finalmask
	}

	newStream["network"] = "hysteria"
	newStream["security"] = "tls"

	outbound.StreamSettings, _ = json.MarshalIndent(newStream, "", "  ")

	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func (s *SubJsonService) genHTTPOutbound(inbound *model.Inbound, account proxyAccount) json_util.RawMessage {
	return s.genProxyAccountOutbound("http", inbound, account)
}

func (s *SubJsonService) genSocksOutbound(inbound *model.Inbound, account proxyAccount) json_util.RawMessage {
	return s.genProxyAccountOutbound("socks", inbound, account)
}

func (s *SubJsonService) genProxyAccountOutbound(protocol string, inbound *model.Inbound, account proxyAccount) json_util.RawMessage {
	outbound := Outbound{
		Protocol: protocol,
		Tag:      "proxy",
		Settings: map[string]any{
			"servers": []any{proxyAccountOutboundServer(inbound, account)},
		},
	}
	if s.mux != "" {
		outbound.Mux = json_util.RawMessage(s.mux)
	}
	result, _ := json.MarshalIndent(outbound, "", "  ")
	return result
}

func proxyAccountOutboundServer(inbound *model.Inbound, account proxyAccount) map[string]any {
	server := map[string]any{
		"address": inbound.Listen,
		"port":    inbound.Port,
	}
	if proxyAccountUsesAuth(account) {
		server["users"] = []any{map[string]any{
			"user": account.User,
			"pass": account.Pass,
		}}
	}
	return server
}

type Outbound struct {
	Protocol       string               `json:"protocol"`
	Tag            string               `json:"tag"`
	StreamSettings json_util.RawMessage `json:"streamSettings"`
	Mux            json_util.RawMessage `json:"mux,omitempty"`
	Settings       map[string]any       `json:"settings,omitempty"`
}

type VnextSetting struct {
	Address string      `json:"address"`
	Port    int         `json:"port"`
	Users   []UserVnext `json:"users"`
}

type UserVnext struct {
	ID       string `json:"id"`
	Email    string `json:"email,omitempty"`
	Security string `json:"security,omitempty"`
}

type ServerSetting struct {
	Password string `json:"password"`
	Level    int    `json:"level"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Flow     string `json:"flow,omitempty"`
	Method   string `json:"method,omitempty"`
}
