package entity

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

const (
	ClashAIPolicyModeClaudeOnly = "claude-only"
	ClashAIPolicyModeSplit      = "split"
	ClashAIPolicyModeUnified    = "unified"

	ClashAIGroupTypeSelect   = "select"
	ClashAIGroupTypeFallback = "fallback"
)

// ClashAIExtraRule represents a validated custom domain rule appended to a
// platform anti-leak group in Clash/Mihomo subscriptions.
type ClashAIExtraRule struct {
	Platform string
	Type     string
	Domain   string
}

var blockedAISharedRootDomains = map[string]struct{}{
	"google.com":     {},
	"googleapis.com": {},
	"gstatic.com":    {},
	"cloudflare.com": {},
	"github.com":     {},
	"amazonaws.com":  {},
	"azure.com":      {},
	"microsoft.com":  {},
	"apple.com":      {},
}

var allowedClashAIPlatforms = map[string]struct{}{
	"claude":      {},
	"openai":      {},
	"gemini":      {},
	"antigravity": {},
}

// ValidateClashAIExtraRules parses and validates operator-supplied AI anti-leak
// domain rules formatted as `<platform>:<DOMAIN|DOMAIN-SUFFIX>,<domain>`.
func ValidateClashAIExtraRules(raw string) ([]ClashAIExtraRule, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	seen := make(map[string]struct{})
	var parsed []ClashAIExtraRule

	for idx, rawLine := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		lineNo := idx + 1
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.ContainsAny(line, "\"'`\\") || hasControlRune(line) {
			return nil, fmt.Errorf("subClashAiExtraRules line %d contains disallowed characters", lineNo)
		}

		platformPart, rulePart, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("subClashAiExtraRules line %d must use <platform>:<DOMAIN|DOMAIN-SUFFIX>,<domain>", lineNo)
		}
		platform := strings.ToLower(strings.TrimSpace(platformPart))
		if _, valid := allowedClashAIPlatforms[platform]; !valid {
			return nil, fmt.Errorf("subClashAiExtraRules line %d has unsupported platform %q", lineNo, platform)
		}

		parts := strings.Split(strings.TrimSpace(rulePart), ",")
		if len(parts) != 2 {
			return nil, fmt.Errorf("subClashAiExtraRules line %d must contain exactly <DOMAIN|DOMAIN-SUFFIX>,<domain>", lineNo)
		}
		ruleType := strings.ToUpper(strings.TrimSpace(parts[0]))
		if ruleType != "DOMAIN" && ruleType != "DOMAIN-SUFFIX" {
			return nil, fmt.Errorf("subClashAiExtraRules line %d rule type must be DOMAIN or DOMAIN-SUFFIX", lineNo)
		}

		domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parts[1])), ".")
		if !isValidClashRuleDomain(domain) {
			return nil, fmt.Errorf("subClashAiExtraRules line %d has invalid domain %q", lineNo, parts[1])
		}
		if _, blocked := blockedAISharedRootDomains[domain]; blocked {
			return nil, fmt.Errorf("subClashAiExtraRules line %d refuses broad shared root domain %q", lineNo, domain)
		}

		key := platform + ":" + ruleType + "," + domain
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		parsed = append(parsed, ClashAIExtraRule{
			Platform: platform,
			Type:     ruleType,
			Domain:   domain,
		})
	}
	return parsed, nil
}

// ValidateClashRuleProviderBase validates an optional pinned HTTPS base URL for
// Mihomo rule providers, returning a slash-terminated canonical form.
func ValidateClashRuleProviderBase(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if hasControlRune(trimmed) || strings.ContainsAny(trimmed, " \t\r\n\"'`") {
		return "", fmt.Errorf("subClashRuleProviderBase must not contain whitespace or quotes")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("subClashRuleProviderBase must be an https:// URL with a valid host")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("subClashRuleProviderBase must not contain credentials")
	}
	if !strings.HasSuffix(trimmed, "/") {
		trimmed += "/"
	}
	return trimmed, nil
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isValidClashRuleDomain(domain string) bool {
	if len(domain) < 3 || len(domain) > 253 {
		return false
	}
	if net.ParseIP(domain) != nil || !strings.Contains(domain, ".") {
		return false
	}
	labels := strings.Split(domain, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}
