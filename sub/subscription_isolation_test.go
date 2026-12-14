package sub

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestBuildLinksPreservesSelectedClientWithAmbiguousEmail(t *testing.T) {
	svc := &SubService{address: "test.example", remarkModel: "-ieo"}
	for _, email := range []string{"", "shared@example.test"} {
		first, second := matrixClient(email), matrixClient(email)
		first.ID, first.SubID = "other-client", "other-sub"
		inbound := matrixInboundWithSettings(model.VLESS, 443, map[string]any{
			"clients": []model.Client{first, second},
		}, matrixTCPStream())
		links, _, _ := svc.buildLinks([]*model.Inbound{inbound}, second.SubID)
		if len(links) != 1 || !strings.HasPrefix(links[0], "vless://"+second.ID+"@") || strings.Contains(links[0], first.ID) {
			t.Fatal("link contained credentials from a different subscription")
		}
	}
}

func TestSubscriptionClientStatsRequireUniqueEmail(t *testing.T) {
	svc := &SubService{address: "test.example", remarkModel: "-i", showInfo: true}
	for _, tc := range []struct {
		email, otherEmail string
		visible           bool
	}{
		{"shared", "shared", false},
		{"", "unique", false},
		{"unique", "different", true},
	} {
		selected, other := matrixClient(tc.email), matrixClient(tc.otherEmail)
		other.ID, other.SubID, other.Enable = "other-client", "other-sub", false
		inbound := matrixInboundWithSettings(model.VLESS, 443, map[string]any{
			"clients": []model.Client{other, selected}, "decryption": "none", "encryption": "none",
		}, matrixTCPStream())
		stat := xray.ClientTraffic{Email: tc.email, Enable: true, Up: 1, Down: 2, Total: 100, ExpiryTime: 1000, LastOnline: 123}
		inbound.ClientStats = []xray.ClientTraffic{stat}
		inbounds := []*model.Inbound{inbound}
		links, online, plain := svc.buildLinks(inbounds, selected.SubID)
		configs, jsonTraffic := NewSubJsonService("", "", "", "", svc).buildJSONConfigs(inbounds, selected.SubID, svc.address)
		entries, clash := NewSubClashService(svc).buildClashEntries(inbounds, selected.SubID, svc.address)
		if len(links) != 1 || len(configs) != 1 || len(entries) != 1 {
			t.Fatal("filtering statistics removed a subscription node")
		}
		link, err := url.Parse(links[0])
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct{ Remarks string }
		if err := json.Unmarshal(configs[0], &cfg); err != nil {
			t.Fatal(err)
		}
		want := xray.ClientTraffic{}
		wantRemark := inbound.Remark
		if tc.visible {
			want = stat
			wantRemark = svc.genRemark(inbound, tc.email, "")
		}
		if len(inbound.ClientStats) != 1 || inbound.ClientStats[0] != stat || online != want.LastOnline {
			t.Errorf("wrong last online or changed source statistics for %q", tc.email)
		}
		for _, got := range []xray.ClientTraffic{plain, jsonTraffic, clash} {
			if got.Up != want.Up || got.Down != want.Down || got.Total != want.Total || got.ExpiryTime != want.ExpiryTime {
				t.Errorf("incorrect traffic for %q", tc.email)
			}
		}
		if link.Fragment != wantRemark || cfg.Remarks != wantRemark || entries[0].Proxy["name"] != wantRemark {
			t.Errorf("incorrect subscription remarks for %q", tc.email)
		}
	}
}

func TestSubscriptionOnlyProjectsActiveClientSecurity(t *testing.T) {
	svc := NewSubJsonService("", "", "null", "", &SubService{remarkModel: "-ieo"})
	client := matrixClient("test@example.test")
	client.Flow = "xtls-rprx-vision"
	for _, security := range []string{"none", "tls", "reality"} {
		inbound := matrixInboundWithSettings(model.VLESS, 443, map[string]any{"clients": []model.Client{client}}, map[string]any{
			"network": "tcp", "security": security,
			"tlsSettings":     map[string]any{"certificates": "private-marker", "serverName": "tls.example"},
			"realitySettings": map[string]any{"privateKey": "private-marker", "settings": map[string]any{"publicKey": "client-public"}},
			"RealitySettings": map[string]any{"privateKey": "private-marker"},
		})
		configs := svc.getConfig(inbound, client, "test.example")
		if len(configs) != 1 || !json.Valid(configs[0]) {
			t.Fatalf("invalid %s config", security)
		}
		output := string(configs[0])
		if strings.Contains(output, "private-marker") || strings.Contains(output, "tls.example") != (security == "tls") || strings.Contains(output, "client-public") != (security == "reality") || svc.mux != "" {
			t.Fatalf("incorrect %s security projection or invalid mux", security)
		}
	}
}

func TestSubscriptionRouterRejectsStoredRouteConflicts(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	settings := database.NewRepositories(database.GetDB()).Settings
	for key, value := range map[string]string{"subEnable": "true", "subJsonEnable": "true", "subPath": "/demo/", "subJsonPath": "demo//"} {
		if err := settings.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewServer().initRouter(); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected conflicting route error, got %v", err)
	}
}

func TestSubscriptionProxyAccountAliasesAgreeWithQuery(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	for i, alias := range []string{"subId", "subID", "sub_id"} {
		inbound := matrixInboundWithSettings(model.HTTP, 8000+i, map[string]any{alias: alias, "accounts": []map[string]any{{"user": "fixture", "pass": "fixture"}}}, matrixTCPStream())
		inbound.Tag, inbound.Enable = alias, true
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatal(err)
		}
		matches, err := (&SubService{}).getInboundsBySubId(alias)
		if err != nil || len(matches) != 1 {
			t.Fatalf("%s query failed: %d %v", alias, len(matches), err)
		}
		accounts, err := proxyAccountsBySubID(matches[0], alias)
		if err != nil || len(accounts) != 1 || accounts[0].SubID != alias {
			t.Fatalf("%s extraction failed: %d %v", alias, len(accounts), err)
		}
	}
}

func TestSubscriptionProxyAccountAliasesIgnoreWhitespace(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	inbound := matrixInboundWithSettings(model.HTTP, 8000, map[string]any{
		"subId": "\t ", "subID": " top\n", "sub_id": "unused",
		"accounts": []map[string]any{
			{"user": "default"},
			{"user": "custom", "subId": "", "subID": "\n", "sub_id": "\u3000account\t"},
		},
	}, matrixTCPStream())
	inbound.Tag, inbound.Enable = "aliases", true
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"top": "default", "account": "custom", "unused": ""} {
		matches, err := (&SubService{}).getInboundsBySubId(id)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(matches) == 0 {
			continue
		}
		if len(matches) != 1 || want == "" {
			t.Fatalf("incorrect alias priority for %q", id)
		}
		accounts, err := proxyAccountsBySubID(matches[0], id)
		if err != nil || len(accounts) != 1 || accounts[0].User != want {
			t.Fatalf("incorrect account selection for %q", id)
		}
	}
}
