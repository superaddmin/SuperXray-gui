package sub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
)

func TestClashAIPolicyModesSplitAndUnified(t *testing.T) {
	proxies := []map[string]any{
		{"name": "res-us", "type": "socks5", "server": "node1.example.com", "port": 1080, "udp": true},
		{"name": "std-jp", "type": "vless", "server": "node2.example.com", "port": 443, "udp": true},
	}

	t.Run("split", func(t *testing.T) {
		svc := NewSubClashService(&SubService{}).
			WithFullTemplate(true).
			WithAIPolicy(ClashAIPolicyOptions{
				Mode:             entity.ClashAIPolicyModeSplit,
				GroupType:        entity.ClashAIGroupTypeSelect,
				DnsFollowAiGroup: true,
				BlockQuic:        true,
				RuleProviderBase: "https://cdn.example.com/mihomo/",
			})

		cfg := svc.buildClashConfig(proxies)
		groups := groupMapByName(t, cfg.ProxyGroups)

		for _, groupName := range []string{"CLAUDE", "OPENAI", "GEMINI", "ANTIGRAVITY", "AI-DNS"} {
			grp, ok := groups[groupName]
			if !ok {
				t.Fatalf("missing group %q in %v", groupName, cfg.ProxyGroups)
			}
			members := decodeGroupMembers(t, grp)
			if slices.Contains(members, "DIRECT") || slices.Contains(members, "PROXY") {
				t.Fatalf("group %q must never contain DIRECT or PROXY: %v", groupName, members)
			}
		}

		if !slices.Contains(cfg.Rules, "AND,((NETWORK,UDP),(DST-PORT,443),(DOMAIN-SUFFIX,anthropic.com)),REJECT") {
			t.Fatalf("missing QUIC UDP 443 block rule for anthropic.com: %v", cfg.Rules[:12])
		}
		if !slices.Contains(cfg.Rules, "DOMAIN-SUFFIX,chatgpt.com,OPENAI") || !slices.Contains(cfg.Rules, "DOMAIN-SUFFIX,chatgpt.com,REJECT") {
			t.Fatalf("missing paired OPENAI rule for chatgpt.com")
		}
		if !slices.Contains(cfg.Rules, "DOMAIN-SUFFIX,gemini.google.com,GEMINI") {
			t.Fatalf("missing GEMINI rule for gemini.google.com")
		}
		if !slices.Contains(cfg.Rules, "DOMAIN,daily-cloudcode-pa.googleapis.com,ANTIGRAVITY") {
			t.Fatalf("missing ANTIGRAVITY rule for daily-cloudcode-pa.googleapis.com")
		}

		// DNS decoupling checks
		if !slices.Contains(cfg.Rules, "IP-CIDR,1.1.1.1/32,AI-DNS,no-resolve") ||
			!slices.Contains(cfg.Rules, "IP-CIDR,1.0.0.1/32,AI-DNS,no-resolve") {
			t.Fatalf("DNS DoH endpoints must route via AI-DNS: %v", cfg.Rules)
		}
		nsPolicy, _ := cfg.DNS["nameserver-policy"].(map[string]any)
		for _, expectedPattern := range []string{"+.claude.ai", "+.openai.com", "+.gemini.google.com", "daily-cloudcode-pa.googleapis.com"} {
			rawResolvers, ok := nsPolicy[expectedPattern]
			if !ok {
				t.Fatalf("missing nameserver-policy pattern %q", expectedPattern)
			}
			resolversYAML, _ := yaml.Marshal(rawResolvers)
			if !strings.Contains(string(resolversYAML), "#AI-DNS") {
				t.Fatalf("nameserver-policy[%q] = %s, want #AI-DNS resolver tag", expectedPattern, resolversYAML)
			}
		}

		srProxy, _ := cfg.RuleProviders["sr-proxy"].(map[string]any)
		urlStr, _ := srProxy["url"].(string)
		if !strings.HasPrefix(urlStr, "https://cdn.example.com/mihomo/") {
			t.Fatalf("sr-proxy url = %q, want pinned base prefix", urlStr)
		}
	})

	t.Run("unified", func(t *testing.T) {
		svc := NewSubClashService(&SubService{}).
			WithFullTemplate(true).
			WithAIPolicy(ClashAIPolicyOptions{
				Mode:             entity.ClashAIPolicyModeUnified,
				GroupType:        entity.ClashAIGroupTypeSelect,
				DnsFollowAiGroup: false,
				ExtraRules:       "openai:DOMAIN-SUFFIX,custom-openai.example",
			})

		cfg := svc.buildClashConfig(proxies)
		groups := groupMapByName(t, cfg.ProxyGroups)
		if _, ok := groups["AI-STRICT"]; !ok {
			t.Fatalf("missing unified group AI-STRICT: %v", cfg.ProxyGroups)
		}
		for _, legacy := range []string{"CLAUDE", "OPENAI", "GEMINI", "ANTIGRAVITY"} {
			if _, exists := groups[legacy]; exists {
				t.Fatalf("unexpected split group %q in unified mode", legacy)
			}
		}
		if !slices.Contains(cfg.Rules, "DOMAIN-SUFFIX,custom-openai.example,AI-STRICT") {
			t.Fatalf("custom extra rule missing from AI-STRICT: %v", cfg.Rules)
		}
		// When DnsFollowAiGroup=false, nameserver-policy only keeps sr-private -> system.
		nsPolicy, _ := cfg.DNS["nameserver-policy"].(map[string]any)
		if len(nsPolicy) != 1 {
			t.Fatalf("expected only sr-private in nameserver-policy when dnsFollowAiGroup=false, got %v", nsPolicy)
		}
	})
}

func TestClashAIPolicyFallbackAutoDowngradeAndExtraRules(t *testing.T) {
	singleProxy := []map[string]any{
		{"name": "only-node", "type": "vless", "server": "one.example.com", "port": 443, "udp": true},
	}
	singleCfg := NewSubClashService(&SubService{}).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:      entity.ClashAIPolicyModeClaudeOnly,
			GroupType: entity.ClashAIGroupTypeFallback,
		}).
		buildClashConfig(singleProxy)
	singleGroups := groupMapByName(t, singleCfg.ProxyGroups)
	if got := singleGroups["CLAUDE"]["type"]; got != entity.ClashAIGroupTypeSelect {
		t.Fatalf("single-node fallback group type = %v, want select downgrade", got)
	}

	multiProxy := []map[string]any{
		{"name": "node-1", "type": "vless", "server": "one.example.com", "port": 443, "udp": true},
		{"name": "node-2", "type": "vless", "server": "two.example.com", "port": 443, "udp": true},
	}
	multiCfg := NewSubClashService(&SubService{}).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:            entity.ClashAIPolicyModeClaudeOnly,
			GroupType:       entity.ClashAIGroupTypeFallback,
			FallbackTestURL: "https://cp.cloudflare.com/generate_204",
			ExtraRules:      "claude:DOMAIN-SUFFIX,poe.com",
		}).
		buildClashConfig(multiProxy)
	multiGroups := groupMapByName(t, multiCfg.ProxyGroups)
	claudeGroup := multiGroups["CLAUDE"]
	if got := claudeGroup["type"]; got != entity.ClashAIGroupTypeFallback {
		t.Fatalf("multi-node group type = %v, want fallback", got)
	}
	if got := claudeGroup["url"]; got != "https://cp.cloudflare.com/generate_204" {
		t.Fatalf("fallback group url = %v", got)
	}
	if got := claudeGroup["interval"]; got != 300 {
		t.Fatalf("fallback group interval = %v, want 300", got)
	}
	if got := claudeGroup["timeout"]; got != 5000 {
		t.Fatalf("fallback group timeout = %v, want 5000", got)
	}
	if !slices.Contains(multiCfg.Rules, "DOMAIN-SUFFIX,poe.com,CLAUDE") {
		t.Fatalf("missing extra rule for claude: %v", multiCfg.Rules)
	}
}

func TestSUBControllerHotReloadConcurrency(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	client := matrixClient("hotreload@example")
	client.SubID = "hot-reload-sub"
	inbound := matrixInbound(model.VLESS, 13401, client)
	inbound.Listen = "node.example.com"
	inbound.Enable = true
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	settingSvc := &service.SettingService{}
	baseSettings := &entity.AllSetting{
		WebPort:                    2053,
		SubPort:                    2096,
		WebBasePath:                "/super/",
		SubPath:                    "/sub/",
		SubJsonPath:                "/json/",
		SubClashPath:               "/clash/",
		TimeLocation:               "Local",
		SubEnable:                  true,
		SubClashEnable:             true,
		SubClashFullTemplateEnable: true,
		SubClashAiPolicyMode:       entity.ClashAIPolicyModeClaudeOnly,
		SubClashAiGroupType:        entity.ClashAIGroupTypeSelect,
		SubClashDnsFollowAiGroup:   true,
	}
	if err := settingSvc.UpdateAllSetting(baseSettings); err != nil {
		t.Fatalf("init UpdateAllSetting: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", "/clash/", true, true, false, true, "-ieo", "12", "", "", "", "", "", "", "", "", true, "", false).
		WithSettingService(settingSvc)

	// Verify initial claude-only response
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/clash/hot-reload-sub/diagnose", nil)
	req1.Host = "node.example.com"
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("initial diagnose status = %d: %s", rec1.Code, rec1.Body.String())
	}
	var diag1 SubscriptionDiagnostic
	if err := json.Unmarshal(rec1.Body.Bytes(), &diag1); err != nil {
		t.Fatalf("decode diag1: %v", err)
	}
	if diag1.AIPolicy == nil || diag1.AIPolicy.Mode != entity.ClashAIPolicyModeClaudeOnly {
		t.Fatalf("initial aiPolicy = %#v, want claude-only", diag1.AIPolicy)
	}

	// Concurrent reads while bumping settings revision via UpdateAllSetting
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 8; j++ {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/clash/hot-reload-sub", nil)
				req.Host = "node.example.com"
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					errCh <- fmt.Errorf("worker %d req %d status=%d", worker, j, rec.Code)
					return
				}
			}
		}(i)
	}

	updated := *baseSettings
	updated.SubClashAiPolicyMode = entity.ClashAIPolicyModeSplit
	if err := settingSvc.UpdateAllSetting(&updated); err != nil {
		t.Fatalf("UpdateAllSetting split: %v", err)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// After settings update + revision bump, /clash/:subid and /diagnose must reflect split immediately without restart.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/clash/hot-reload-sub/diagnose", nil)
	req2.Host = "node.example.com"
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("reloaded diagnose status = %d", rec2.Code)
	}
	var diag2 SubscriptionDiagnostic
	if err := json.Unmarshal(rec2.Body.Bytes(), &diag2); err != nil {
		t.Fatalf("decode diag2: %v", err)
	}
	if diag2.AIPolicy == nil || diag2.AIPolicy.Mode != entity.ClashAIPolicyModeSplit {
		t.Fatalf("reloaded aiPolicy = %#v, want split without restart", diag2.AIPolicy)
	}
}

func TestClashClaudeDedicatedDomainsAndExtraRulesDeduplication(t *testing.T) {
	proxies := []map[string]any{
		{"name": "res-us", "type": "socks5", "server": "node1.example.com", "port": 1080, "udp": true},
	}

	svc := NewSubClashService(&SubService{}).
		WithFullTemplate(true).
		WithAIPolicy(ClashAIPolicyOptions{
			Mode:             entity.ClashAIPolicyModeSplit,
			GroupType:        entity.ClashAIGroupTypeSelect,
			BlockQuic:        true,
			DnsFollowAiGroup: true,
			// Simulate upgrading an already-configured panel that still stores these 6 rules in ExtraRules.
			ExtraRules: strings.Join([]string{
				"claude:DOMAIN-SUFFIX,clau.de",
				"claude:DOMAIN-SUFFIX,claudemcpclient.com",
				"claude:DOMAIN-SUFFIX,claudemcpcontent.com",
				"claude:DOMAIN,anthropic.auth0.com",
				"claude:DOMAIN,anthropic.com.cdn.cloudflare.net",
				"claude:DOMAIN,servd-anthropic-website.b-cdn.net",
			}, "\n"),
		})

	cfg := svc.buildClashConfig(proxies)

	dedicated := []struct {
		ruleType string
		domain   string
		dnsKey   string
	}{
		{"DOMAIN-SUFFIX", "clau.de", "+.clau.de"},
		{"DOMAIN-SUFFIX", "claudemcpclient.com", "+.claudemcpclient.com"},
		{"DOMAIN-SUFFIX", "claudemcpcontent.com", "+.claudemcpcontent.com"},
		{"DOMAIN", "anthropic.auth0.com", "anthropic.auth0.com"},
		{"DOMAIN", "anthropic.com.cdn.cloudflare.net", "anthropic.com.cdn.cloudflare.net"},
		{"DOMAIN", "servd-anthropic-website.b-cdn.net", "servd-anthropic-website.b-cdn.net"},
	}

	nsPolicy, _ := cfg.DNS["nameserver-policy"].(map[string]any)
	for _, item := range dedicated {
		routeRule := item.ruleType + "," + item.domain + ",CLAUDE"
		quicRule := fmt.Sprintf("AND,((NETWORK,UDP),(DST-PORT,443),(%s,%s)),REJECT", item.ruleType, item.domain)

		routeCount := 0
		for _, r := range cfg.Rules {
			if r == routeRule {
				routeCount++
			}
		}
		if routeCount != 1 {
			t.Fatalf("rule %q count = %d, want 1 (must deduplicate ExtraRules overlap)", routeRule, routeCount)
		}
		if !slices.Contains(cfg.Rules, quicRule) {
			t.Fatalf("missing QUIC reject rule %q", quicRule)
		}
		if rawResolvers, ok := nsPolicy[item.dnsKey]; !ok {
			t.Fatalf("missing nameserver-policy key %q", item.dnsKey)
		} else {
			encoded, _ := yaml.Marshal(rawResolvers)
			if !strings.Contains(string(encoded), "#AI-DNS") {
				t.Fatalf("nameserver-policy[%q] = %s, want #AI-DNS", item.dnsKey, encoded)
			}
		}
	}
}

func groupMapByName(t *testing.T, proxyGroups []map[string]any) map[string]map[string]any {
	t.Helper()
	out := make(map[string]map[string]any, len(proxyGroups))
	for _, g := range proxyGroups {
		name, _ := g["name"].(string)
		out[name] = g
	}
	return out
}

func decodeGroupMembers(t *testing.T, group map[string]any) []string {
	t.Helper()
	raw, err := yaml.Marshal(group["proxies"])
	if err != nil {
		t.Fatalf("marshal group proxies: %v", err)
	}
	var members []string
	if err := yaml.Unmarshal(raw, &members); err != nil {
		t.Fatalf("unmarshal group proxies: %v", err)
	}
	return members
}
