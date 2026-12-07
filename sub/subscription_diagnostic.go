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

// diagnoseSubscriptionInbounds 根据订阅格式统计入站可输出节点数、跳过数量和可读原因。
func diagnoseSubscriptionInbounds(inbounds []*model.Inbound, subId string, format subscriptionFormat) SubscriptionDiagnostic {
	diagnostic := SubscriptionDiagnostic{
		SubID:              subId,
		Format:             string(format),
		SupportedFormats:   supportedSubscriptionFormats(),
		SupportedProtocols: supportedSubscriptionProtocols(),
		TotalInbounds:      len(inbounds),
	}
	if len(inbounds) == 0 {
		diagnostic.Warnings = append(diagnostic.Warnings, fmt.Sprintf("No enabled subscription inbounds found for subId %q", subId))
		return diagnostic
	}

	service := &SubService{remarkModel: "-ieo"}
	for _, inbound := range inbounds {
		if inbound == nil {
			diagnostic.SkippedNodes++
			diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{Reason: "inbound is nil"})
			continue
		}
		supported := slicesContainsProtocol(subscriptionClientProtocols(), inbound.Protocol) || slicesContainsProtocol(subscriptionPeerProtocols(), inbound.Protocol)
		if !supported {
			diagnostic.SkippedNodes++
			diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{
				InboundID: inbound.Id,
				Protocol:  string(inbound.Protocol),
				Reason:    "protocol is not supported by subscription output",
			})
			continue
		}

		if inbound.Protocol == model.WireGuard {
			peers, err := wireguardPeersBySubID(inbound, subId)
			if err != nil || len(peers) == 0 {
				diagnostic.SkippedNodes++
				diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{
					InboundID: inbound.Id,
					Protocol:  string(inbound.Protocol),
					Reason:    "no enabled WireGuard peer matches this subscription id",
				})
				continue
			}
			diagnostic.OutputNodes += len(peers)
			diagnostic.UDPCapableNodes += len(peers)
			continue
		}
		if isProxyAccountProtocol(inbound.Protocol) {
			accounts, err := proxyAccountsBySubID(inbound, subId)
			if err != nil || len(accounts) == 0 {
				diagnostic.SkippedNodes++
				diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{
					InboundID: inbound.Id,
					Protocol:  string(inbound.Protocol),
					Reason:    "no enabled proxy account matches this subscription id",
				})
				continue
			}
			diagnostic.OutputNodes += len(accounts)
			if subscriptionNodeUDPCapable(inbound) {
				diagnostic.UDPCapableNodes += len(accounts)
			} else {
				diagnostic.UDPUnsupportedNodes += len(accounts)
			}
			continue
		}

		clients, err := service.inboundService.GetClients(inbound)
		if err != nil || len(clients) == 0 {
			diagnostic.SkippedNodes++
			diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{
				InboundID: inbound.Id,
				Protocol:  string(inbound.Protocol),
				Reason:    "no readable clients found in inbound settings",
			})
			continue
		}
		matched := 0
		for _, client := range clients {
			if client.Enable && client.SubID == subId {
				matched++
			}
		}
		if matched == 0 {
			diagnostic.SkippedNodes++
			diagnostic.SkipReasons = append(diagnostic.SkipReasons, SubscriptionDiagnosticSkip{
				InboundID: inbound.Id,
				Protocol:  string(inbound.Protocol),
				Reason:    "no enabled client matches this subscription id",
			})
			continue
		}
		diagnostic.OutputNodes += matched
		if subscriptionNodeUDPCapable(inbound) {
			diagnostic.UDPCapableNodes += matched
		} else {
			diagnostic.UDPUnsupportedNodes += matched
		}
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

func diagnoseClashSubscription(
	inbounds []*model.Inbound,
	subId string,
	format subscriptionFormat,
	clashService *SubClashService,
	pendingRestart bool,
) SubscriptionDiagnostic {
	diagnostic := diagnoseSubscriptionInbounds(inbounds, subId, format)
	if clashService == nil || format != subscriptionFormatClash {
		return diagnostic
	}

	entries, _ := clashService.buildClashEntries(inbounds, subId, "diagnostic.local")
	_, policyDiag := clashService.buildClashConfigWithDiagnostics(entries)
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
