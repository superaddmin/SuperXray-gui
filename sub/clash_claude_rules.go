package sub

import (
	_ "embed"
	"slices"
	"strings"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

//go:embed rules/claude.txt
var clashClaudeRuleMatchers string

func (s *SubClashService) buildClashConfig(proxies []map[string]any) ClashConfig {
	entries := make([]clashProxyEntry, 0, len(proxies))
	for _, proxy := range proxies {
		entries = append(entries, clashProxyEntry{Proxy: proxy})
	}
	return s.buildClashConfigFromEntries(entries)
}

func (s *SubClashService) buildClashConfigFromEntries(rawEntries []clashProxyEntry) ClashConfig {
	config, _ := s.buildClashConfigWithDiagnostics(rawEntries, nil)
	return config
}

func (s *SubClashService) buildClashConfigWithDiagnostics(rawEntries []clashProxyEntry, counts map[*model.Inbound]generatedNodeCount) (ClashConfig, ClashAIPolicyDiagnostic) {
	opts := normalizeClashAIPolicyOptions(s.aiPolicy)
	egress := ParseXrayEgressProfile(s.xrayTemplateJSON)

	reservedNames := map[string]struct{}{
		"PROXY":  {},
		"DIRECT": {},
		"REJECT": {},
	}
	usedProxyNames := make(map[string]struct{}, len(rawEntries)+len(reservedNames))
	for k := range reservedNames {
		usedProxyNames[k] = struct{}{}
	}

	proxies := make([]map[string]any, 0, len(rawEntries))
	proxyNames := make([]string, 0, len(rawEntries))
	classified := make([]clashProxyEntry, 0, len(rawEntries))

	for _, rawEntry := range rawEntries {
		proxy := rawEntry.Proxy
		if len(proxy) == 0 {
			continue
		}
		name, ok := proxy["name"].(string)
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		uniqueName := allocateUniqueGroupName(name, usedProxyNames)
		if uniqueName != name {
			proxy["name"] = uniqueName
		}
		proxies = append(proxies, proxy)
		if counts != nil {
			count := counts[rawEntry.Inbound]
			count.total++
			if udp, _ := proxy["udp"].(bool); udp {
				count.udp++
			}
			counts[rawEntry.Inbound] = count
		}
		proxyNames = append(proxyNames, uniqueName)

		entry := classifyProxyEntry(rawEntry.Inbound, proxy, egress)
		entry.Name = uniqueName
		classified = append(classified, entry)
	}

	usedGroupNames := make(map[string]struct{}, len(proxyNames)+len(reservedNames)+8)
	for k := range reservedNames {
		usedGroupNames[k] = struct{}{}
	}
	for _, name := range proxyNames {
		usedGroupNames[name] = struct{}{}
	}

	generalProxyNames := append(slices.Clone(proxyNames), "DIRECT")
	proxyGroups := []map[string]any{
		{"name": "PROXY", "type": "select", "proxies": generalProxyNames},
	}

	extraMatchers := parseExtraAIMatchers(opts.ExtraRules)
	specs := activePlatformSpecs(opts.Mode)

	var aiRules []string
	var allActiveMatchers []aiRuleMatcher
	var groupDiagnostics []ClashAIPolicyGroupDiagnostic
	anyResidentialFallback := false

	for _, spec := range specs {
		matchers := buildMatchersForSpec(spec, extraMatchers)
		platformHint := spec.Platform
		if platformHint == "unified" {
			platformHint = ""
		}
		members, _, fallbackUsed := selectTieredProxyNames(classified, platformHint, opts.ResidentialOnly)
		if fallbackUsed {
			anyResidentialFallback = true
		}

		groupName := allocateUniqueGroupName(spec.GroupBaseName, usedGroupNames)
		groupMap, actualType := buildPolicyGroupMap(groupName, opts.GroupType, members, opts.FallbackTestURL)
		proxyGroups = append(proxyGroups, groupMap)

		aiRules = append(aiRules, emitMatchersForGroup(matchers, groupName, s.fullTemplate && opts.BlockQuic)...)
		allActiveMatchers = append(allActiveMatchers, matchers...)

		topNode := ""
		if len(members) > 0 {
			topNode = members[0]
		}
		groupDiagnostics = append(groupDiagnostics, ClashAIPolicyGroupDiagnostic{
			Name:         groupName,
			Type:         actualType,
			MemberCount:  len(members),
			TopNode:      topNode,
			Members:      members,
			FallbackUsed: fallbackUsed,
		})
	}

	config := ClashConfig{
		Proxies:     proxies,
		ProxyGroups: proxyGroups,
		Rules:       s.buildClashRules(),
	}

	dnsDecoupled := false
	if s.fullTemplate {
		nodeRules, nodeDomains := clashNodeAddressExceptions(proxies)
		aiDNSGroup := ""
		if len(proxyNames) > 0 {
			aiDNSGroup = allocateUniqueGroupName("AI-DNS", usedGroupNames)
			dnsMembers, _, dnsFallback := selectTieredProxyNames(classified, "", opts.ResidentialOnly)
			if dnsFallback {
				anyResidentialFallback = true
			}
			dnsGroupMap, dnsActualType := buildPolicyGroupMap(aiDNSGroup, opts.GroupType, dnsMembers, opts.FallbackTestURL)
			config.ProxyGroups = append(config.ProxyGroups, dnsGroupMap)
			dnsDecoupled = true

			dnsTop := ""
			if len(dnsMembers) > 0 {
				dnsTop = dnsMembers[0]
			}
			groupDiagnostics = append(groupDiagnostics, ClashAIPolicyGroupDiagnostic{
				Name:         aiDNSGroup,
				Type:         dnsActualType,
				MemberCount:  len(dnsMembers),
				TopNode:      dnsTop,
				Members:      dnsMembers,
				FallbackUsed: dnsFallback,
			})
		}

		config.Rules = s.buildFullClashRulesWithDNSGroup(nodeRules, aiDNSGroup)
		policyBindGroup := ""
		if opts.DnsFollowAiGroup {
			policyBindGroup = aiDNSGroup
		}
		config.DNS = clashFullTemplateDNSWithPolicy(nodeDomains, policyBindGroup, allActiveMatchers)
		config.RuleProviders = clashFullTemplateRuleProvidersWithBase(opts.RuleProviderBase)
		config.Sniffer = clashFullTemplateSniffer()
	}

	// Apply AI rules unconditionally before custom exceptions and IP rules so shared CDN IPs cannot leak.
	config.Rules = append(aiRules, config.Rules...)

	var conflicts []string
	if s.routingEnabled {
		conflicts = detectAIRoutingConflicts(s.routingRules, s.fullTemplate, allActiveMatchers)
	}

	diag := ClashAIPolicyDiagnostic{
		Mode:                     opts.Mode,
		GroupType:                opts.GroupType,
		FullTemplate:             s.fullTemplate,
		DNSDecoupled:             dnsDecoupled,
		DNSFollowAIGroup:         opts.DnsFollowAiGroup,
		BlockQuic:                s.fullTemplate && opts.BlockQuic,
		ResidentialOnly:          opts.ResidentialOnly,
		ResidentialFallbackUsed:  anyResidentialFallback,
		Groups:                   groupDiagnostics,
		XrayResidentialReady:     len(egress.ResidentialOutboundTags) > 0 && (egress.BalancerFailClosed || !egress.BalancerExists),
		XrayResidentialOutbounds: egress.ResidentialOutboundTags,
		PlaceholderPlatformTags:  egress.PlaceholderPlatformTags,
		RuleConflicts:            conflicts,
	}
	return config, diag
}
