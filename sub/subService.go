package sub

import (
	"encoding/base64"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-json"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/common"
	"github.com/superaddmin/SuperXray-gui/v2/util/random"
	"github.com/superaddmin/SuperXray-gui/v2/util/trustedproxy"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

// SubService provides business logic for generating subscription links and managing subscription data.
type SubService struct {
	address        string
	showInfo       bool
	remarkModel    string
	datepicker     string
	inboundService service.InboundService
	settingService service.SettingService
}

// withRequestContext returns a per-request service copy carrying request-derived subscription state.
func (s *SubService) withRequestContext(address string, datepicker string) *SubService {
	scoped := *s
	scoped.address = address
	scoped.datepicker = datepicker
	return &scoped
}

// NewSubService creates a new subscription service with the given configuration.
func NewSubService(showInfo bool, remarkModel string) *SubService {
	return &SubService{
		showInfo:    showInfo,
		remarkModel: remarkModel,
	}
}

// GetSubs retrieves subscription links for a given subscription ID and host.
func (s *SubService) GetSubs(subId string, host string) ([]string, int64, xray.ClientTraffic, error) {
	inbounds, err := s.getInboundsBySubId(subId)
	if err != nil {
		return nil, 0, xray.ClientTraffic{}, err
	}

	if len(inbounds) == 0 {
		return nil, 0, xray.ClientTraffic{}, common.NewError("No inbounds found with ", subId)
	}
	links, lastOnline, traffic := s.linkRenderer(host).buildLinks(inbounds, subId)
	return links, lastOnline, traffic, nil
}

func (s *SubService) linkRenderer(host string) *SubService {
	datepicker, err := s.settingService.GetDatepicker()
	if err != nil {
		datepicker = "gregorian"
	}
	return s.withRequestContext(host, datepicker)
}

func (s *SubService) buildLinks(inbounds []*model.Inbound, subId string) ([]string, int64, xray.ClientTraffic) {
	var result []string
	var traffic xray.ClientTraffic
	var lastOnline int64
	var clientTraffics []xray.ClientTraffic
	for _, inbound := range inbounds {
		if inbound.Protocol == model.WireGuard {
			if len(inbound.Listen) > 0 && inbound.Listen[0] == '@' {
				listen, port, streamSettings, err := s.getFallbackMaster(inbound.Listen, inbound.StreamSettings)
				if err == nil {
					inbound.Listen = listen
					inbound.Port = port
					inbound.StreamSettings = streamSettings
				}
			}
			peers, err := wireguardPeersBySubID(inbound, subId)
			if err != nil {
				logger.Error("SubService - WireGuard peers: Unable to get peers from inbound")
				continue
			}
			for _, peer := range peers {
				if link := s.genWireguardConfig(inbound, peer); link != "" {
					result = append(result, link)
				}
			}
			continue
		}
		if isProxyAccountProtocol(inbound.Protocol) {
			accounts, err := proxyAccountsBySubID(inbound, subId)
			if err != nil {
				logger.Error("SubService - Proxy accounts: Unable to get accounts from inbound")
				continue
			}
			for _, account := range accounts {
				var link string
				switch inbound.Protocol {
				case model.HTTP:
					link = s.genHTTPProxyLink(inbound, account)
				case model.Mixed:
					link = s.genSocks5ProxyLink(inbound, account)
				}
				if link != "" {
					result = append(result, link)
				}
			}
			continue
		}

		clients, err := s.inboundService.GetClients(inbound)
		if err != nil {
			logger.Error("SubService - GetClients: Unable to get clients from inbound")
		}
		if clients == nil {
			continue
		}
		workingInbound := *inbound
		workingInbound.ClientStats = subscriptionClientStats(clients, inbound.ClientStats)
		inbound = &workingInbound
		if len(inbound.Listen) > 0 && inbound.Listen[0] == '@' {
			listen, port, streamSettings, err := s.getFallbackMaster(inbound.Listen, inbound.StreamSettings)
			if err == nil {
				inbound.Listen = listen
				inbound.Port = port
				inbound.StreamSettings = streamSettings
			}
		}
		for _, client := range clients {
			if client.Enable && client.SubID == subId {
				if links := s.getLink(inbound, client); links != "" {
					result = append(result, links)
				}
				ct := s.getClientTraffics(inbound.ClientStats, client.Email)
				clientTraffics = append(clientTraffics, ct)
				if ct.LastOnline > lastOnline {
					lastOnline = ct.LastOnline
				}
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
	return result, lastOnline, traffic
}

func (s *SubService) getInboundsBySubId(subId string) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	// SQLite's one-argument TRIM only removes spaces. Match the whitespace
	// accepted by strings.TrimSpace when reading proxy account aliases.
	const spaces = " \t\n\v\f\r\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"
	// allow "hysteria2" so imports stored with the literal v2 protocol
	// string still surface here (#4081). WireGuard stores subscription
	// metadata on settings.peers instead of settings.clients.
	err := db.Model(model.Inbound{}).Preload("ClientStats").Where(`
		enable = ? AND (
			(
				protocol IN ?
				AND EXISTS (
					SELECT 1 FROM JSON_EACH(JSON_EXTRACT(inbounds.settings, '$.clients')) AS client
					WHERE JSON_EXTRACT(client.value, '$.subId') = ?
				)
			)
			OR (
				protocol IN ?
				AND (
					COALESCE(
						NULLIF(TRIM(JSON_EXTRACT(inbounds.settings, '$.subId'), ?), ''),
						NULLIF(TRIM(JSON_EXTRACT(inbounds.settings, '$.subID'), ?), ''),
						NULLIF(TRIM(JSON_EXTRACT(inbounds.settings, '$.sub_id'), ?), '')
					) = ?
					OR EXISTS (
						SELECT 1 FROM JSON_EACH(JSON_EXTRACT(inbounds.settings, '$.accounts')) AS account
						WHERE COALESCE(
							NULLIF(TRIM(JSON_EXTRACT(account.value, '$.subId'), ?), ''),
							NULLIF(TRIM(JSON_EXTRACT(account.value, '$.subID'), ?), ''),
							NULLIF(TRIM(JSON_EXTRACT(account.value, '$.sub_id'), ?), '')
						) = ?
					)
				)
			)
			OR (
				protocol IN ?
				AND EXISTS (
					SELECT 1 FROM JSON_EACH(JSON_EXTRACT(inbounds.settings, '$.peers')) AS peer
					WHERE JSON_EXTRACT(peer.value, '$.subId') = ?
				)
			)
		)`, true, subscriptionStandardClientProtocols(), subId, subscriptionProxyAccountProtocols(),
		spaces, spaces, spaces, subId, spaces, spaces, spaces, subId, subscriptionPeerProtocols(), subId).Find(&inbounds).Error
	if err != nil {
		return nil, err
	}
	return inbounds, nil
}

// Traffic is keyed only by email. Never attribute a shared or empty key to
// an individual subscriber, even when the other matching client is disabled.
func subscriptionClientStats(clients []model.Client, stats []xray.ClientTraffic) []xray.ClientTraffic {
	if len(stats) == 0 {
		return nil
	}
	counts := make(map[string]int, len(clients))
	for _, client := range clients {
		counts[client.Email]++
	}
	var visible []xray.ClientTraffic
	for _, stat := range stats {
		if strings.TrimSpace(stat.Email) != "" && counts[stat.Email] == 1 {
			visible = append(visible, stat)
		}
	}
	return visible
}

func (s *SubService) getClientTraffics(traffics []xray.ClientTraffic, email string) xray.ClientTraffic {
	for _, traffic := range traffics {
		if traffic.Email == email {
			return traffic
		}
	}
	return xray.ClientTraffic{}
}

func (s *SubService) getFallbackMaster(dest string, streamSettings string) (string, int, string, error) {
	db := database.GetDB()
	var inbound model.Inbound
	err := db.Model(model.Inbound{}).
		Where("JSON_TYPE(settings, '$.fallbacks') = 'array'").
		Where("EXISTS (SELECT * FROM json_each(settings, '$.fallbacks') WHERE json_extract(value, '$.dest') = ?)", dest).
		First(&inbound).Error
	if err != nil {
		return "", 0, "", err
	}

	var stream map[string]any
	if !decodeJSONString(streamSettings, &stream, "fallback stream settings") {
		return "", 0, "", fmt.Errorf("invalid fallback stream settings")
	}
	var masterStream map[string]any
	if !decodeJSONString(inbound.StreamSettings, &masterStream, "fallback master stream settings") {
		return "", 0, "", fmt.Errorf("invalid fallback master stream settings")
	}
	stream["security"] = masterStream["security"]
	stream["tlsSettings"] = masterStream["tlsSettings"]
	stream["realitySettings"] = masterStream["realitySettings"]
	stream["externalProxy"] = masterStream["externalProxy"]
	modifiedStream, _ := json.MarshalIndent(stream, "", "  ")

	return inbound.Listen, inbound.Port, string(modifiedStream), nil
}

func (s *SubService) getLink(inbound *model.Inbound, client model.Client) string {
	switch inbound.Protocol {
	case "vmess":
		return s.genVmessLink(inbound, client)
	case "vless":
		return s.genVlessLink(inbound, client)
	case "trojan":
		return s.genTrojanLink(inbound, client)
	case "shadowsocks":
		return s.genShadowsocksLink(inbound, client)
	case "hysteria", "hysteria2":
		return s.genHysteriaLink(inbound, client)
	}
	return ""
}

type NormalizedNode struct {
	Protocol               model.Protocol
	Address                string
	Port                   int
	Client                 model.Client
	Stream                 map[string]any
	Settings               map[string]any
	StreamNetwork          string
	Security               string
	ExternalProxy          []any
	WireguardSettings      wireguardSettings
	WireguardPeer          wireguardPeer
	WireguardClientAddress string
	OriginalInbound        *model.Inbound
}

// Keep the exact client selected by subscription ID. Imported clients can
// share the same (possibly empty) email but have different credentials.
func (s *SubService) normalizeClientNode(inbound *model.Inbound, client model.Client) (NormalizedNode, bool) {
	clients, err := s.inboundService.GetClients(inbound)
	if err != nil || !slices.Contains(clients, client) {
		return NormalizedNode{}, false
	}
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	settings := map[string]any{}
	if inbound.Settings != "" {
		if !decodeJSONString(inbound.Settings, &settings, "normalized inbound settings") {
			settings = map[string]any{}
		}
	}
	network, _ := stream["network"].(string)
	security, _ := stream["security"].(string)
	externalProxies, _ := stream["externalProxy"].([]any)
	return NormalizedNode{
		Protocol:        inbound.Protocol,
		Address:         s.resolveInboundAddress(inbound),
		Port:            inbound.Port,
		Client:          client,
		Stream:          stream,
		Settings:        settings,
		StreamNetwork:   network,
		Security:        security,
		ExternalProxy:   externalProxies,
		OriginalInbound: inbound,
	}, true
}

// normalizeWireguardPeerNode 将 WireGuard 入站和 peer 归一化为 peer 订阅编码器可复用的节点模型。
func (s *SubService) normalizeWireguardPeerNode(inbound *model.Inbound, peer wireguardPeer) (NormalizedNode, bool) {
	settings, err := wireguardSettingsFromInbound(inbound)
	if err != nil || !peer.isUsable(settings) {
		return NormalizedNode{}, false
	}
	clientAddress := firstUsableAllowedIP(peer.AllowedIPs)
	if clientAddress == "" {
		return NormalizedNode{}, false
	}
	return NormalizedNode{
		Protocol:               inbound.Protocol,
		Address:                s.resolveInboundAddress(inbound),
		Port:                   inbound.Port,
		WireguardSettings:      settings,
		WireguardPeer:          peer,
		WireguardClientAddress: clientAddress,
		OriginalInbound:        inbound,
	}, true
}

// Protocol link generators are intentionally ordered as:
// vmess -> vless -> trojan -> shadowsocks -> hysteria.
func (s *SubService) genVmessLink(inbound *model.Inbound, client model.Client) string {
	if inbound.Protocol != model.VMESS {
		return ""
	}
	node, ok := s.normalizeClientNode(inbound, client)
	if !ok {
		return ""
	}
	email := client.Email
	obj := map[string]any{
		"v":    "2",
		"add":  node.Address,
		"port": node.Port,
		"type": "none",
	}
	applyVmessNetworkParams(node.Stream, node.StreamNetwork, obj)
	if finalmask, ok := node.Stream["finalmask"].(map[string]any); ok {
		applyFinalMaskObj(finalmask, obj)
	}
	obj["tls"] = node.Security
	if node.Security == "tls" {
		applyVmessTLSParams(node.Stream, obj)
	}

	obj["id"] = node.Client.ID
	obj["scy"] = node.Client.Security

	if len(node.ExternalProxy) > 0 {
		return s.buildVmessExternalProxyLinks(node.ExternalProxy, obj, inbound, email)
	}

	obj["ps"] = s.genRemark(inbound, email, "")
	return buildVmessLink(obj)
}

func (s *SubService) genVlessLink(inbound *model.Inbound, client model.Client) string {
	if inbound.Protocol != model.VLESS {
		return ""
	}
	node, ok := s.normalizeClientNode(inbound, client)
	if !ok {
		return ""
	}
	email := client.Email
	uuid := node.Client.ID
	params := make(map[string]string)
	params["type"] = node.StreamNetwork

	if encryption, ok := node.Settings["encryption"].(string); ok {
		params["encryption"] = encryption
	}

	applyShareNetworkParams(node.Stream, node.StreamNetwork, params)
	if finalmask, ok := node.Stream["finalmask"].(map[string]any); ok {
		applyFinalMaskParams(finalmask, params)
	}
	switch node.Security {
	case "tls":
		applyShareTLSParams(node.Stream, params)
		if node.StreamNetwork == "tcp" && len(node.Client.Flow) > 0 {
			params["flow"] = node.Client.Flow
		}
	case "reality":
		applyShareRealityParams(node.Stream, params)
		if node.StreamNetwork == "tcp" && len(node.Client.Flow) > 0 {
			params["flow"] = node.Client.Flow
		}
	default:
		params["security"] = "none"
	}

	if len(node.ExternalProxy) > 0 {
		return s.buildExternalProxyURLLinks(
			node.ExternalProxy,
			params,
			node.Security,
			func(dest string, port int) string {
				return fmt.Sprintf("vless://%s@%s", uuid, formatHostPort(dest, port))
			},
			func(ep map[string]any) string {
				remark, _ := ep["remark"].(string)
				return s.genRemark(inbound, email, remark)
			},
		)
	}

	link := fmt.Sprintf("vless://%s@%s", uuid, formatHostPort(node.Address, node.Port))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, ""))
}

func (s *SubService) genTrojanLink(inbound *model.Inbound, client model.Client) string {
	if inbound.Protocol != model.Trojan {
		return ""
	}
	node, ok := s.normalizeClientNode(inbound, client)
	if !ok {
		return ""
	}
	email := client.Email
	password := encodeUserinfo(node.Client.Password)
	params := make(map[string]string)
	params["type"] = node.StreamNetwork

	applyShareNetworkParams(node.Stream, node.StreamNetwork, params)
	if finalmask, ok := node.Stream["finalmask"].(map[string]any); ok {
		applyFinalMaskParams(finalmask, params)
	}
	switch node.Security {
	case "tls":
		applyShareTLSParams(node.Stream, params)
	case "reality":
		applyShareRealityParams(node.Stream, params)
		if node.StreamNetwork == "tcp" && len(node.Client.Flow) > 0 {
			params["flow"] = node.Client.Flow
		}
	default:
		params["security"] = "none"
	}

	if len(node.ExternalProxy) > 0 {
		return s.buildExternalProxyURLLinks(
			node.ExternalProxy,
			params,
			node.Security,
			func(dest string, port int) string {
				return fmt.Sprintf("trojan://%s@%s", password, formatHostPort(dest, port))
			},
			func(ep map[string]any) string {
				remark, _ := ep["remark"].(string)
				return s.genRemark(inbound, email, remark)
			},
		)
	}

	link := fmt.Sprintf("trojan://%s@%s", password, formatHostPort(node.Address, node.Port))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, ""))
}

func (s *SubService) genShadowsocksLink(inbound *model.Inbound, client model.Client) string {
	if inbound.Protocol != model.Shadowsocks {
		return ""
	}
	node, ok := s.normalizeClientNode(inbound, client)
	if !ok {
		return ""
	}
	email := client.Email
	inboundPassword, _ := node.Settings["password"].(string)
	method, _ := node.Settings["method"].(string)
	if method == "" {
		return ""
	}
	params := make(map[string]string)
	params["type"] = node.StreamNetwork

	applyShareNetworkParams(node.Stream, node.StreamNetwork, params)
	if finalmask, ok := node.Stream["finalmask"].(map[string]any); ok {
		applyFinalMaskParams(finalmask, params)
	}

	if node.Security == "tls" {
		applyShareTLSParams(node.Stream, params)
	}

	encPart := fmt.Sprintf("%s:%s", method, node.Client.Password)
	if strings.HasPrefix(method, "2022-") {
		if inboundPassword == "" {
			return ""
		}
		encPart = fmt.Sprintf("%s:%s:%s", method, inboundPassword, node.Client.Password)
	}

	if len(node.ExternalProxy) > 0 {
		proxyParams := cloneStringMap(params)
		proxyParams["security"] = node.Security
		return s.buildExternalProxyURLLinks(
			node.ExternalProxy,
			proxyParams,
			node.Security,
			func(dest string, port int) string {
				return fmt.Sprintf("ss://%s@%s", base64.StdEncoding.EncodeToString([]byte(encPart)), formatHostPort(dest, port))
			},
			func(ep map[string]any) string {
				remark, _ := ep["remark"].(string)
				return s.genRemark(inbound, email, remark)
			},
		)
	}

	link := fmt.Sprintf("ss://%s@%s", base64.StdEncoding.EncodeToString([]byte(encPart)), formatHostPort(node.Address, node.Port))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, ""))
}

func (s *SubService) genHysteriaLink(inbound *model.Inbound, client model.Client) string {
	if !model.IsHysteria(inbound.Protocol) {
		return ""
	}
	node, ok := s.normalizeClientNode(inbound, client)
	if !ok {
		return ""
	}
	email := client.Email
	auth := encodeUserinfo(node.Client.Auth)
	params := make(map[string]string)

	params["security"] = "tls"
	tlsSetting, _ := node.Stream["tlsSettings"].(map[string]any)
	alpns, _ := tlsSetting["alpn"].([]any)
	var alpn []string
	for _, a := range alpns {
		if alpnValue, ok := a.(string); ok && alpnValue != "" {
			alpn = append(alpn, alpnValue)
		}
	}
	if len(alpn) > 0 {
		params["alpn"] = strings.Join(alpn, ",")
	}
	if sniValue, ok := searchKey(tlsSetting, "serverName"); ok {
		params["sni"], _ = sniValue.(string)
	}

	tlsSettings, _ := searchKey(tlsSetting, "settings")
	if tlsSetting != nil {
		if fpValue, ok := searchKey(tlsSettings, "fingerprint"); ok {
			if fp, _ := fpValue.(string); strings.TrimSpace(fp) != "" {
				params["fp"] = fp
			}
		}
		if insecure, ok := searchKey(tlsSettings, "allowInsecure"); ok {
			if insecureValue, ok := insecure.(bool); ok && insecureValue {
				params["insecure"] = "1"
			}
		}
	}

	if finalmask, ok := node.Stream["finalmask"].(map[string]any); ok {
		applyFinalMaskParams(finalmask, params)
		if udpMasks, ok := finalmask["udp"].([]any); ok {
			for _, m := range udpMasks {
				mask, _ := m.(map[string]any)
				if mask == nil || mask["type"] != "salamander" {
					continue
				}
				settings, _ := mask["settings"].(map[string]any)
				if pw, ok := settings["password"].(string); ok && pw != "" {
					params["obfs"] = "salamander"
					params["obfs-password"] = pw
					break
				}
			}
		}
	}
	if hopPorts := hysteriaHopPorts(node.Stream); hopPorts != "" {
		params["mport"] = hopPorts
	}

	version, _ := node.Settings["version"].(float64)
	protocol := "hysteria2"
	if int(version) == 1 {
		protocol = "hysteria"
	}

	if len(node.ExternalProxy) > 0 {
		links := make([]string, 0, len(node.ExternalProxy))
		for _, externalProxy := range node.ExternalProxy {
			entry, ok := parseExternalProxyEntry(externalProxy)
			if !ok {
				continue
			}

			link := fmt.Sprintf("%s://%s@%s", protocol, auth, formatHostPort(entry.Dest, entry.Port))
			links = append(links, buildLinkWithParams(link, params, s.genRemark(inbound, email, entry.Remark)))
		}
		return strings.Join(links, "\n")
	}

	link := fmt.Sprintf("%s://%s@%s", protocol, auth, formatHostPort(node.Address, node.Port))
	return buildLinkWithParams(link, params, s.genRemark(inbound, email, ""))
}

// hysteriaHopPorts reads the current UDP hop mask and the legacy QUIC field.
// Only remote interval hopping maps to Hysteria2 mport / Mihomo ports.
func hysteriaHopPorts(stream map[string]any) string {
	finalmask, _ := stream["finalmask"].(map[string]any)
	if masks, ok := finalmask["udp"].([]any); ok {
		for _, raw := range masks {
			mask, _ := raw.(map[string]any)
			kind, _ := mask["type"].(string)
			if !strings.EqualFold(kind, "udphop") {
				continue
			}
			settings, _ := mask["settings"].(map[string]any)
			mode, _ := settings["mode"].(string)
			for _, part := range strings.Split(mode, ",") {
				if strings.EqualFold(strings.TrimSpace(part), "intervalRemote") {
					if ports, ok := settings["remotePorts"].(string); ok {
						return strings.TrimSpace(ports)
					}
					if port, ok := externalProxyPort(settings["remotePorts"]); ok {
						return strconv.Itoa(port)
					}
					return ""
				}
			}
			return ""
		}
	}
	quicParams, _ := finalmask["quicParams"].(map[string]any)
	udpHop, _ := quicParams["udpHop"].(map[string]any)
	ports, _ := udpHop["ports"].(string)
	return strings.TrimSpace(ports)
}

func formatHostPort(host string, port int) string {
	return net.JoinHostPort(strings.Trim(strings.TrimSpace(host), "[]"), strconv.Itoa(port))
}

func resolveTargetAddress(listen, fallbackHost string) string {
	if listen == "" || listen == "0.0.0.0" || listen == "::" || listen == "::0" {
		return strings.Trim(strings.TrimSpace(fallbackHost), "[]")
	}
	return strings.Trim(strings.TrimSpace(listen), "[]")
}

func (s *SubService) resolveInboundAddress(inbound *model.Inbound) string {
	return resolveTargetAddress(inbound.Listen, s.address)
}

func unmarshalStreamSettings(streamSettings string) map[string]any {
	var stream map[string]any
	if !decodeJSONString(streamSettings, &stream, "stream settings") {
		return map[string]any{}
	}
	return stream
}

func applyPathAndHostParams(settings map[string]any, params map[string]string) {
	params["path"], _ = settings["path"].(string)
	if host, ok := settings["host"].(string); ok && len(host) > 0 {
		params["host"] = host
	} else {
		headers, _ := settings["headers"].(map[string]any)
		params["host"] = searchHost(headers)
	}
}

func applyPathAndHostObj(settings map[string]any, obj map[string]any) {
	obj["path"], _ = settings["path"].(string)
	if host, ok := settings["host"].(string); ok && len(host) > 0 {
		obj["host"] = host
	} else {
		headers, _ := settings["headers"].(map[string]any)
		obj["host"] = searchHost(headers)
	}
}

func applyShareNetworkParams(stream map[string]any, streamNetwork string, params map[string]string) {
	switch streamNetwork {
	case "tcp":
		tcp, _ := stream["tcpSettings"].(map[string]any)
		header, _ := tcp["header"].(map[string]any)
		typeStr, _ := header["type"].(string)
		if typeStr == "http" {
			request, _ := header["request"].(map[string]any)
			if paths := subscriptionStrings(request["path"]); len(paths) > 0 {
				params["path"] = paths[0]
			}
			headers, _ := request["headers"].(map[string]any)
			params["host"] = searchHost(headers)
			params["headerType"] = "http"
		}
	case "kcp":
		applyKcpShareParams(stream, params)
	case "ws":
		ws, _ := stream["wsSettings"].(map[string]any)
		applyPathAndHostParams(ws, params)
	case "grpc":
		grpc, _ := stream["grpcSettings"].(map[string]any)
		params["serviceName"], _ = grpc["serviceName"].(string)
		params["authority"], _ = grpc["authority"].(string)
		if multi, _ := grpc["multiMode"].(bool); multi {
			params["mode"] = "multi"
		}
	case "httpupgrade":
		httpupgrade, _ := stream["httpupgradeSettings"].(map[string]any)
		applyPathAndHostParams(httpupgrade, params)
	case "xhttp":
		xhttp, _ := stream["xhttpSettings"].(map[string]any)
		applyXhttpShareParams(xhttp, params)
	}
}

func applyXhttpShareObj(xhttp map[string]any, obj map[string]any) {
	effective, extra := resolveXhttpShareSettings(xhttp)
	applyPathAndHostObj(effective, obj)
	obj["mode"], _ = effective["mode"].(string)
	if xpb, ok := effective["xPaddingBytes"].(string); ok && len(xpb) > 0 {
		obj["x_padding_bytes"] = xpb
	}
	if obfs, ok := effective["xPaddingObfsMode"].(bool); ok && obfs {
		obj["xPaddingObfsMode"] = true
		for _, field := range []string{"xPaddingKey", "xPaddingHeader", "xPaddingPlacement", "xPaddingMethod"} {
			if v, ok := effective[field].(string); ok && len(v) > 0 {
				obj[field] = v
			}
		}
	}
	if len(extra) > 0 {
		if encoded, err := json.Marshal(extra); err == nil {
			obj["extra"] = string(encoded)
		}
	}
}

func applyVmessNetworkParams(stream map[string]any, network string, obj map[string]any) {
	obj["net"] = network
	switch network {
	case "tcp":
		tcp, _ := stream["tcpSettings"].(map[string]any)
		header, _ := tcp["header"].(map[string]any)
		typeStr, _ := header["type"].(string)
		obj["type"] = typeStr
		if typeStr == "http" {
			request, _ := header["request"].(map[string]any)
			if paths := subscriptionStrings(request["path"]); len(paths) > 0 {
				obj["path"] = paths[0]
			}
			headers, _ := request["headers"].(map[string]any)
			obj["host"] = searchHost(headers)
		}
	case "kcp":
		applyKcpShareObj(stream, obj)
	case "ws":
		ws, _ := stream["wsSettings"].(map[string]any)
		applyPathAndHostObj(ws, obj)
	case "grpc":
		grpc, _ := stream["grpcSettings"].(map[string]any)
		obj["path"], _ = grpc["serviceName"].(string)
		obj["authority"], _ = grpc["authority"].(string)
		if multi, _ := grpc["multiMode"].(bool); multi {
			obj["type"] = "multi"
		}
	case "httpupgrade":
		httpupgrade, _ := stream["httpupgradeSettings"].(map[string]any)
		applyPathAndHostObj(httpupgrade, obj)
	case "xhttp":
		xhttp, _ := stream["xhttpSettings"].(map[string]any)
		applyXhttpShareObj(xhttp, obj)
	}
}

func applyShareTLSParams(stream map[string]any, params map[string]string) {
	params["security"] = "tls"
	tlsSetting, _ := stream["tlsSettings"].(map[string]any)
	alpn := subscriptionStrings(tlsSetting["alpn"])
	if len(alpn) > 0 {
		params["alpn"] = strings.Join(alpn, ",")
	}
	if sniValue, ok := searchKey(tlsSetting, "serverName"); ok {
		params["sni"], _ = sniValue.(string)
	}

	tlsSettings, _ := searchKey(tlsSetting, "settings")
	if tlsSetting != nil {
		if fpValue, ok := searchKey(tlsSettings, "fingerprint"); ok {
			params["fp"], _ = fpValue.(string)
		}
		if suites, ok := tlsSetting["cipherSuites"].(string); ok && suites != "" {
			params["cs"] = suites
		}
	}
}

func applyVmessTLSParams(stream map[string]any, obj map[string]any) {
	tlsSetting, _ := stream["tlsSettings"].(map[string]any)
	if alpn := subscriptionStrings(tlsSetting["alpn"]); len(alpn) > 0 {
		obj["alpn"] = strings.Join(alpn, ",")
	}
	if sniValue, ok := searchKey(tlsSetting, "serverName"); ok {
		obj["sni"], _ = sniValue.(string)
	}

	tlsSettings, _ := searchKey(tlsSetting, "settings")
	if tlsSetting != nil {
		if fpValue, ok := searchKey(tlsSettings, "fingerprint"); ok {
			obj["fp"], _ = fpValue.(string)
		}
		if suites, ok := tlsSetting["cipherSuites"].(string); ok && suites != "" {
			obj["cs"] = suites
		}
	}
}

func applyShareRealityParams(stream map[string]any, params map[string]string) {
	params["security"] = "reality"
	realitySetting, _ := stream["realitySettings"].(map[string]any)
	realitySettings, _ := searchKey(realitySetting, "settings")
	if realitySetting != nil {
		if sniValue, ok := searchKey(realitySetting, "serverNames"); ok {
			if names := subscriptionStrings(sniValue); len(names) > 0 {
				params["sni"] = names[random.Num(len(names))]
			}
		}
		if pbkValue, ok := searchKey(realitySettings, "publicKey"); ok {
			params["pbk"], _ = pbkValue.(string)
		}
		if sidValue, ok := searchKey(realitySetting, "shortIds"); ok {
			if ids := subscriptionStrings(sidValue); len(ids) > 0 {
				params["sid"] = ids[random.Num(len(ids))]
			}
		}
		if fpValue, ok := searchKey(realitySettings, "fingerprint"); ok {
			if fp, ok := fpValue.(string); ok && len(fp) > 0 {
				params["fp"] = fp
			}
		}
		if pqvValue, ok := searchKey(realitySettings, "mldsa65Verify"); ok {
			if pqv, ok := pqvValue.(string); ok && len(pqv) > 0 {
				params["pqv"] = pqv
			}
		}
		params["spx"] = "/" + random.Seq(15)
	}
}

// subscriptionStrings keeps valid string entries from optional legacy arrays.
func subscriptionStrings(value any) []string {
	switch values := value.(type) {
	case []string:
		return values
	case []any:
		result := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func buildVmessLink(obj map[string]any) string {
	if suites, _ := obj["cs"].(string); suites != "" {
		if fingerprint, _ := obj["fp"].(string); fingerprint == "" {
			obj = cloneMap(obj)
			obj["fp"] = "unsafe"
		}
	}
	jsonStr, _ := json.MarshalIndent(obj, "", "  ")
	return "vmess://" + base64.StdEncoding.EncodeToString(jsonStr)
}

func cloneVmessShareObj(baseObj map[string]any, newSecurity string) map[string]any {
	newObj := map[string]any{}
	for key, value := range baseObj {
		if !(newSecurity == "none" && (key == "alpn" || key == "sni" || key == "fp" || key == "cs")) {
			newObj[key] = value
		}
	}
	return newObj
}

type externalProxyEntry struct {
	ForceTLS string
	Dest     string
	Port     int
	Remark   string
	Raw      map[string]any
}

// parseExternalProxyEntry normalizes one externalProxy entry and rejects malformed endpoints.
func parseExternalProxyEntry(externalProxy any) (externalProxyEntry, bool) {
	ep, ok := externalProxy.(map[string]any)
	if !ok {
		return externalProxyEntry{}, false
	}
	dest, _ := ep["dest"].(string)
	if dest == "" {
		return externalProxyEntry{}, false
	}
	port, ok := externalProxyPort(ep["port"])
	if !ok {
		return externalProxyEntry{}, false
	}
	forceTLS, _ := ep["forceTls"].(string)
	if forceTLS == "" {
		forceTLS = "same"
	}
	remark, _ := ep["remark"].(string)
	raw := make(map[string]any, len(ep)+4)
	maps.Copy(raw, ep)
	raw["forceTls"] = forceTLS
	raw["dest"] = dest
	raw["port"] = float64(port)
	raw["remark"] = remark
	return externalProxyEntry{ForceTLS: forceTLS, Dest: dest, Port: port, Remark: remark, Raw: raw}, true
}

// externalProxyPort converts JSON and in-memory numeric port values into a valid TCP/UDP port.
func externalProxyPort(value any) (int, bool) {
	switch port := value.(type) {
	case float64:
		portInt := int(port)
		return portInt, port == float64(portInt) && portInt > 0 && portInt <= 65535
	case int:
		return port, port > 0 && port <= 65535
	case int64:
		return int(port), port > 0 && port <= 65535
	case uint:
		return int(port), port > 0 && port <= 65535
	case uint64:
		if port == 0 || port > 65535 {
			return 0, false
		}
		return int(port), true
	}
	return 0, false
}

func (s *SubService) buildVmessExternalProxyLinks(externalProxies []any, baseObj map[string]any, inbound *model.Inbound, email string) string {
	links := make([]string, 0, len(externalProxies))
	for _, externalProxy := range externalProxies {
		entry, ok := parseExternalProxyEntry(externalProxy)
		if !ok {
			continue
		}
		newObj := cloneVmessShareObj(baseObj, entry.ForceTLS)
		newObj["ps"] = s.genRemark(inbound, email, entry.Remark)
		newObj["add"] = entry.Dest
		newObj["port"] = entry.Port

		if entry.ForceTLS != "same" {
			newObj["tls"] = entry.ForceTLS
		}
		if newObj["tls"] == "tls" {
			if suites, ok := entry.Raw["cipherSuites"].(string); ok && suites != "" {
				newObj["cs"] = suites
			}
			if fingerprint, ok := entry.Raw["fingerprint"].(string); ok {
				newObj["fp"] = fingerprint
			}
		}
		links = append(links, buildVmessLink(newObj))
	}
	return strings.Join(links, "\n")
}

func buildLinkWithParams(link string, params map[string]string, fragment string) string {
	return appendQueryAndFragment(link, params, fragment, "", false)
}

func buildLinkWithParamsAndSecurity(link string, params map[string]string, fragment, security string, omitTLSFields bool) string {
	return appendQueryAndFragment(link, params, fragment, security, omitTLSFields)
}

func encodeUserinfo(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

func appendQueryAndFragment(link string, params map[string]string, fragment, securityOverride string, omitTLSFields bool) string {
	var builder strings.Builder
	builder.WriteString(link)

	q := url.Values{}
	for k, v := range params {
		if securityOverride != "" && k == "security" {
			v = securityOverride
		}
		if v == "" {
			continue
		}
		if omitTLSFields && (k == "alpn" || k == "sni" || k == "fp" || k == "pcs" || k == "cs") {
			continue
		}
		q.Add(k, v)
	}
	// Xray's default uTLS fingerprint ignores cipherSuites. Decide after
	// external-proxy overrides so an explicit fingerprint always wins.
	if q.Get("cs") != "" && q.Get("fp") == "" {
		q.Set("fp", "unsafe")
	}
	if encoded := q.Encode(); encoded != "" {
		if strings.Contains(link, "?") {
			if !strings.HasSuffix(link, "?") && !strings.HasSuffix(link, "&") {
				builder.WriteByte('&')
			}
		} else {
			builder.WriteByte('?')
		}
		builder.WriteString(encoded)
	}

	if fragment != "" {
		builder.WriteByte('#')
		builder.WriteString(strings.ReplaceAll(url.QueryEscape(fragment), "+", "%20"))
	}

	return builder.String()
}

func (s *SubService) buildExternalProxyURLLinks(
	externalProxies []any,
	params map[string]string,
	baseSecurity string,
	makeLink func(dest string, port int) string,
	makeRemark func(ep map[string]any) string,
) string {
	links := make([]string, 0, len(externalProxies))
	for _, externalProxy := range externalProxies {
		entry, ok := parseExternalProxyEntry(externalProxy)
		if !ok {
			continue
		}

		securityToApply := baseSecurity
		if entry.ForceTLS != "same" {
			securityToApply = entry.ForceTLS
		}
		endpointParams := params
		if securityToApply == "tls" {
			endpointParams = cloneStringMap(params)
			if suites, ok := entry.Raw["cipherSuites"].(string); ok && suites != "" {
				endpointParams["cs"] = suites
			}
			if fingerprint, ok := entry.Raw["fingerprint"].(string); ok {
				endpointParams["fp"] = fingerprint
			}
		}

		links = append(
			links,
			buildLinkWithParamsAndSecurity(
				makeLink(entry.Dest, entry.Port),
				endpointParams,
				makeRemark(entry.Raw),
				securityToApply,
				entry.ForceTLS == "none",
			),
		)
	}
	return strings.Join(links, "\n")
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	maps.Copy(cloned, source)
	return cloned
}

func (s *SubService) genRemark(inbound *model.Inbound, email string, extra string) string {
	remarkModel := s.remarkModel
	if remarkModel == "" {
		remarkModel = "-ieo"
	}
	firstRune, firstSize := utf8.DecodeRuneInString(remarkModel)
	if firstRune == utf8.RuneError && firstSize <= 1 {
		firstRune = '-'
		firstSize = 1
	}
	separationChar := string(firstRune)
	orderChars := remarkModel[firstSize:]
	orders := map[byte]string{
		'i': "",
		'e': "",
		'o': "",
	}
	if len(email) > 0 {
		orders['e'] = email
	}
	if len(inbound.Remark) > 0 {
		orders['i'] = inbound.Remark
	}
	if len(extra) > 0 {
		orders['o'] = extra
	}

	var remark []string
	for i := 0; i < len(orderChars); i++ {
		char := orderChars[i]
		order, exists := orders[char]
		if exists && order != "" {
			remark = append(remark, order)
		}
	}

	if s.showInfo {
		statsExist := false
		var stats xray.ClientTraffic
		for _, clientStat := range inbound.ClientStats {
			if clientStat.Email == email {
				stats = clientStat
				statsExist = true
				break
			}
		}

		// Get remained days
		if statsExist {
			if !stats.Enable {
				return fmt.Sprintf("⛔️N/A%s%s", separationChar, strings.Join(remark, separationChar))
			}
			if vol := stats.Total - (stats.Up + stats.Down); vol > 0 {
				remark = append(remark, fmt.Sprintf("%s%s", common.FormatTraffic(vol), "📊"))
			}
			now := time.Now().Unix()
			switch exp := stats.ExpiryTime / 1000; {
			case exp > 0:
				remainingSeconds := max(exp-now, 0)
				days := remainingSeconds / 86400
				hours := (remainingSeconds % 86400) / 3600
				minutes := (remainingSeconds % 3600) / 60
				if days > 0 {
					if hours > 0 {
						remark = append(remark, fmt.Sprintf("%dD,%dH⏳", days, hours))
					} else {
						remark = append(remark, fmt.Sprintf("%dD⏳", days))
					}
				} else if hours > 0 {
					remark = append(remark, fmt.Sprintf("%dH⏳", hours))
				} else {
					remark = append(remark, fmt.Sprintf("%dM⏳", minutes))
				}
			case exp < 0:
				remainingSeconds := -exp
				days := remainingSeconds / 86400
				hours := (remainingSeconds % 86400) / 3600
				minutes := (remainingSeconds % 3600) / 60
				if days > 0 {
					if hours > 0 {
						remark = append(remark, fmt.Sprintf("%dD,%dH⏳", days, hours))
					} else {
						remark = append(remark, fmt.Sprintf("%dD⏳", days))
					}
				} else if hours > 0 {
					remark = append(remark, fmt.Sprintf("%dH⏳", hours))
				} else {
					remark = append(remark, fmt.Sprintf("%dM⏳", minutes))
				}
			}
		}
	}
	return strings.Join(remark, separationChar)
}

func searchKey(data any, key string) (any, bool) {
	switch val := data.(type) {
	case map[string]any:
		for k, v := range val {
			if k == key {
				return v, true
			}
			if result, ok := searchKey(v, key); ok {
				return result, true
			}
		}
	case []any:
		for _, v := range val {
			if result, ok := searchKey(v, key); ok {
				return result, true
			}
		}
	}
	return nil, false
}

var xhttpShareExtraKeys = []string{
	"headers",
	"scMaxBufferedPosts",
	"scMaxEachPostBytes",
	"scStreamUpServerSecs",
	"noSSEHeader",
	"serverMaxHeaderBytes",
	"xPaddingBytes",
	"xPaddingObfsMode",
	"xPaddingKey",
	"xPaddingHeader",
	"xPaddingPlacement",
	"xPaddingMethod",
	"uplinkHTTPMethod",
	"sessionPlacement",
	"sessionKey",
	"sessionIDPlacement",
	"sessionIDKey",
	"sessionIDTable",
	"sessionIDLength",
	"seqPlacement",
	"seqKey",
	"uplinkDataPlacement",
	"uplinkDataKey",
	"uplinkChunkSize",
	"noGRPCHeader",
	"scMinPostsIntervalMs",
	"xmux",
	"downloadSettings",
}

func resolveXhttpShareSettings(xhttp map[string]any) (map[string]any, map[string]any) {
	extra := map[string]any{}
	nested, _ := xhttp["extra"].(map[string]any)
	for _, key := range xhttpShareExtraKeys {
		if value, exists := nested[key]; exists {
			extra[key] = value
			continue
		}
		if value, exists := xhttp[key]; exists {
			extra[key] = value
		}
	}

	effective := map[string]any{}
	maps.Copy(effective, extra)
	for _, key := range []string{"path", "host", "mode"} {
		if value, exists := xhttp[key]; exists {
			effective[key] = value
		}
	}
	return effective, extra
}

// applyXhttpShareParams carries the effective XHTTP extra settings into
// vless://, trojan://, and ss:// links while retaining the legacy flat padding field.
//
// Before this helper existed, only path / host / mode were propagated,
// so a server configured with a non-default xPaddingBytes (e.g. 80-600)
// or with xPaddingObfsMode=true + custom xPaddingKey / xPaddingHeader
// would silently diverge from the client: the client kept defaults,
// hit the server, and was rejected by its padding validation
// ("invalid padding" in the inbound log) — the client-visible symptom
// was "xhttp doesn't connect" on OpenWRT / sing-box.
//
// Two encodings are written so every popular client can read at least one:
//
//   - x_padding_bytes=<range>  — flat param, understood by sing-box and its
//     derivatives (Podkop, OpenWRT sing-box, Karing, NekoBox, …).
//   - extra=<url-encoded-json> — full xhttp settings blob, which is how
//     xray-core clients (v2rayNG, Happ, Furious, Exclave, …) pick up the
//     obfs-mode key / header / placement / method.
//
// Anything that doesn't map to a non-empty value is skipped, so simple
// inbounds (no custom padding) produce exactly the same URL as before.
func applyXhttpShareParams(xhttp map[string]any, params map[string]string) {
	if xhttp == nil {
		return
	}
	effective, extra := resolveXhttpShareSettings(xhttp)
	applyPathAndHostParams(effective, params)
	params["mode"], _ = effective["mode"].(string)

	if xpb, ok := effective["xPaddingBytes"].(string); ok && len(xpb) > 0 {
		params["x_padding_bytes"] = xpb
	}

	if len(extra) > 0 {
		if b, err := json.Marshal(extra); err == nil {
			params["extra"] = string(b)
		}
	}
}

var kcpMaskToHeaderType = map[string]string{
	"header-dns":       "dns",
	"header-dtls":      "dtls",
	"header-srtp":      "srtp",
	"header-utp":       "utp",
	"header-wechat":    "wechat-video",
	"header-wireguard": "wireguard",
}

var validFinalMaskUDPTypes = map[string]struct{}{
	"salamander":       {},
	"mkcp-legacy":      {},
	"mkcp-aes128gcm":   {},
	"header-dns":       {},
	"header-dtls":      {},
	"header-srtp":      {},
	"header-utp":       {},
	"header-wechat":    {},
	"header-wireguard": {},
	"mkcp-original":    {},
	"xdns":             {},
	"xicmp":            {},
	"noise":            {},
	"header-custom":    {},
	"udphop":           {},
}

var validFinalMaskTCPTypes = map[string]struct{}{
	"header-custom": {},
	"fragment":      {},
	"sudoku":        {},
	"xmc":           {},
}

// applyKcpShareParams reconstructs legacy KCP share-link fields from either
// the historical kcpSettings.header/seed shape or the current finalmask model.
// This keeps subscription output compatible while avoiding panics when older
// keys are absent from modern inbounds.
func applyKcpShareParams(stream map[string]any, params map[string]string) {
	extractKcpShareFields(stream).applyToParams(params)
}

func applyKcpShareObj(stream map[string]any, obj map[string]any) {
	extractKcpShareFields(stream).applyToObj(obj)
}

type kcpShareFields struct {
	headerType string
	seed       string
	mtu        int
	tti        int
}

func (f kcpShareFields) applyToParams(params map[string]string) {
	if f.headerType != "" && f.headerType != "none" {
		params["headerType"] = f.headerType
	}
	setStringParam(params, "seed", f.seed)
	setIntParam(params, "mtu", f.mtu)
	setIntParam(params, "tti", f.tti)
}

func (f kcpShareFields) applyToObj(obj map[string]any) {
	if f.headerType != "" && f.headerType != "none" {
		obj["type"] = f.headerType
	}
	setStringField(obj, "path", f.seed)
	setIntField(obj, "mtu", f.mtu)
	setIntField(obj, "tti", f.tti)
}

func extractKcpShareFields(stream map[string]any) kcpShareFields {
	fields := kcpShareFields{headerType: "none"}

	if kcp, ok := stream["kcpSettings"].(map[string]any); ok {
		if header, ok := kcp["header"].(map[string]any); ok {
			if value, ok := header["type"].(string); ok && value != "" {
				fields.headerType = value
			}
		}
		if value, ok := kcp["seed"].(string); ok && value != "" {
			fields.seed = value
		}
		if value, ok := readPositiveInt(kcp["mtu"]); ok {
			fields.mtu = value
		}
		if value, ok := readPositiveInt(kcp["tti"]); ok {
			fields.tti = value
		}
	}

	for _, rawMask := range normalizedFinalMaskUDPMasks(stream["finalmask"]) {
		mask, _ := rawMask.(map[string]any)
		if mask == nil {
			continue
		}
		maskType, _ := mask["type"].(string)
		if mapped, ok := kcpMaskToHeaderType[maskType]; ok {
			fields.headerType = mapped
			continue
		}

		switch maskType {
		case "mkcp-legacy":
			settings, _ := mask["settings"].(map[string]any)
			header, _ := settings["header"].(string)
			if header == "" {
				fields.seed, _ = settings["value"].(string)
			} else if mapped, ok := kcpMaskToHeaderType["header-"+header]; ok {
				// A DNS mask's value is its domain, never an encryption seed.
				fields.headerType = mapped
			}
		case "mkcp-original":
			fields.seed = ""
		case "mkcp-aes128gcm":
			fields.seed = ""
			settings, _ := mask["settings"].(map[string]any)
			if value, ok := settings["password"].(string); ok && value != "" {
				fields.seed = value
			}
		}
	}

	return fields
}

func readPositiveInt(value any) (int, bool) {
	switch number := value.(type) {
	case int:
		return number, number > 0
	case int32:
		return int(number), number > 0
	case int64:
		return int(number), number > 0
	case float32:
		parsed := int(number)
		return parsed, parsed > 0
	case float64:
		parsed := int(number)
		return parsed, parsed > 0
	default:
		return 0, false
	}
}

func setStringParam(params map[string]string, key, value string) {
	if value == "" {
		delete(params, key)
		return
	}
	params[key] = value
}

func setIntParam(params map[string]string, key string, value int) {
	if value <= 0 {
		delete(params, key)
		return
	}
	params[key] = fmt.Sprintf("%d", value)
}

func setStringField(obj map[string]any, key, value string) {
	if value == "" {
		delete(obj, key)
		return
	}
	obj[key] = value
}

func setIntField(obj map[string]any, key string, value int) {
	if value <= 0 {
		delete(obj, key)
		return
	}
	obj[key] = value
}

// applyFinalMaskParams exports the finalmask payload as the compact
// `fm=<json>` share-link field used by v2rayN-compatible clients.
func applyFinalMaskParams(finalmask map[string]any, params map[string]string) {
	if fm, ok := marshalFinalMask(finalmask); ok {
		params["fm"] = fm
	}
}

func applyFinalMaskObj(finalmask map[string]any, obj map[string]any) {
	if fm, ok := marshalFinalMask(finalmask); ok {
		obj["fm"] = fm
	}
}

func marshalFinalMask(finalmask map[string]any) (string, bool) {
	normalized := normalizeFinalMask(finalmask)
	if !hasFinalMaskContent(normalized) {
		return "", false
	}
	b, err := json.Marshal(normalized)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return "", false
	}
	return string(b), true
}

func normalizeFinalMask(finalmask map[string]any) map[string]any {
	tcpMasks := normalizedFinalMaskTCPMasks(finalmask)
	udpMasks := normalizedFinalMaskUDPMasks(finalmask)
	quicParams, hasQuicParams := finalmask["quicParams"].(map[string]any)

	if len(tcpMasks) == 0 && len(udpMasks) == 0 && !hasQuicParams {
		return nil
	}

	result := map[string]any{}
	if len(tcpMasks) > 0 {
		result["tcp"] = tcpMasks
	}
	if len(udpMasks) > 0 {
		result["udp"] = udpMasks
	}
	if hasQuicParams && len(quicParams) > 0 {
		result["quicParams"] = quicParams
	}
	return result
}

func normalizedFinalMaskTCPMasks(value any) []any {
	finalmask, _ := value.(map[string]any)
	if finalmask == nil {
		return nil
	}
	rawMasks, _ := finalmask["tcp"].([]any)
	if len(rawMasks) == 0 {
		return nil
	}

	normalized := make([]any, 0, len(rawMasks))
	for _, rawMask := range rawMasks {
		mask, _ := rawMask.(map[string]any)
		if mask == nil {
			continue
		}
		maskType, _ := mask["type"].(string)
		if _, ok := validFinalMaskTCPTypes[maskType]; !ok || maskType == "" {
			continue
		}

		settings, hasSettings := mask["settings"].(map[string]any)
		if maskType == "fragment" && !validFinalMaskFragmentLength(settings) {
			continue
		}

		normalizedMask := map[string]any{"type": maskType}
		if hasSettings && len(settings) > 0 {
			normalizedMask["settings"] = settings
		}
		normalized = append(normalized, normalizedMask)
	}

	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func validFinalMaskFragmentLength(settings map[string]any) bool {
	if settings == nil {
		return false
	}
	raw, _ := settings["length"].(string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	minPart, _, _ := strings.Cut(raw, "-")
	minPart = strings.TrimSpace(minPart)
	if minPart == "" {
		return false
	}
	min, err := strconv.Atoi(minPart)
	return err == nil && min > 0
}

func normalizedFinalMaskUDPMasks(value any) []any {
	finalmask, _ := value.(map[string]any)
	if finalmask == nil {
		return nil
	}
	rawMasks, _ := finalmask["udp"].([]any)
	if len(rawMasks) == 0 {
		return nil
	}

	normalized := make([]any, 0, len(rawMasks))
	for _, rawMask := range rawMasks {
		mask, _ := rawMask.(map[string]any)
		if mask == nil {
			continue
		}
		maskType, _ := mask["type"].(string)
		if _, ok := validFinalMaskUDPTypes[maskType]; !ok || maskType == "" {
			continue
		}

		normalizedMask := map[string]any{"type": maskType}
		if settings, ok := mask["settings"].(map[string]any); ok && len(settings) > 0 {
			normalizedMask["settings"] = settings
		}
		normalized = append(normalized, normalizedMask)
	}

	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func hasFinalMaskContent(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return len(v) > 0
	case map[string]any:
		for _, item := range v {
			if hasFinalMaskContent(item) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(v, hasFinalMaskContent)
	default:
		return true
	}
}

func searchHost(headers any) string {
	data, _ := headers.(map[string]any)
	for k, v := range data {
		if strings.EqualFold(k, "host") {
			if host, ok := v.(string); ok {
				return host
			}
			if hosts := subscriptionStrings(v); len(hosts) > 0 {
				return hosts[0]
			}
		}
	}

	return ""
}

// ResolveRequest extracts scheme and host info from request/headers consistently.
// ResolveRequest extracts scheme, host, and header information from an HTTP request.
func (s *SubService) ResolveRequest(c *gin.Context) (scheme string, host string, hostWithPort string, hostHeader string) {
	scheme = trustedproxy.Scheme(c)

	if forwardedHost, forwardedHostWithPort, ok := parseSafeRequestHost(trustedproxy.ForwardedHost(c)); ok {
		host = forwardedHost
		hostWithPort = forwardedHostWithPort
	}
	// X-Real-IP identifies the client, not the public host of a subscription.
	// Falling back to it made generated links point at an attacker-controlled
	// header whenever a proxy omitted X-Forwarded-Host. Keep the request Host as
	// the safe fallback; deployments with a public hostname can use subURI.
	if requestHost, requestHostWithPort, ok := parseSafeRequestHost(c.Request.Host); ok {
		if host == "" {
			host = requestHost
		}
		if hostWithPort == "" {
			hostWithPort = requestHostWithPort
		}
	}
	if hostWithPort == "" {
		hostWithPort = host
	}
	hostHeader = host
	return
}

// BuildURLs constructs absolute subscription and JSON subscription URLs for a given subscription ID.
// It prioritizes configured URIs, then individual settings, and finally falls back to request-derived components.
func (s *SubService) BuildURLs(scheme, hostWithPort, subPath, subJsonPath, subClashPath, subId string) (subURL, subJsonURL, subClashURL string) {
	if subId == "" {
		return "", "", ""
	}

	configuredSubURI, _ := s.settingService.GetSubURI()
	configuredSubJsonURI, _ := s.settingService.GetSubJsonURI()
	configuredSubClashURI, _ := s.settingService.GetSubClashURI()

	var baseScheme, baseHostWithPort string
	if configuredSubURI == "" || configuredSubJsonURI == "" || configuredSubClashURI == "" {
		baseScheme, baseHostWithPort = s.getBaseSchemeAndHost(scheme, hostWithPort)
	}

	subURL = s.buildSingleURL(configuredSubURI, baseScheme, baseHostWithPort, subPath, subId)
	subJsonURL = s.buildSingleURL(configuredSubJsonURI, baseScheme, baseHostWithPort, subJsonPath, subId)
	subClashURL = s.buildSingleURL(configuredSubClashURI, baseScheme, baseHostWithPort, subClashPath, subId)

	return subURL, subJsonURL, subClashURL
}

// getBaseSchemeAndHost determines the base scheme and host from settings or falls back to request values
func (s *SubService) getBaseSchemeAndHost(requestScheme, requestHostWithPort string) (string, string) {
	subDomain, err := s.settingService.GetSubDomain()
	if err != nil || subDomain == "" {
		return requestScheme, requestHostWithPort
	}

	// Get port and TLS settings
	subPort, _ := s.settingService.GetSubPort()
	subKeyFile, _ := s.settingService.GetSubKeyFile()
	subCertFile, _ := s.settingService.GetSubCertFile()

	// Determine scheme from TLS configuration
	scheme := "http"
	if subKeyFile != "" && subCertFile != "" {
		scheme = "https"
	}

	// Build host:port, handling IPv6 brackets cleanly
	hostWithPort := formatHostPort(subDomain, subPort)

	return scheme, hostWithPort
}

// buildSingleURL constructs a single URL using configured URI or base components
func (s *SubService) buildSingleURL(configuredURI, baseScheme, baseHostWithPort, basePath, subId string) string {
	if configuredURI != "" {
		return s.joinPathWithID(configuredURI, subId)
	}

	baseURL := fmt.Sprintf("%s://%s", baseScheme, baseHostWithPort)
	return s.joinPathWithID(baseURL+basePath, subId)
}

// joinPathWithID safely joins a base path with a subscription ID
func (s *SubService) joinPathWithID(basePath, subId string) string {
	if strings.HasSuffix(basePath, "/") {
		return basePath + subId
	}
	return basePath + "/" + subId
}

// parseSafeRequestHost 接受纯 host 或 host:port，并拒绝类似 URL 或不安全的请求头值。
func parseSafeRequestHost(rawHost string) (host string, hostWithPort string, ok bool) {
	rawHost = strings.TrimSpace(rawHost)
	if rawHost == "" || strings.ContainsAny(rawHost, "/\\@?#\r\n\t ") {
		return "", "", false
	}
	if parsed, err := url.Parse("//" + rawHost); err != nil || parsed.Host != rawHost || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", false
	}
	if strings.Contains(rawHost, ":") {
		parsedHost, port, err := net.SplitHostPort(rawHost)
		if err == nil {
			if parsedHost == "" || port == "" {
				return "", "", false
			}
			return strings.Trim(parsedHost, "[]"), rawHost, true
		}
		if strings.Count(rawHost, ":") > 1 {
			bareHost := strings.Trim(rawHost, "[]")
			if net.ParseIP(bareHost) == nil {
				return "", "", false
			}
			return bareHost, "[" + bareHost + "]", true
		}
		return "", "", false
	}
	return rawHost, rawHost, true
}
