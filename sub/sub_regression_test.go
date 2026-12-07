package sub

import (
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestParseSafeRequestHostHandlesIPv6(t *testing.T) {
	host, withPort, ok := parseSafeRequestHost("[2001:db8::1]:2096")
	if !ok || host != "2001:db8::1" || withPort != "[2001:db8::1]:2096" {
		t.Fatalf("bracketed IPv6 with port = (%q, %q, %v)", host, withPort, ok)
	}

	host, withPort, ok = parseSafeRequestHost("[2001:db8::1]")
	if !ok || host != "2001:db8::1" || withPort != "[2001:db8::1]" {
		t.Fatalf("bracketed IPv6 without port = (%q, %q, %v)", host, withPort, ok)
	}

	if _, _, ok := parseSafeRequestHost("[not-an-ip]"); ok {
		t.Fatal("expected invalid bracketed host to be rejected")
	}
}

func TestGenRemarkNegativeExpiryAndUTF8Separator(t *testing.T) {
	s := &SubService{
		showInfo:    true,
		remarkModel: "·ieo",
	}
	inbound := &model.Inbound{
		Remark: "hk",
		ClientStats: []xray.ClientTraffic{{
			Email:      "user",
			Enable:     true,
			ExpiryTime: -(86400 + 3600) * 1000,
		}},
	}
	got := s.genRemark(inbound, "user", "")
	if !strings.HasPrefix(got, "hk·user·") || !strings.Contains(got, "1D,1H⏳") {
		t.Fatalf("genRemark negative expiry = %q", got)
	}

	inboundMinutes := &model.Inbound{
		Remark: "hk",
		ClientStats: []xray.ClientTraffic{{
			Email:      "user",
			Enable:     true,
			ExpiryTime: -1800 * 1000,
		}},
	}
	gotMin := s.genRemark(inboundMinutes, "user", "")
	if !strings.Contains(gotMin, "30M⏳") || strings.Contains(gotMin, "-30M") {
		t.Fatalf("genRemark negative minutes = %q", gotMin)
	}
}

func TestResolveTargetAddressPrefersExplicitListen(t *testing.T) {
	if got := resolveTargetAddress("203.0.113.10", "proxy.example"); got != "203.0.113.10" {
		t.Fatalf("explicit listen = %q, want 203.0.113.10", got)
	}
	for _, wildcard := range []string{"", "0.0.0.0", "::", "::0"} {
		if got := resolveTargetAddress(wildcard, "[2001:db8::1]"); got != "2001:db8::1" {
			t.Fatalf("wildcard %q resolved to %q", wildcard, got)
		}
	}
}

func TestClashBuildConfigDeduplicatesAndSkipsPlainFlow(t *testing.T) {
	s := &SubClashService{SubService: &SubService{remarkModel: "-ieo"}}
	inbound := &model.Inbound{
		Protocol:       model.VLESS,
		Listen:         "2001:db8::1",
		Port:           443,
		Remark:         "PROXY",
		Settings:       `{"clients":[{"id":"11111111-1111-1111-1111-111111111111","email":"u1","flow":"xtls-rprx-vision","enable":true}]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	proxies := s.getProxies(inbound, model.Client{
		ID:     "11111111-1111-1111-1111-111111111111",
		Email:  "u1",
		Flow:   "xtls-rprx-vision",
		Enable: true,
	}, "fallback.example")
	if len(proxies) != 1 {
		t.Fatalf("proxies count = %d, want 1", len(proxies))
	}
	if _, hasFlow := proxies[0]["flow"]; hasFlow {
		t.Fatal("plain TCP VLESS proxy must not emit flow")
	}
	if proxies[0]["server"] != "2001:db8::1" {
		t.Fatalf("server = %v, want 2001:db8::1", proxies[0]["server"])
	}

	cfg := s.buildClashConfig([]map[string]any{
		{"name": "PROXY", "server": "a"},
		{"name": "node", "server": "b"},
		{"name": "node", "server": "c"},
	})
	names := []string{
		cfg.Proxies[0]["name"].(string),
		cfg.Proxies[1]["name"].(string),
		cfg.Proxies[2]["name"].(string),
	}
	if names[0] == "PROXY" || names[1] == names[2] {
		t.Fatalf("unexpected proxy names after deduplication: %#v", names)
	}
}
