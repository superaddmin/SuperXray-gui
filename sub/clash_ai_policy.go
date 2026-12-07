package sub

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
)

//go:embed rules/openai.txt
var clashOpenAIRuleMatchers string

//go:embed rules/gemini.txt
var clashGeminiRuleMatchers string

//go:embed rules/antigravity.txt
var clashAntigravityRuleMatchers string

const defaultClashFallbackTestURL = "http://www.gstatic.com/generate_204"

// ClashAIPolicyOptions controls DNS decoupling, node tiering, and multi-platform
// AI anti-leak generation in Clash/Mihomo subscriptions.
type ClashAIPolicyOptions struct {
	Mode             string
	GroupType        string
	ResidentialOnly  bool
	BlockQuic        bool
	DnsFollowAiGroup bool
	ExtraRules       string
	RuleProviderBase string
	FallbackTestURL  string
}

// ClashAIPolicyGroupDiagnostic summarizes a generated AI or DNS policy group.
type ClashAIPolicyGroupDiagnostic struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	MemberCount  int      `json:"memberCount"`
	TopNode      string   `json:"topNode,omitempty"`
	Members      []string `json:"members,omitempty"`
	FallbackUsed bool     `json:"fallbackUsed,omitempty"`
}

// ClashAIPolicyDiagnostic reports the active Clash AI anti-leak state for /diagnose.
type ClashAIPolicyDiagnostic struct {
	Mode                       string                         `json:"mode"`
	GroupType                  string                         `json:"groupType"`
	FullTemplate               bool                           `json:"fullTemplate"`
	DNSDecoupled               bool                           `json:"dnsDecoupled"`
	DNSFollowAIGroup           bool                           `json:"dnsFollowAiGroup"`
	BlockQuic                  bool                           `json:"blockQuic"`
	ResidentialOnly            bool                           `json:"residentialOnly"`
	ResidentialFallbackUsed    bool                           `json:"residentialFallbackUsed"`
	Groups                     []ClashAIPolicyGroupDiagnostic `json:"groups,omitempty"`
	XrayResidentialReady       bool                           `json:"xrayResidentialReady"`
	XrayResidentialOutbounds   []string                       `json:"xrayResidentialOutbounds,omitempty"`
	PlaceholderPlatformTags    []string                       `json:"placeholderPlatformTags,omitempty"`
	XrayTemplatePendingRestart bool                           `json:"xrayTemplatePendingRestart,omitempty"`
	RuleConflicts              []string                       `json:"ruleConflicts,omitempty"`
}

type aiRuleMatcher struct {
	Platform string
	Type     string // DOMAIN or DOMAIN-SUFFIX
	Domain   string
}

type aiPlatformSpec struct {
	Platform      string
	GroupBaseName string
	RawMatchers   string
}

func defaultClashAIPolicyOptions() ClashAIPolicyOptions {
	return ClashAIPolicyOptions{
		Mode:             entity.ClashAIPolicyModeClaudeOnly,
		GroupType:        entity.ClashAIGroupTypeSelect,
		DnsFollowAiGroup: true,
		RuleProviderBase: clashFullTemplateProviderBase,
		FallbackTestURL:  defaultClashFallbackTestURL,
	}
}

func normalizeClashAIPolicyOptions(opts ClashAIPolicyOptions) ClashAIPolicyOptions {
	out := defaultClashAIPolicyOptions()
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	switch mode {
	case entity.ClashAIPolicyModeClaudeOnly, entity.ClashAIPolicyModeSplit, entity.ClashAIPolicyModeUnified:
		out.Mode = mode
	}
	groupType := strings.ToLower(strings.TrimSpace(opts.GroupType))
	switch groupType {
	case entity.ClashAIGroupTypeSelect, entity.ClashAIGroupTypeFallback:
		out.GroupType = groupType
	}
	out.ResidentialOnly = opts.ResidentialOnly
	out.BlockQuic = opts.BlockQuic
	out.DnsFollowAiGroup = opts.DnsFollowAiGroup
	out.ExtraRules = opts.ExtraRules
	if base := strings.TrimSpace(opts.RuleProviderBase); base != "" {
		if !strings.HasSuffix(base, "/") {
			base += "/"
		}
		out.RuleProviderBase = base
	}
	if testURL := strings.TrimSpace(opts.FallbackTestURL); testURL != "" {
		out.FallbackTestURL = testURL
	}
	return out
}

func activePlatformSpecs(mode string) []aiPlatformSpec {
	switch mode {
	case entity.ClashAIPolicyModeSplit:
		return []aiPlatformSpec{
			{Platform: "claude", GroupBaseName: "CLAUDE", RawMatchers: clashClaudeRuleMatchers},
			{Platform: "openai", GroupBaseName: "OPENAI", RawMatchers: clashOpenAIRuleMatchers},
			{Platform: "gemini", GroupBaseName: "GEMINI", RawMatchers: clashGeminiRuleMatchers},
			{Platform: "antigravity", GroupBaseName: "ANTIGRAVITY", RawMatchers: clashAntigravityRuleMatchers},
		}
	case entity.ClashAIPolicyModeUnified:
		return []aiPlatformSpec{
			{Platform: "unified", GroupBaseName: "AI-STRICT"},
		}
	default:
		return []aiPlatformSpec{
			{Platform: "claude", GroupBaseName: "CLAUDE", RawMatchers: clashClaudeRuleMatchers},
		}
	}
}

func parseEmbeddedMatchers(platform, raw string) []aiRuleMatcher {
	var out []aiRuleMatcher
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		parts := strings.SplitN(trimmed, ",", 2)
		if len(parts) != 2 {
			continue
		}
		ruleType := strings.ToUpper(strings.TrimSpace(parts[0]))
		domain := strings.ToLower(strings.TrimSpace(parts[1]))
		if (ruleType != "DOMAIN" && ruleType != "DOMAIN-SUFFIX") || domain == "" {
			continue
		}
		out = append(out, aiRuleMatcher{
			Platform: platform,
			Type:     ruleType,
			Domain:   domain,
		})
	}
	return out
}

func parseExtraAIMatchers(raw string) map[string][]aiRuleMatcher {
	byPlatform := make(map[string][]aiRuleMatcher)
	validated, err := entity.ValidateClashAIExtraRules(raw)
	if err != nil {
		return byPlatform
	}
	for _, item := range validated {
		byPlatform[item.Platform] = append(byPlatform[item.Platform], aiRuleMatcher(item))
	}
	return byPlatform
}

func buildMatchersForSpec(spec aiPlatformSpec, extra map[string][]aiRuleMatcher) []aiRuleMatcher {
	var raw []aiRuleMatcher
	if spec.Platform == "unified" {
		raw = append(raw, parseEmbeddedMatchers("claude", clashClaudeRuleMatchers)...)
		raw = append(raw, parseEmbeddedMatchers("openai", clashOpenAIRuleMatchers)...)
		raw = append(raw, parseEmbeddedMatchers("gemini", clashGeminiRuleMatchers)...)
		raw = append(raw, parseEmbeddedMatchers("antigravity", clashAntigravityRuleMatchers)...)
		for _, p := range []string{"claude", "openai", "gemini", "antigravity"} {
			raw = append(raw, extra[p]...)
		}
	} else {
		raw = append(raw, parseEmbeddedMatchers(spec.Platform, spec.RawMatchers)...)
		raw = append(raw, extra[spec.Platform]...)
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]aiRuleMatcher, 0, len(raw))
	for _, item := range raw {
		key := item.Type + "," + item.Domain
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}

func allocateUniqueGroupName(base string, used map[string]struct{}) string {
	candidate := base
	if _, taken := used[candidate]; taken {
		for suffix := 2; ; suffix++ {
			next := fmt.Sprintf("%s-%d", base, suffix)
			if _, exists := used[next]; !exists {
				candidate = next
				break
			}
		}
	}
	used[candidate] = struct{}{}
	return candidate
}

func buildPolicyGroupMap(name, requestedType string, members []string, testURL string) (map[string]any, string) {
	actualType := entity.ClashAIGroupTypeSelect
	if requestedType == entity.ClashAIGroupTypeFallback && len(members) >= 2 {
		actualType = entity.ClashAIGroupTypeFallback
	}
	group := map[string]any{
		"name":    name,
		"type":    actualType,
		"proxies": members,
	}
	if actualType == entity.ClashAIGroupTypeFallback {
		group["url"] = testURL
		group["interval"] = 300
		group["timeout"] = 5000
	}
	return group, actualType
}

func emitMatchersForGroup(matchers []aiRuleMatcher, groupName string, blockQuic bool) []string {
	rules := make([]string, 0, len(matchers)*3)
	for _, m := range matchers {
		matcherExpr := m.Type + "," + m.Domain
		if blockQuic {
			rules = append(rules, fmt.Sprintf("AND,((NETWORK,UDP),(DST-PORT,443),(%s)),REJECT", matcherExpr))
		}
		// Mihomo skips a matching proxy rule when the selected node cannot carry UDP.
		// The adjacent REJECT prevents falling through to any subsequent DIRECT rule.
		rules = append(rules, matcherExpr+","+groupName, matcherExpr+",REJECT")
	}
	return rules
}

func aiDomainPolicyPatterns(matchers []aiRuleMatcher) []string {
	seen := make(map[string]struct{}, len(matchers))
	patterns := make([]string, 0, len(matchers))
	for _, m := range matchers {
		pattern := m.Domain
		if m.Type == "DOMAIN-SUFFIX" {
			pattern = "+." + m.Domain
		}
		if _, ok := seen[pattern]; ok {
			continue
		}
		seen[pattern] = struct{}{}
		patterns = append(patterns, pattern)
	}
	return patterns
}

func detectAIRoutingConflicts(userRules string, fullTemplate bool, matchers []aiRuleMatcher) []string {
	if strings.TrimSpace(userRules) == "" || len(matchers) == 0 {
		return nil
	}
	protected := make([]string, 0, len(matchers))
	for _, m := range matchers {
		protected = append(protected, strings.ToLower(m.Domain))
	}

	var conflicts []string
	seen := make(map[string]struct{})
	for _, rawLine := range strings.Split(strings.ReplaceAll(userRules, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, ",") {
			continue
		}
		parts := strings.Split(line, ",")
		ruleType := strings.ToUpper(strings.TrimSpace(parts[0]))
		if fullTemplate && ruleType == "MATCH" {
			continue
		}
		if len(parts) < 2 {
			continue
		}
		if ruleType == "MATCH" {
			target := strings.ToUpper(strings.TrimSpace(parts[1]))
			if target == "DIRECT" {
				conflicts = appendUniqueString(conflicts, line)
			}
			continue
		}
		if len(parts) < 3 {
			continue
		}
		target := strings.ToUpper(strings.TrimSpace(parts[2]))
		if target != "DIRECT" && target != "PROXY" {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(parts[1]))
		for _, dom := range protected {
			if dom == host || strings.HasSuffix(dom, "."+host) || strings.HasSuffix(host, "."+dom) {
				if _, ok := seen[line]; !ok {
					seen[line] = struct{}{}
					conflicts = append(conflicts, line)
				}
				break
			}
		}
	}
	slices.Sort(conflicts)
	return conflicts
}
