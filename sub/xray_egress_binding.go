package sub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

// InboundEgressBinding describes how an inbound tag is mapped in xrayTemplateConfig.
type InboundEgressBinding struct {
	HasResidentialRoute bool     `json:"hasResidentialRoute"`
	MatchedOutbounds    []string `json:"matchedOutbounds,omitempty"`
	Platforms           []string `json:"platforms,omitempty"`
	FailClosed          bool     `json:"failClosed"`
}

// XrayEgressProfile summarizes read-only AI residential egress bindings discovered
// from the persisted Xray template configuration.
type XrayEgressProfile struct {
	TemplateHash            string                          `json:"templateHash,omitempty"`
	ResidentialOutboundTags []string                        `json:"residentialOutboundTags,omitempty"`
	PlaceholderPlatformTags []string                        `json:"placeholderPlatformTags,omitempty"`
	BalancerExists          bool                            `json:"balancerExists"`
	BalancerFailClosed      bool                            `json:"balancerFailClosed"`
	HasGlobalAIRoute        bool                            `json:"hasGlobalAiRoute"`
	InboundBindings         map[string]InboundEgressBinding `json:"inboundBindings,omitempty"`
}

var (
	xrayEgressCacheMu      sync.RWMutex
	cachedXrayEgressHash   string
	cachedXrayEgressResult XrayEgressProfile
)

// ParseXrayEgressProfile inspects a raw xrayTemplateConfig JSON string and
// extracts real residential SOCKS outbounds, unreplaced MVP placeholders,
// and inboundTag-to-egress routing bindings. Results are memoized by SHA-256.
func ParseXrayEgressProfile(templateJSON string) XrayEgressProfile {
	trimmed := strings.TrimSpace(templateJSON)
	if trimmed == "" {
		return XrayEgressProfile{}
	}
	sum := sha256.Sum256([]byte(trimmed))
	hash := hex.EncodeToString(sum[:])

	xrayEgressCacheMu.RLock()
	if cachedXrayEgressHash == hash {
		cached := cloneXrayEgressProfile(cachedXrayEgressResult)
		xrayEgressCacheMu.RUnlock()
		return cached
	}
	xrayEgressCacheMu.RUnlock()

	profile := parseXrayEgressProfileUncached(trimmed, hash)

	xrayEgressCacheMu.Lock()
	cachedXrayEgressHash = hash
	cachedXrayEgressResult = cloneXrayEgressProfile(profile)
	xrayEgressCacheMu.Unlock()

	return profile
}

func parseXrayEgressProfileUncached(templateJSON, hash string) XrayEgressProfile {
	profile := XrayEgressProfile{
		TemplateHash:    hash,
		InboundBindings: make(map[string]InboundEgressBinding),
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(templateJSON), &doc); err != nil {
		return profile
	}

	outbounds, _ := doc["outbounds"].([]any)
	outboundByTag := make(map[string]map[string]any, len(outbounds))
	realOutbounds := make(map[string]struct{})
	var residentialTags []string
	var placeholderTags []string

	for _, raw := range outbounds {
		ob, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tag, _ := ob["tag"].(string)
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		outboundByTag[tag] = ob

		protocol, _ := ob["protocol"].(string)
		protocol = strings.ToLower(strings.TrimSpace(protocol))
		_, hasMvpMarker := ob["_gatewayEgressMvp"]

		if (hasMvpMarker || isGatewayPlatformTag(tag)) && (protocol == "" || protocol == "freedom") {
			placeholderTags = appendUniqueString(placeholderTags, tag)
			continue
		}

		if protocol == "socks" && strings.Contains(strings.ToLower(tag), "residential") {
			realOutbounds[tag] = struct{}{}
			residentialTags = appendUniqueString(residentialTags, tag)
		}
	}

	routing, _ := doc["routing"].(map[string]any)
	balancers, _ := routing["balancers"].([]any)
	balancerTargets := make(map[string][]string)

	for _, raw := range balancers {
		bal, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		balTag, _ := bal["tag"].(string)
		balTag = strings.TrimSpace(balTag)
		if balTag == "" {
			continue
		}
		selectors := extractStringList(bal["selector"])
		matchedSelectors := make([]string, 0, len(selectors))
		for _, sel := range selectors {
			for tag, ob := range outboundByTag {
				protocol, _ := ob["protocol"].(string)
				if strings.EqualFold(strings.TrimSpace(protocol), "freedom") || strings.EqualFold(strings.TrimSpace(protocol), "blackhole") {
					continue
				}
				if tag == sel || (strings.HasPrefix(tag, sel) && len(sel) > 0) {
					matchedSelectors = appendUniqueString(matchedSelectors, tag)
					if balTag == "ai-residential" {
						realOutbounds[tag] = struct{}{}
						residentialTags = appendUniqueString(residentialTags, tag)
					}
				}
			}
		}
		balancerTargets[balTag] = matchedSelectors
		if balTag == "ai-residential" {
			profile.BalancerExists = true
			fallbackTag, _ := bal["fallbackTag"].(string)
			profile.BalancerFailClosed = strings.TrimSpace(fallbackTag) == "blocked"
		}
	}

	rules, _ := routing["rules"].([]any)
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		outboundTag, _ := rule["outboundTag"].(string)
		outboundTag = strings.TrimSpace(outboundTag)
		balancerTag, _ := rule["balancerTag"].(string)
		balancerTag = strings.TrimSpace(balancerTag)

		var targetOutbounds []string
		var rulePlatforms []string
		isResidentialRule := false

		if balancerTag == "ai-residential" && len(balancerTargets[balancerTag]) > 0 {
			isResidentialRule = true
			targetOutbounds = balancerTargets[balancerTag]
		} else if _, ok := realOutbounds[outboundTag]; ok {
			isResidentialRule = true
			targetOutbounds = []string{outboundTag}
		} else if platform := platformFromOutboundTag(outboundTag); platform != "" {
			if ob, exists := outboundByTag[outboundTag]; exists {
				proto, _ := ob["protocol"].(string)
				if proto != "" && !strings.EqualFold(proto, "freedom") && !strings.EqualFold(proto, "blackhole") {
					isResidentialRule = true
					targetOutbounds = []string{outboundTag}
					rulePlatforms = appendUniqueString(rulePlatforms, platform)
				}
			}
		}

		if !isResidentialRule {
			continue
		}

		for _, domain := range extractStringList(rule["domain"]) {
			for _, p := range inferPlatformsFromDomain(domain) {
				rulePlatforms = appendUniqueString(rulePlatforms, p)
			}
		}

		inboundTags := extractStringList(rule["inboundTag"])
		if len(inboundTags) == 0 {
			if balancerTag == "ai-residential" || len(rulePlatforms) > 0 {
				profile.HasGlobalAIRoute = true
			}
			continue
		}

		for _, inTag := range inboundTags {
			binding := profile.InboundBindings[inTag]
			binding.HasResidentialRoute = true
			for _, obTag := range targetOutbounds {
				binding.MatchedOutbounds = appendUniqueString(binding.MatchedOutbounds, obTag)
			}
			for _, p := range rulePlatforms {
				binding.Platforms = appendUniqueString(binding.Platforms, p)
			}
			if profile.BalancerFailClosed {
				binding.FailClosed = true
			}
			profile.InboundBindings[inTag] = binding
		}
	}

	slices.Sort(residentialTags)
	slices.Sort(placeholderTags)
	profile.ResidentialOutboundTags = residentialTags
	profile.PlaceholderPlatformTags = placeholderTags
	return profile
}

func isGatewayPlatformTag(tag string) bool {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "openai-egress", "anthropic-egress", "gemini-egress":
		return true
	default:
		return false
	}
}

func platformFromOutboundTag(tag string) string {
	lower := strings.ToLower(strings.TrimSpace(tag))
	switch {
	case strings.Contains(lower, "anthropic"), strings.Contains(lower, "claude"):
		return "claude"
	case strings.Contains(lower, "openai"), strings.Contains(lower, "chatgpt"):
		return "openai"
	case strings.Contains(lower, "antigravity"), strings.Contains(lower, "cloudcode"):
		return "antigravity"
	case strings.Contains(lower, "gemini"):
		return "gemini"
	default:
		return ""
	}
}

func inferPlatformsFromDomain(domain string) []string {
	lower := strings.ToLower(domain)
	var out []string
	if strings.Contains(lower, "anthropic") || strings.Contains(lower, "claude") {
		out = appendUniqueString(out, "claude")
	}
	if strings.Contains(lower, "openai") || strings.Contains(lower, "chatgpt") || strings.Contains(lower, "oaistatic") || strings.Contains(lower, "oaiusercontent") || strings.Contains(lower, "sora.com") {
		out = appendUniqueString(out, "openai")
	}
	if strings.Contains(lower, "daily-cloudcode-pa") || strings.Contains(lower, "cloudcode-pa") {
		out = appendUniqueString(out, "antigravity")
	}
	if strings.Contains(lower, "gemini") || strings.Contains(lower, "generativelanguage") || strings.Contains(lower, "aistudio") || strings.Contains(lower, "makersuite") || strings.Contains(lower, "aiplatform") {
		out = appendUniqueString(out, "gemini")
	}
	return out
}

func extractStringList(raw any) []string {
	switch v := raw.(type) {
	case []string:
		var out []string
		for _, item := range v {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case []any:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out
	case string:
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return []string{trimmed}
		}
	}
	return nil
}

func appendUniqueString(slice []string, item string) []string {
	if item == "" || slices.Contains(slice, item) {
		return slice
	}
	return append(slice, item)
}

func cloneXrayEgressProfile(src XrayEgressProfile) XrayEgressProfile {
	dst := XrayEgressProfile{
		TemplateHash:            src.TemplateHash,
		ResidentialOutboundTags: slices.Clone(src.ResidentialOutboundTags),
		PlaceholderPlatformTags: slices.Clone(src.PlaceholderPlatformTags),
		BalancerExists:          src.BalancerExists,
		BalancerFailClosed:      src.BalancerFailClosed,
		HasGlobalAIRoute:        src.HasGlobalAIRoute,
		InboundBindings:         make(map[string]InboundEgressBinding, len(src.InboundBindings)),
	}
	for k, v := range src.InboundBindings {
		dst.InboundBindings[k] = InboundEgressBinding{
			HasResidentialRoute: v.HasResidentialRoute,
			MatchedOutbounds:    slices.Clone(v.MatchedOutbounds),
			Platforms:           slices.Clone(v.Platforms),
			FailClosed:          v.FailClosed,
		}
	}
	return dst
}
