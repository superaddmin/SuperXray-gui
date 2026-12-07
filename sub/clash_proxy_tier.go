package sub

import (
	"slices"
	"sort"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

// EgressClass classifies a subscription proxy entry's residential/clean status.
type EgressClass string

const (
	EgressResidential EgressClass = "residential" // Verified residential/platform binding in xrayTemplateConfig
	EgressCleanTag    EgressClass = "clean-tag"   // Inbound tag/remark naming hint (unverified by Xray rules)
	EgressStandard    EgressClass = "standard"    // Standard node
)

type clashProxyEntry struct {
	Proxy         map[string]any
	Inbound       *model.Inbound
	Name          string
	InboundID     int
	InboundTag    string
	Remark        string
	UDPCapable    bool
	EgressClass   EgressClass
	PlatformHints []string
}

func classifyProxyEntry(inbound *model.Inbound, proxy map[string]any, egress XrayEgressProfile) clashProxyEntry {
	name, _ := proxy["name"].(string)
	entry := clashProxyEntry{
		Proxy:       proxy,
		Name:        strings.TrimSpace(name),
		EgressClass: EgressStandard,
	}

	if udpFlag, ok := proxy["udp"].(bool); ok {
		entry.UDPCapable = udpFlag
	}

	if inbound != nil {
		entry.InboundID = inbound.Id
		entry.InboundTag = strings.TrimSpace(inbound.Tag)
		entry.Remark = strings.TrimSpace(inbound.Remark)
		if !entry.UDPCapable && subscriptionNodeUDPCapable(inbound) {
			entry.UDPCapable = true
		}

		if binding, ok := egress.InboundBindings[entry.InboundTag]; ok && binding.HasResidentialRoute {
			entry.EgressClass = EgressResidential
			entry.PlatformHints = append(entry.PlatformHints, binding.Platforms...)
		}
	}

	// Collect naming hints without elevating clean-tag above verified Xray bindings.
	hintSource := strings.ToLower(strings.Join([]string{entry.Name, entry.InboundTag, entry.Remark}, " "))
	if entry.EgressClass == EgressStandard && hasResidentialHint(hintSource) {
		entry.EgressClass = EgressCleanTag
	}
	for _, platform := range []string{"claude", "openai", "gemini", "antigravity"} {
		if hasPlatformHint(hintSource, platform) {
			entry.PlatformHints = appendUniqueString(entry.PlatformHints, platform)
		}
	}

	return entry
}

func hasResidentialHint(hintSource string) bool {
	for _, token := range []string{"residential", "[res]", "-res-", "_res_", "[ai]", "-ai-", "_ai_"} {
		if strings.Contains(hintSource, token) {
			return true
		}
	}
	return false
}

func hasPlatformHint(hintSource, platform string) bool {
	switch platform {
	case "claude":
		return strings.Contains(hintSource, "claude") || strings.Contains(hintSource, "anthropic")
	case "openai":
		return strings.Contains(hintSource, "openai") || strings.Contains(hintSource, "chatgpt")
	case "gemini":
		return strings.Contains(hintSource, "gemini")
	case "antigravity":
		return strings.Contains(hintSource, "antigravity") || strings.Contains(hintSource, "cloudcode")
	default:
		return false
	}
}

func selectTieredProxyNames(entries []clashProxyEntry, platform string, residentialOnly bool) (names []string, cleanCount int, fallbackUsed bool) {
	if len(entries) == 0 {
		return nil, 0, false
	}

	candidates := make([]clashProxyEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Name == "" {
			continue
		}
		if entry.EgressClass == EgressResidential || entry.EgressClass == EgressCleanTag {
			cleanCount++
			if residentialOnly {
				candidates = append(candidates, entry)
			}
		}
	}

	if !residentialOnly {
		candidates = make([]clashProxyEntry, 0, len(entries))
		for _, entry := range entries {
			if entry.Name != "" {
				candidates = append(candidates, entry)
			}
		}
	} else if len(candidates) == 0 {
		// Fail-Safe: never emit an empty group or insert DIRECT when residentialOnly matches nothing.
		fallbackUsed = true
		for _, entry := range entries {
			if entry.Name != "" {
				candidates = append(candidates, entry)
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return entryTierScore(candidates[i], platform) > entryTierScore(candidates[j], platform)
	})

	names = make([]string, 0, len(candidates))
	for _, entry := range candidates {
		names = append(names, entry.Name)
	}
	return names, cleanCount, fallbackUsed
}

func entryTierScore(entry clashProxyEntry, platform string) int {
	score := 0
	switch entry.EgressClass {
	case EgressResidential:
		score += 400
	case EgressCleanTag:
		score += 200
	}
	if platform != "" && slices.Contains(entry.PlatformHints, platform) {
		score += 100
	}
	if entry.UDPCapable {
		score += 20
	}
	return score
}
