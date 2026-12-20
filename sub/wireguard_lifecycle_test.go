package sub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

// TestRealXrayWireGuardLifecycle connects an independent client to a panel-managed
// server. All listeners and the only permitted destination are on loopback.
func TestRealXrayWireGuardLifecycle(t *testing.T) {
	exerciseWireGuardLifecycle(t, nil)
}

type wireGuardClientCheck func(t *testing.T, native, clash []byte, port, echo int)

func exerciseWireGuardLifecycle(t *testing.T, checkClients wireGuardClientCheck) {
	t.Helper()
	binary := os.Getenv("SUPERXRAY_TEST_XRAY_BINARY")
	if binary == "" {
		t.Skip("set SUPERXRAY_TEST_XRAY_BINARY to run isolated real-core integration")
	}
	var duration time.Duration
	if raw := os.Getenv("SUPERXRAY_TEST_WG_DURATION"); raw != "" {
		var err error
		if duration, err = time.ParseDuration(raw); err != nil || duration <= 0 {
			t.Fatal("SUPERXRAY_TEST_WG_DURATION must be a positive duration")
		}
	}
	setupSubscriptionDiagnosticDB(t)
	t.Setenv("XUI_BIN_FOLDER", t.TempDir())
	t.Setenv("XUI_LOG_FOLDER", t.TempDir())
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xray.GetBinaryPath(), data, 0700); err != nil {
		t.Fatal(err)
	}
	const host = "127.0.0.1"
	type object = map[string]any
	encode := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	echo := wireGuardEchoServer(t)
	ports := wireGuardTestPorts(t, 3)
	apiPort, wgPort, localPort := ports[0], ports[1], ports[2]
	tag := fmt.Sprintf("inbound-%s:%d", host, wgPort)
	template := encode(object{
		"log":      object{"loglevel": "error", "access": "none"},
		"api":      object{"tag": "api", "services": []string{"HandlerService", "StatsService"}},
		"stats":    object{},
		"inbounds": []object{{"listen": host, "port": apiPort, "protocol": "tunnel", "tag": "api", "settings": object{"address": host}}},
		"outbounds": []object{
			{"protocol": "blackhole", "tag": "blocked"},
			{"protocol": "freedom", "tag": "echo", "settings": object{
				"redirect":   fmt.Sprintf("%s:%d", host, echo),
				"finalRules": []object{{"action": "allow", "ip": []string{host}, "port": echo}, {"action": "block"}},
			}},
		},
		"routing": object{"rules": []object{
			{"inboundTag": []string{"api"}, "outboundTag": "api"},
			{"inboundTag": []string{tag}, "outboundTag": "echo"},
		}},
	})
	settings := database.NewRepositories(database.GetDB()).Settings
	for key, value := range map[string]string{
		"xrayTemplateConfig": template, "subEnable": "true", "subListen": host, "subPort": "0",
		"subJsonEnable": "true", "subClashEnable": "true", "subEncrypt": "false",
	} {
		if err := settings.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	subscriptions := NewServer()
	if err := subscriptions.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = subscriptions.Stop() })
	core := &service.XrayService{}
	if err := core.RestartXray(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if core.IsXrayRunning() {
			if err := core.StopXray(); err != nil {
				t.Error(err)
			}
		}
	})
	svc := &service.InboundService{}
	secret, serverKey := wireGuardTestKeys(t)
	// Give each implementation its own tunnel identity. Reusing one private
	// key for several clients makes the server learn competing endpoints.
	var peers []object
	for i, name := range []string{"xray", "native", "mihomo"} {
		private, public := wireGuardTestKeys(t)
		peers = append(peers, object{
			"allowedIPs": []string{fmt.Sprintf("10.66.66.%d/32", i+2)},
			"privateKey": private, "publicKey": public, "enable": true,
			"subId": "lifecycle+" + name, "email": name + "@example.invalid",
		})
	}
	peer := peers[0]
	server := object{"secretKey": secret, "pubKey": serverKey, "noKernelTun": true,
		"address": []string{"10.66.66.1/24"}, "peers": peers}
	in, pending, err := svc.AddInbound(&model.Inbound{
		Enable: true, UserId: 1, Protocol: model.WireGuard, Listen: host, Port: wgPort, Tag: tag,
		Settings: encode(server), StreamSettings: "{}", Sniffing: "{}",
	})
	if err != nil || pending {
		t.Fatalf("hot add: pending=%t err=%v", pending, err)
	}
	update := func(wantPending bool) {
		t.Helper()
		in.Settings = encode(server)
		in, pending, err = svc.UpdateInbound(in)
		if err != nil || pending != wantPending {
			t.Fatalf("update: pending=%t err=%v", pending, err)
		}
		if pending {
			core.SetToNeedRestart()
		}
	}
	client := &http.Client{Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	fetch := func(format string, index int, available bool) []byte {
		t.Helper()
		response, err := client.Get("http://" + subscriptions.listener.Addr().String() + "/" + format + "/" + peers[index]["subId"].(string))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		expected := http.StatusOK
		if !available {
			expected = http.StatusBadRequest
		}
		if err != nil || response.StatusCode != expected || len(body) == 0 {
			t.Fatalf("%s subscription available=%t: HTTP %d, err=%v", format, available, response.StatusCode, err)
		}
		return body
	}
	checkProfiles := func() {
		t.Helper()
		native, clash := fetch("sub", 1, true), fetch("clash", 2, true)
		if !bytes.Contains(native, []byte(peers[1]["privateKey"].(string))) ||
			!bytes.Contains(clash, []byte(peers[2]["privateKey"].(string))) {
			t.Fatal("native or Clash subscription missing current client key")
		}
		if checkClients != nil {
			checkClients(t, native, clash, localPort, echo)
		}
	}
	startClient := func() func() {
		t.Helper()
		var profile struct {
			Outbounds []Outbound `json:"outbounds"`
		}
		if err := json.Unmarshal(fetch("json", 0, true), &profile); err != nil || len(profile.Outbounds) == 0 ||
			profile.Outbounds[0].Protocol != "wireguard" || profile.Outbounds[0].Settings["secretKey"] != peer["privateKey"] {
			t.Fatal("incorrect HTTP subscription outbound")
		}
		cfg := encode(object{
			"inbounds": []object{{"listen": host, "port": localPort, "protocol": "tunnel",
				"settings": object{"address": "10.66.66.1", "port": echo, "network": "tcp,udp"}}},
			"outbounds": profile.Outbounds[:1],
		})
		ctx, cancel := context.WithCancel(t.Context())
		cmd := exec.CommandContext(ctx, binary, "run", "-format", "json", "-config", "stdin:")
		cmd.Stdin = bytes.NewBufferString(cfg)
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatal(err)
		}
		stop := func() {
			cancel()
			if cmd.ProcessState == nil {
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		return stop
	}
	roundTrip := func() {
		t.Helper()
		addr := fmt.Sprintf("%s:%d", host, localPort)
		checkWireGuardEcho(t, "tcp", addr)
		checkWireGuardEcho(t, "udp", addr)
	}
	stop := startClient()
	roundTrip()
	stop()
	t.Log("initial subscription TCP/UDP passed")
	checkProfiles()
	for _, item := range peers {
		item["enable"] = false
	}
	update(false)
	fetch("json", 0, false)
	in.ExpiryTime = time.Now().Add(-time.Second).UnixMilli()
	update(false)
	if err, restart := svc.AddTraffic(nil, nil); err != nil || restart {
		t.Fatalf("expiry of absent listener: restart=%t err=%v", restart, err)
	}
	in, err = svc.GetInbound(in.Id)
	if err != nil || in.Enable {
		t.Fatalf("expiry did not disable inbound: %v", err)
	}
	in.ExpiryTime = 0
	in.Enable = true
	for _, item := range peers {
		item["enable"] = true
		item["privateKey"], item["publicKey"] = wireGuardTestKeys(t)
	}
	update(false)
	stop = startClient()
	roundTrip()
	stop()
	t.Log("expiry, reactivation and rotated subscription TCP/UDP passed")
	checkProfiles()
	if err := core.StopXray(); err != nil {
		t.Fatal(err)
	}
	peer["keepAlive"] = 15
	update(true)
	if err := core.RestartXrayIfNeeded(); err != nil || core.IsXrayRunning() || !service.IsXrayTemplateRestartPending() {
		t.Fatalf("scheduled check ignored manual stop: %v", err)
	}
	if err := core.RestartXray(true); err != nil || service.IsXrayTemplateRestartPending() {
		t.Fatalf("manual recovery left a pending request: %v", err)
	}
	checkProfiles()
	stop = startClient()
	started := time.Now()
	var samples int
	for {
		if err := core.RestartXrayIfNeeded(); err != nil || !core.IsXrayRunning() || service.IsXrayTemplateRestartPending() {
			t.Fatalf("unexpected recovery state: %v", err)
		}
		roundTrip()
		samples++
		elapsed := time.Since(started)
		if samples == 1 || samples%30 == 0 || elapsed >= duration {
			t.Logf("after recovery: elapsed=%v TCP/UDP pairs=%d", elapsed.Round(time.Millisecond), samples)
		}
		if elapsed >= duration {
			break
		}
		time.Sleep(min(2*time.Second, duration-elapsed))
	}
	stop()
	// An active listener missing from the real core is a divergence, unlike
	// the deliberate absence of a listener for a disabled peer.
	api := &xray.XrayAPI{}
	if err := api.Init(apiPort); err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	if err := api.DelInbound(tag); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", in.Id).
		Update("expiry_time", time.Now().Add(-time.Second).UnixMilli()).Error; err != nil {
		t.Fatal(err)
	}
	if err, restart := svc.AddTraffic(nil, nil); err != nil || !restart {
		t.Fatalf("real listener deletion failure lost recovery request: restart=%t err=%v", restart, err)
	}
}
