package sub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/goccy/go-yaml"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
)

func TestDiagnoseSubscriptionInboundsReportsOutputAndSkippedNodes(t *testing.T) {
	client := matrixClient("diagnose-vless@example")
	inbounds := []*model.Inbound{
		matrixInbound(model.VLESS, 13001, client),
		matrixProxyAccountInbound(model.HTTP, 13002, map[string]any{
			"user":  "diagnose-http",
			"pass":  "diagnose-pass",
			"subId": client.SubID,
		}),
		matrixInbound(model.Tunnel, 13003, client),
	}

	renderer := NewSubService(false, "-ieo").withRequestContext("diagnostic.local", "gregorian")
	counts := countProtocolNodes(inbounds, func(inbound *model.Inbound) int {
		return renderer.linkNodeCount(inbound, client.SubID)
	})
	diagnostic := diagnoseSubscriptionInbounds(inbounds, client.SubID, subscriptionFormatURI, counts)

	if diagnostic.TotalInbounds != 3 {
		t.Fatalf("total inbounds = %d, want 3", diagnostic.TotalInbounds)
	}
	if diagnostic.OutputNodes != 2 {
		t.Fatalf("output nodes = %d, want 2", diagnostic.OutputNodes)
	}
	if diagnostic.UDPCapableNodes != 1 || diagnostic.UDPUnsupportedNodes != 1 {
		t.Fatalf("udp capable/unsupported = %d/%d, want 1/1", diagnostic.UDPCapableNodes, diagnostic.UDPUnsupportedNodes)
	}
	if diagnostic.SkippedNodes != 1 {
		t.Fatalf("skipped nodes = %d, want 1", diagnostic.SkippedNodes)
	}
	if len(diagnostic.SkipReasons) != 1 || diagnostic.SkipReasons[0].Protocol != string(model.Tunnel) {
		t.Fatalf("skip reasons = %#v, want one tunnel skip", diagnostic.SkipReasons)
	}
	if len(diagnostic.Warnings) == 0 || !strings.Contains(strings.Join(diagnostic.Warnings, " "), "UDP") {
		t.Fatalf("warnings should explain skipped and UDP-incapable nodes: %#v", diagnostic.Warnings)
	}
}

func TestSubscriptionNodeUDPCapability(t *testing.T) {
	mixedUDPDisabled := matrixProxyAccountInbound(model.Mixed, 13004, map[string]any{
		"user":  "mixed-udp-off",
		"pass":  "mixed-pass",
		"subId": "matrix-sub",
	})
	var mixedSettings map[string]any
	if err := json.Unmarshal([]byte(mixedUDPDisabled.Settings), &mixedSettings); err != nil {
		t.Fatalf("mixed settings invalid: %v", err)
	}
	mixedSettings["udp"] = false
	encoded, err := json.Marshal(mixedSettings)
	if err != nil {
		t.Fatalf("encode mixed settings: %v", err)
	}
	mixedUDPDisabled.Settings = string(encoded)

	cases := []struct {
		name    string
		inbound *model.Inbound
		want    bool
	}{
		{name: "vless", inbound: matrixInbound(model.VLESS, 13005, matrixClient("udp-vless@example")), want: true},
		{name: "wireguard", inbound: matrixInboundWithSettings(model.WireGuard, 13006, map[string]any{}, map[string]any{}), want: true},
		{name: "http account", inbound: matrixProxyAccountInbound(model.HTTP, 13007, map[string]any{"user": "http", "pass": "pass"}), want: false},
		{name: "mixed udp enabled", inbound: matrixProxyAccountInbound(model.Mixed, 13008, map[string]any{"user": "mixed", "pass": "pass"}), want: true},
		{name: "mixed udp disabled", inbound: mixedUDPDisabled, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := subscriptionNodeUDPCapable(tc.inbound); got != tc.want {
				t.Fatalf("subscriptionNodeUDPCapable(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestDiagnoseSubscriptionInboundsReportsEmptySubscription(t *testing.T) {
	diagnostic := diagnoseSubscriptionInbounds(nil, "missing-sub", subscriptionFormatURI, nil)

	if diagnostic.TotalInbounds != 0 || diagnostic.OutputNodes != 0 || diagnostic.SkippedNodes != 0 {
		t.Fatalf("empty diagnostic counts = %#v, want all zero", diagnostic)
	}
	if len(diagnostic.Warnings) != 1 {
		t.Fatalf("empty diagnostic warnings = %#v, want one readable warning", diagnostic.Warnings)
	}
}

func TestDiagnoseSubscriptionInboundsReportsSupportedFormatsAndProtocols(t *testing.T) {
	diagnostic := diagnoseSubscriptionInbounds(nil, "matrix-sub", subscriptionFormatClash, nil)

	wantFormats := []string{"uri", "json", "clash", "wireguard"}
	if strings.Join(diagnostic.SupportedFormats, ",") != strings.Join(wantFormats, ",") {
		t.Fatalf("supported formats = %#v, want %#v", diagnostic.SupportedFormats, wantFormats)
	}

	wantProtocols := []string{"vmess", "vless", "http", "trojan", "shadowsocks", "mixed", "hysteria", "hysteria2", "wireguard"}
	if strings.Join(diagnostic.SupportedProtocols, ",") != strings.Join(wantProtocols, ",") {
		t.Fatalf("supported protocols = %#v, want %#v", diagnostic.SupportedProtocols, wantProtocols)
	}
}

func TestSubscriptionDiagnoseEndpointReturnsJSON(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	client := matrixClient("diagnose-endpoint@example")
	inbound := matrixInbound(model.VLESS, 13003, client)
	inbound.Enable = true
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound failed: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", "/clash/", true, true, false, true, "-ieo", "12", "", "", "", "", "", "", "", "", true, "", false)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/sub/matrix-sub/diagnose?target=xray", nil)
	request.Host = "vpn.example"
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var diagnostic SubscriptionDiagnostic
	if err := json.Unmarshal(recorder.Body.Bytes(), &diagnostic); err != nil {
		t.Fatalf("diagnostic JSON invalid: %v", err)
	}
	if diagnostic.Format != string(subscriptionFormatJSON) || diagnostic.OutputNodes != 1 {
		t.Fatalf("diagnostic = %#v, want json format with one output", diagnostic)
	}
	if diagnostic.UDPCapableNodes != 1 || diagnostic.UDPUnsupportedNodes != 0 {
		t.Fatalf("diagnostic udp = %d/%d, want 1/0", diagnostic.UDPCapableNodes, diagnostic.UDPUnsupportedNodes)
	}
}

func TestDiagnosticCountsMatchRenderedSubscriptions(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	multiClient := matrixClient("multi@example")
	xhttpClient := matrixClient("xhttp@example")
	xhttpClient.SubID = "xhttp-only"
	multi := matrixInbound(model.VLESS, 13011, multiClient)
	multi.StreamSettings = `{"network":"tcp","security":"none","externalProxy":[{"dest":"one.example","port":443,"remark":"one"},{"dest":"two.example","port":443,"remark":"two"}]}`
	xhttp := matrixInbound(model.VLESS, 13012, xhttpClient)
	xhttp.StreamSettings = `{"network":"xhttp","security":"none","xhttpSettings":{}}`
	wireguard := wireguardInboundForTest(`[{"enable":true,"subId":"wg-only","privateKey":"` + wireguardTestPeerPrivate + `","publicKey":"` + wireguardTestPeerPublic + `","allowedIPs":["10.0.0.2/32"]}]`)
	for tag, inbound := range map[string]*model.Inbound{"multi": multi, "xhttp": xhttp, "wg": wireguard} {
		inbound.Enable = true
		inbound.Tag = tag
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", "/clash/", true, true, false, false, "-ieo", "12", "", "", "", "", "", "", "", "", false, "", false)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/sub/matrix-sub", 2}, {"/json/matrix-sub", 2}, {"/clash/matrix-sub", 2}, {"/clash/xhttp-only", 0}, {"/sub/wg-only", 1},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := get(tc.path)
			diagnosis := get(tc.path + "/diagnose")
			var diag SubscriptionDiagnostic
			if diagnosis.Code != http.StatusOK || json.Unmarshal(diagnosis.Body.Bytes(), &diag) != nil {
				t.Fatalf("invalid diagnostic response (status %d)", diagnosis.Code)
			}
			expectedSkip := 0
			actual := 0
			if tc.want == 0 {
				expectedSkip = 1
				if response.Code != http.StatusBadRequest || len(diag.SkipReasons) != 1 || diag.SkipReasons[0].Reason != "target format produced no nodes for this inbound" {
					t.Fatalf("empty render status=%d reasons=%v", response.Code, diag.SkipReasons)
				}
			} else {
				if response.Code != http.StatusOK {
					t.Fatalf("subscription render failed with HTTP %d", response.Code)
				}
				switch diag.Format {
				case "uri":
					actual = strings.Count(response.Body.String(), "vless://") + strings.Count(response.Body.String(), "[Interface]")
				case "json":
					var configs []json.RawMessage
					if err := json.Unmarshal(response.Body.Bytes(), &configs); err != nil {
						t.Fatal(err)
					}
					actual = len(configs)
				case "clash":
					var config ClashConfig
					if err := yaml.Unmarshal(response.Body.Bytes(), &config); err != nil {
						t.Fatal(err)
					}
					actual = len(config.Proxies)
				}
			}
			if actual != tc.want || diag.NodeCountBasis != "generated" || diag.OutputNodes != actual || diag.UDPCapableNodes != actual ||
				diag.UDPUnsupportedNodes != 0 || diag.TotalInbounds != 1 || diag.SkippedNodes != expectedSkip {
				t.Fatalf("rendered=%d expected=%d diagnostic=%+v", actual, tc.want, diag)
			}
		})
	}
}

func TestDiagnosticRequiresDeliverySettingsForNonemptySubscriptions(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	client := matrixClient("settings@example")
	inbound := matrixInbound(model.VLESS, 13013, client)
	inbound.Enable = true
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.NewRepositories(database.GetDB()).Settings.Save("subEnableRouting", "invalid"); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", "/clash/", true, true, false, false, "-ieo", "12", "", "", "", "", "", "", "", "", false, "", false).
		WithSettingService(&service.SettingService{})
	for _, prefix := range []string{"/sub/", "/json/"} {
		for _, suffix := range []string{"", "/diagnose"} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, prefix+client.SubID+suffix, nil))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s...%s: status %d, want 503", prefix, suffix, rec.Code)
			}
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, prefix+"no-such-subscription/diagnose", nil))
		var diag SubscriptionDiagnostic
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &diag) != nil || diag.OutputNodes != 0 || len(diag.Warnings) == 0 {
			t.Fatalf("%s.../diagnose: expected an empty diagnostic with a reason", prefix)
		}
	}
}

func setupSubscriptionDiagnosticDB(t *testing.T) {
	t.Helper()
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	if err := database.InitDB(filepath.Join(dbDir, "SuperXray.db")); err != nil {
		t.Fatalf("database.InitDB failed: %v", err)
	}
	t.Cleanup(func() {
		if err := database.CloseDB(); err != nil {
			t.Logf("database.CloseDB warning: %v", err)
		}
	})
}
