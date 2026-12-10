package sub

import (
	"fmt"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

// SubscriptionDiagnostic 表示订阅诊断接口返回的节点生成统计和可读提示。
type SubscriptionDiagnostic struct {
	SubID               string                       `json:"subId"`
	Target              string                       `json:"target"`
	Format              string                       `json:"format"`
	SupportedFormats    []string                     `json:"supportedFormats"`
	SupportedProtocols  []string                     `json:"supportedProtocols"`
	TotalInbounds       int                          `json:"totalInbounds"`
	NodeCountBasis      string                       `json:"nodeCountBasis"`
	OutputNodes         int                          `json:"outputNodes"`
	SkippedNodes        int                          `json:"skippedNodes"`
	UDPCapableNodes     int                          `json:"udpCapableNodes"`
	UDPUnsupportedNodes int                          `json:"udpUnsupportedNodes"`
	Warnings            []string                     `json:"warnings"`
	SkipReasons         []SubscriptionDiagnosticSkip `json:"skipReasons"`
	AIPolicy            *ClashAIPolicyDiagnostic     `json:"aiPolicy,omitempty"`
}

// SubscriptionDiagnosticSkip 表示单个入站在订阅诊断中被跳过的协议和原因。
type SubscriptionDiagnosticSkip struct {
	InboundID int    `json:"inboundId"`
	Protocol  string `json:"protocol"`
	Reason    string `json:"reason"`
}

type generatedNodeCount struct {
	total int
	udp   int
}

// linkNodeCount counts external proxy URIs individually and each multiline WireGuard profile once.
func (s *SubService) linkNodeCount(inbound *model.Inbound, subId string) int {
	links, _, _ := s.buildLinks([]*model.Inbound{inbound}, subId)
	if inbound.Protocol == model.WireGuard {
		return len(links)
	}
	count := 0
	for _, group := range links {
		for line := range strings.SplitSeq(group, "\n") {
			if strings.TrimSpace(line) != "" {
				count++
			}
		}
	}
	return count
}

func countProtocolNodes(inbounds []*model.Inbound, render func(*model.Inbound) int) map[*model.Inbound]generatedNodeCount {
	counts := make(map[*model.Inbound]generatedNodeCount, len(inbounds))
	for _, inbound := range inbounds {
		if inbound == nil {
			continue
		}
		// Fallback resolution may modify the request-scoped copy during generation.
		working := *inbound
		count := generatedNodeCount{total: render(&working)}
		if count.total > 0 && subscriptionNodeUDPCapable(&working) {
			count.udp = count.total
		}
		counts[inbound] = count
	}
	return counts
}

func diagnoseSubscriptionInbounds(inbounds []*model.Inbound, subId string, format subscriptionFormat, counts map[*model.Inbound]generatedNodeCount) SubscriptionDiagnostic {
	diagnostic := SubscriptionDiagnostic{
		SubID:              subId,
		NodeCountBasis:     "generated",
		Format:             string(format),
		SupportedFormats:   supportedSubscriptionFormats(),
		SupportedProtocols: supportedSubscriptionProtocols(),
		TotalInbounds:      len(inbounds),
	}
	if len(inbounds) == 0 {
		diagnostic.Warnings = append(diagnostic.Warnings, fmt.Sprintf("No enabled subscription inbounds found for subId %q", subId))
		return diagnostic
	}

	for _, inbound := range inbounds {
		count := counts[inbound]
		if count.total > 0 {
			diagnostic.OutputNodes += count.total
			diagnostic.UDPCapableNodes += count.udp
			diagnostic.UDPUnsupportedNodes += count.total - count.udp
			continue
		}
		skip := SubscriptionDiagnosticSkip{Reason: "inbound is nil"}
		if inbound != nil {
			skip = SubscriptionDiagnosticSkip{InboundID: inbound.Id, Protocol: string(inbound.Protocol), Reason: noOutputReason(inbound, subId)}
		}
		diagnostic.SkipReasons = append(diagnostic.SkipReasons, skip)
		diagnostic.SkippedNodes++
	}

	if diagnostic.OutputNodes == 0 {
		diagnostic.Warnings = append(diagnostic.Warnings, "Subscription generation would produce no output nodes")
	}
	if diagnostic.SkippedNodes > 0 {
		diagnostic.Warnings = append(diagnostic.Warnings, fmt.Sprintf("%d inbound(s) were skipped during subscription generation", diagnostic.SkippedNodes))
	}
	if diagnostic.UDPUnsupportedNodes > 0 {
		diagnostic.Warnings = append(diagnostic.Warnings, fmt.Sprintf("%d output node(s) cannot carry UDP; WebRTC/STUN may leak or fail when one of them is selected", diagnostic.UDPUnsupportedNodes))
	}
	return diagnostic
}

func noOutputReason(inbound *model.Inbound, subId string) string {
	const formatReason = "target format produced no nodes for this inbound"
	switch {
	case inbound.Protocol == model.WireGuard:
		if peers, _ := wireguardPeersBySubID(inbound, subId); len(peers) == 0 {
			return "no enabled WireGuard peer matches this subscription id"
		}
	case isProxyAccountProtocol(inbound.Protocol):
		if accounts, _ := proxyAccountsBySubID(inbound, subId); len(accounts) == 0 {
			return "no enabled proxy account matches this subscription id"
		}
	case slicesContainsProtocol(subscriptionStandardClientProtocols(), inbound.Protocol):
		var service SubService
		clients, err := service.inboundService.GetClients(inbound)
		if err != nil || len(clients) == 0 {
			return "no readable clients found in inbound settings"
		}
		for _, client := range clients {
			if client.Enable && client.SubID == subId {
				return formatReason
			}
		}
		return "no enabled client matches this subscription id"
	default:
		return "protocol is not supported by subscription output"
	}
	return formatReason
}

func diagnoseClashSubscription(
	inbounds []*model.Inbound,
	subId, host string,
	clashService *SubClashService,
	pendingRestart bool,
) SubscriptionDiagnostic {
	counts := make(map[*model.Inbound]generatedNodeCount)
	entries, _ := clashService.buildClashEntries(inbounds, subId, host)
	_, policyDiag := clashService.buildClashConfigWithDiagnostics(entries, counts)
	diagnostic := diagnoseSubscriptionInbounds(inbounds, subId, subscriptionFormatClash, counts)
	policyDiag.XrayTemplatePendingRestart = pendingRestart
	diagnostic.AIPolicy = &policyDiag

	if len(policyDiag.PlaceholderPlatformTags) > 0 {
		diagnostic.Warnings = append(
			diagnostic.Warnings,
			fmt.Sprintf(
				"gateway egress outbound(s) still use freedom placeholders (%s); replace them with real residential or upstream outbounds",
				strings.Join(policyDiag.PlaceholderPlatformTags, ", "),
			),
		)
	}
	if policyDiag.ResidentialFallbackUsed {
		diagnostic.Warnings = append(
			diagnostic.Warnings,
			"residential-only mode found no verified residential or clean-tagged nodes and fell back to all proxy nodes",
		)
	}
	if len(policyDiag.RuleConflicts) > 0 {
		diagnostic.Warnings = append(
			diagnostic.Warnings,
			fmt.Sprintf(
				"custom routing rules contain %d line(s) overlapping protected AI domains (%s); AI anti-leak rules take precedence",
				len(policyDiag.RuleConflicts),
				strings.Join(policyDiag.RuleConflicts, "; "),
			),
		)
	}
	if pendingRestart {
		diagnostic.Warnings = append(
			diagnostic.Warnings,
			"xrayTemplateConfig was saved with pending Xray restart; restart Xray so runtime egress matches template bindings",
		)
	}
	return diagnostic
}

// subscriptionNodeUDPCapable reports whether the generated proxy advertises UDP.
func subscriptionNodeUDPCapable(inbound *model.Inbound) bool {
	switch inbound.Protocol {
	case model.HTTP:
		return false
	case model.Mixed:
		return mixedProxyUDPEnabled(inbound)
	}
	return slicesContainsProtocol(subscriptionStandardClientProtocols(), inbound.Protocol) || inbound.Protocol == model.WireGuard
}

func supportedSubscriptionFormats() []string {
	return []string{
		string(subscriptionFormatURI),
		string(subscriptionFormatJSON),
		string(subscriptionFormatClash),
		string(subscriptionFormatWireGuard),
	}
}

func supportedSubscriptionProtocols() []string {
	protocols := make([]string, 0, len(subscriptionClientProtocols())+len(subscriptionPeerProtocols()))
	seen := make(map[string]bool)
	for _, protocol := range append(subscriptionClientProtocols(), subscriptionPeerProtocols()...) {
		value := string(protocol)
		if seen[value] {
			continue
		}
		seen[value] = true
		protocols = append(protocols, value)
	}
	return protocols
}

func slicesContainsProtocol(protocols []model.Protocol, protocol model.Protocol) bool {
	for _, item := range protocols {
		if item == protocol {
			return true
		}
	}
	return false
}
