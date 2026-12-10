package sub

import (
	"slices"
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
)

func TestParseXrayEgressProfileDistinguishesRealResidentialFromFreedomPlaceholders(t *testing.T) {
	templateJSON := `{
		"outbounds": [
			{"tag": "direct", "protocol": "freedom"},
			{"tag": "blocked", "protocol": "blackhole"},
			{"tag": "openai-egress", "protocol": "freedom", "_gatewayEgressMvp": {"platform": "openai"}},
			{"tag": "anthropic-egress", "protocol": "freedom"},
			{"tag": "residential-us-1", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.10", "port": 1080}]}}
		],
		"routing": {
			"balancers": [
				{"tag": "ai-residential", "selector": ["residential-us-"], "fallbackTag": "blocked"}
			],
			"rules": [
				{
					"type": "field",
					"inboundTag": ["in-claude-res"],
					"domain": ["domain:anthropic.com", "domain:claude.ai"],
					"balancerTag": "ai-residential"
				},
				{
					"type": "field",
					"inboundTag": ["in-placeholder"],
					"domain": ["domain:openai.com"],
					"outboundTag": "openai-egress"
				}
			]
		}
	}`

	profile := ParseXrayEgressProfile(templateJSON)

	if !slices.Equal(profile.ResidentialOutboundTags, []string{"residential-us-1"}) {
		t.Fatalf("ResidentialOutboundTags = %v, want [residential-us-1]", profile.ResidentialOutboundTags)
	}
	if !slices.Equal(profile.PlaceholderPlatformTags, []string{"anthropic-egress", "openai-egress"}) {
		t.Fatalf("PlaceholderPlatformTags = %v, want [anthropic-egress openai-egress]", profile.PlaceholderPlatformTags)
	}
	if !profile.BalancerExists || !profile.BalancerFailClosed {
		t.Fatalf("balancer = exists:%v failClosed:%v, want true/true", profile.BalancerExists, profile.BalancerFailClosed)
	}

	binding, ok := profile.InboundBindings["in-claude-res"]
	if !ok || !binding.HasResidentialRoute || !binding.FailClosed {
		t.Fatalf("in-claude-res binding = %#v, want verified residential fail-closed binding", binding)
	}
	if !slices.Contains(binding.Platforms, "claude") {
		t.Fatalf("in-claude-res platforms = %v, want claude inferred", binding.Platforms)
	}
	if _, leaked := profile.InboundBindings["in-placeholder"]; leaked {
		t.Fatalf("freedom placeholder inbound must not receive verified residential binding: %#v", profile.InboundBindings["in-placeholder"])
	}
}

func TestTieredProxySelectionPriorityAndResidentialFailSafe(t *testing.T) {
	templateJSON := `{
		"outbounds": [
			{"tag": "residential-us-1", "protocol": "socks", "settings": {"servers": [{"address": "198.51.100.10", "port": 1080}]}}
		],
		"routing": {
			"balancers": [{"tag": "ai-residential", "selector": ["residential-"], "fallbackTag": "blocked"}],
			"rules": [{"type": "field", "inboundTag": ["in-xres"], "domain": ["domain:anthropic.com"], "balancerTag": "ai-residential"}]
		}
	}`

	entries := []clashProxyEntry{
		{
			Inbound: &model.Inbound{Id: 1, Tag: "in-std-http", Remark: "vps-http", Protocol: model.HTTP},
			Proxy:   map[string]any{"name": "std-http", "type": "http", "server": "a.example.com", "port": 80},
		},
		{
			Inbound: &model.Inbound{Id: 2, Tag: "in-clean", Remark: "clean-[res]-claude", Protocol: model.VLESS},
			Proxy:   map[string]any{"name": "clean-tag-claude", "type": "vless", "server": "b.example.com", "port": 443, "udp": true},
		},
		{
			Inbound: &model.Inbound{Id: 3, Tag: "in-std-udp", Remark: "vps-udp", Protocol: model.VLESS},
			Proxy:   map[string]any{"name": "std-udp", "type": "vless", "server": "c.example.com", "port": 443, "udp": true},
		},
		{
			Inbound: &model.Inbound{Id: 4, Tag: "in-xres", Remark: "hk-node", Protocol: model.VLESS},
			Proxy:   map[string]any{"name": "xray-verified", "type": "vless", "server": "d.example.com", "port": 443, "udp": true},
		},
	}

	svcAll := NewSubClashService(&SubService{}).
		WithXrayTemplateJSON(templateJSON).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:            entity.ClashAIPolicyModeClaudeOnly,
			GroupType:       entity.ClashAIGroupTypeSelect,
			ResidentialOnly: false,
		})
	cfgAll := svcAll.buildClashConfigFromEntries(entries)
	groupsAll := groupMapByName(t, cfgAll.ProxyGroups)
	membersAll := decodeGroupMembers(t, groupsAll["CLAUDE"])
	wantOrder := []string{"xray-verified", "clean-tag-claude", "std-udp", "std-http"}
	if !slices.Equal(membersAll, wantOrder) {
		t.Fatalf("tiered CLAUDE members = %v, want %v", membersAll, wantOrder)
	}

	// Strict residential-only retains only verified residential + clean-tag nodes.
	svcStrict := NewSubClashService(&SubService{}).
		WithXrayTemplateJSON(templateJSON).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:            entity.ClashAIPolicyModeClaudeOnly,
			GroupType:       entity.ClashAIGroupTypeSelect,
			ResidentialOnly: true,
		})
	cfgStrict, diagStrict := svcStrict.buildClashConfigWithDiagnostics(entries, nil)
	strictMembers := decodeGroupMembers(t, groupMapByName(t, cfgStrict.ProxyGroups)["CLAUDE"])
	wantStrict := []string{"xray-verified", "clean-tag-claude"}
	if !slices.Equal(strictMembers, wantStrict) || diagStrict.ResidentialFallbackUsed {
		t.Fatalf("strict members=%v fallback=%v, want %v / false", strictMembers, diagStrict.ResidentialFallbackUsed, wantStrict)
	}

	// Fail-Safe: when 0 residential/clean nodes match, never return empty or insert DIRECT.
	standardOnly := []map[string]any{
		{"name": "plain-vps-1", "type": "vless", "server": "e.example.com", "port": 443, "udp": true},
		{"name": "plain-vps-2", "type": "vless", "server": "f.example.com", "port": 443, "udp": true},
	}
	svcFallback := NewSubClashService(&SubService{}).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:            entity.ClashAIPolicyModeClaudeOnly,
			ResidentialOnly: true,
		})
	fallbackEntries := []clashProxyEntry{{Proxy: standardOnly[0]}, {Proxy: standardOnly[1]}}
	cfgFailSafe, diagFailSafe := svcFallback.buildClashConfigWithDiagnostics(fallbackEntries, nil)
	failSafeMembers := decodeGroupMembers(t, groupMapByName(t, cfgFailSafe.ProxyGroups)["CLAUDE"])
	if !diagFailSafe.ResidentialFallbackUsed || !slices.Equal(failSafeMembers, []string{"plain-vps-1", "plain-vps-2"}) {
		t.Fatalf("Fail-Safe members=%v fallback=%v", failSafeMembers, diagFailSafe.ResidentialFallbackUsed)
	}
	if slices.Contains(failSafeMembers, "DIRECT") || len(failSafeMembers) == 0 {
		t.Fatalf("Fail-Safe must never emit empty or DIRECT: %v", failSafeMembers)
	}
}

func TestDiagnoseClashSubscriptionReportsConflictsPlaceholdersAndRestart(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	client := matrixClient("diag-clash@example")
	inbound := matrixInbound(model.VLESS, 13402, client)
	inbound.Tag = "in-plain"
	inbound.Enable = true

	clashSvc := NewSubClashService(&SubService{remarkModel: "-ieo"}).
		WithFullTemplate(true).
		WithRoutingSettings(true, "DOMAIN-SUFFIX,claude.ai,DIRECT\nDOMAIN-SUFFIX,example.com,DIRECT").
		WithXrayTemplateJSON(`{"outbounds":[{"tag":"openai-egress","protocol":"freedom"}]}`).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:             entity.ClashAIPolicyModeSplit,
			GroupType:        entity.ClashAIGroupTypeFallback,
			ResidentialOnly:  true,
			DnsFollowAiGroup: true,
		})

	diag := diagnoseClashSubscription([]*model.Inbound{inbound}, client.SubID, "diagnostic.local", clashSvc, true)
	if diag.AIPolicy == nil {
		t.Fatal("expected AIPolicy diagnostics for clash format")
	}
	if !diag.AIPolicy.DNSDecoupled || !diag.AIPolicy.XrayTemplatePendingRestart || !diag.AIPolicy.ResidentialFallbackUsed {
		t.Fatalf("unexpected diagnostic flags: %#v", diag.AIPolicy)
	}
	if !slices.Contains(diag.AIPolicy.PlaceholderPlatformTags, "openai-egress") {
		t.Fatalf("expected openai-egress placeholder warning, got %v", diag.AIPolicy.PlaceholderPlatformTags)
	}
	if !slices.Contains(diag.AIPolicy.RuleConflicts, "DOMAIN-SUFFIX,claude.ai,DIRECT") {
		t.Fatalf("expected conflict detection for claude.ai, got %v", diag.AIPolicy.RuleConflicts)
	}
	joinedWarnings := strings.Join(diag.Warnings, "\n")
	for _, wantSub := range []string{"freedom placeholders", "fell back", "overlapping protected AI domains", "pending Xray restart"} {
		if !strings.Contains(joinedWarnings, wantSub) {
			t.Fatalf("warnings missing %q in:\n%s", wantSub, joinedWarnings)
		}
	}
}
