package service

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

func wireGuardValidationPair(t *testing.T, seed byte) (string, string) {
	t.Helper()
	private, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(private.Bytes()), base64.RawURLEncoding.EncodeToString(private.PublicKey().Bytes())
}

func wireGuardValidationFixture(t *testing.T) (map[string]any, map[string]any, map[string]any) {
	t.Helper()
	secret, public := wireGuardValidationPair(t, 1)
	privateA, publicA := wireGuardValidationPair(t, 2)
	_, publicB := wireGuardValidationPair(t, 3)
	a := map[string]any{
		"privateKey": privateA, "publicKey": publicA, "subId": "test", "email": "client",
		"allowedIPs": []string{"10.66.66.2", "fd42::2"}, "keepAlive": 65535,
		"preSharedKey": hex.EncodeToString(bytes.Repeat([]byte{4}, 32)), "vendor": 9007199254740993,
	}
	b := map[string]any{"publicKey": publicB, "allowedIPs": []string{"10.66.66.3/32"}, "enable": false}
	return map[string]any{
		"address": []string{"10.66.66.1/24", "fd42::1/64"}, "peers": []any{a, b},
		"secretKey": secret, "pubKey": public, "vendor": 9007199254740993,
	}, a, b
}

func wireGuardValidationJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWireGuardValidationNormalizesAndPreservesExtensions(t *testing.T) {
	settings, _, _ := wireGuardValidationFixture(t)
	settings["clients"] = []any{}
	in := inboundForProtocolValidation(model.WireGuard, wireGuardValidationJSON(t, settings), "{}")
	if err := validateInboundProtocolConfig(in); err != nil {
		t.Fatal(err)
	}
	var normalized map[string]any
	if err := decodeInboundJSON(in.Settings, &normalized); err != nil {
		t.Fatal(err)
	}
	peers := normalized["peers"].([]any)
	a, b := peers[0].(map[string]any), peers[1].(map[string]any)
	for _, key := range []any{normalized["secretKey"], normalized["pubKey"], a["privateKey"], a["publicKey"], a["preSharedKey"], b["publicKey"]} {
		if raw, err := base64.StdEncoding.DecodeString(key.(string)); err != nil || len(raw) != 32 {
			t.Fatal("expected standard padded WireGuard keys")
		}
	}
	if normalized["vendor"] != json.Number("9007199254740993") || a["vendor"] != normalized["vendor"] {
		t.Fatal("unknown fields lost precision")
	}
	if got := fmt.Sprint(a["allowedIPs"]); got != "[10.66.66.2/32 fd42::2/128]" {
		t.Fatalf("unexpected host addresses %s", got)
	}
	if normalized["clients"] != nil || b["privateKey"] != nil || b["subId"] != nil || b["enable"] != false {
		t.Fatal("public-only peer or client metadata changed")
	}
	if again, err := validateWireGuardSettings(in.Settings); err != nil || again != in.Settings {
		t.Fatalf("normalization is not idempotent: %v", err)
	}
}

func TestWireGuardValidationRejectsInvalidSettings(t *testing.T) {
	zero := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name, group, field string
		value              any
		want               string
	}{
		{"mixed clients", "server", "clients", []any{map[string]any{}}, "clients"},
		{"client alias", "server", "Clients", []any{map[string]any{}}, "clients"},
		{"conflicting enabled fields", "b", "Enable", true, "enable"},
		{"case variant subId", "b", "SubId", "test", "subId"},
		{"empty peers", "server", "peers", []any{}, "peer"},
		{"invalid peer object", "server", "peers", []any{nil}, "peers[0]"},
		{"missing secret", "server", "secretKey", "", "secretKey"},
		{"zero secret", "server", "secretKey", zero, "secretKey"},
		{"zero pubkey", "server", "pubKey", zero, "pubKey"},
		{"invalid key", "server", "pubKey", "invalid-secret-value", "pubKey"},
		{"unpaired server keys", "server", "secretKey", strings.Repeat("08", 32), "does not match"},
		{"unpaired peer keys", "a", "privateKey", strings.Repeat("08", 32), "does not match"},
		{"private key required", "a", "privateKey", "", "privateKey"},
		{"invalid psk", "b", "preSharedKey", zero, "preSharedKey"},
		{"invalid public key", "b", "publicKey", 123, "publicKey"},
		{"bad keepalive", "b", "keepAlive", 65536, "keepAlive"},
		{"fractional keepalive", "a", "keepAlive", 1.5, "keepAlive"},
		{"invalid flag", "b", "enable", 1, "enable"},
		{"email collision", "b", "email", " Client ", "email"},
		{"bad subId", "a", "subId", true, "subId"},
		{"multi segment", "a", "subId", "one/two", "subId"},
		{"escaped slash", "a", "subId", "one%2Ftwo", "subId"},
		{"backslash", "a", "subId", "one\\two", "subId"},
		{"dot segment", "a", "subId", "..", "subId"},
		{"query", "a", "subId", "part?query", "subId"},
		{"fragment", "a", "subId", "part#rest", "subId"},
		{"control", "a", "subId", "part\nrest", "subId"},
		{"string mtu", "server", "mtu", "1420", "mtu"},
		{"negative mtu", "server", "mtu", -1, "mtu"},
		{"fractional mtu", "server", "mtu", 1.5, "mtu"},
		{"null mtu", "server", "mtu", nil, "mtu"},
		{"overflow mtu", "server", "mtu", int64(1) << 31, "mtu"},
		{"string noKernelTun", "server", "noKernelTun", "true", "noKernelTun"},
		{"null noKernelTun", "server", "noKernelTun", nil, "noKernelTun"},
		{"empty pool", "server", "address", []string{}, "address"},
		{"too many pools", "server", "address", []string{"a", "b", "c", "d", "e"}, "address"},
		{"overlapping pools", "server", "address", []string{"10.66.66.1/24", "10.66.66.129/25"}, "overlaps"},
		{"reserved server", "server", "address", []string{"10.66.66.0/24"}, "address"},
		{"empty allowed", "b", "allowedIPs", []string{}, "allowedIPs"},
		{"invalid second entry", "a", "allowedIPs", []string{"10.66.66.2", "invalid-secret-value"}, "allowedIPs[1]"},
		{"first is network", "a", "allowedIPs", []string{"10.66.66.2/24"}, "allowedIPs[0]"},
		{"outside subnet", "a", "allowedIPs", []string{"10.66.67.2"}, "allowedIPs[0]"},
		{"network", "b", "allowedIPs", []string{"10.66.66.0"}, "allowedIPs[0]"},
		{"broadcast", "b", "allowedIPs", []string{"10.66.66.255"}, "allowedIPs[0]"},
		{"same as server", "a", "allowedIPs", []string{"10.66.66.1"}, "allowedIPs[0]"},
		{"extra server IP", "a", "allowedIPs", []string{"10.66.66.2", "10.66.66.1"}, "allowedIPs[1]"},
		{"extra multicast", "a", "allowedIPs", []string{"10.66.66.2", "ff02::1"}, "allowedIPs[1]"},
		{"disabled duplicate", "b", "allowedIPs", []string{"10.66.66.2/32"}, "overlaps"},
		{"IPv6 overlap", "b", "allowedIPs", []string{"10.66.66.3", "fd42::/64"}, "overlaps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings, a, b := wireGuardValidationFixture(t)
			groups := map[string]map[string]any{"server": settings, "a": a, "b": b}
			groups[tc.group][tc.field] = tc.value
			raw := wireGuardValidationJSON(t, settings)
			in := inboundForProtocolValidation(model.WireGuard, raw, "{}")
			err := validateInboundProtocolConfig(in)
			assertValidationErrorContains(t, err, tc.want)
			if in.Settings != raw || strings.Contains(err.Error(), "invalid-secret-value") {
				t.Fatal("invalid write changed input or exposed a field value")
			}
		})
	}
}

func TestWireGuardImplicitInterfaceHosts(t *testing.T) {
	settings, a, _ := wireGuardValidationFixture(t)
	delete(settings, "address")
	settings["mtu"], settings["noKernelTun"] = 0, true
	a["subId"] = "legacy+test@example.org"
	for _, host := range []string{"10.0.0.1/32", "fd59:7153:2388:b5fd::1/128"} {
		a["allowedIPs"] = []string{host}
		_, err := validateWireGuardSettings(wireGuardValidationJSON(t, settings))
		assertValidationErrorContains(t, err, "allowedIPs")
	}
	settings["address"] = []string{"192.168.0.1"}
	if _, err := validateWireGuardSettings(wireGuardValidationJSON(t, settings)); err != nil {
		t.Fatal(err)
	}
}

func TestWireGuardValidationLegacyAndDuplicateKeys(t *testing.T) {
	settings, a, b := wireGuardValidationFixture(t)
	delete(settings, "address")
	if normalized, err := validateWireGuardSettings(wireGuardValidationJSON(t, settings)); err != nil || strings.Contains(normalized, "address") {
		t.Fatalf("missing legacy subnet: %v", err)
	}
	for _, key := range []any{settings["pubKey"], a["publicKey"]} {
		raw, err := base64.RawURLEncoding.DecodeString(key.(string))
		if err != nil {
			t.Fatal(err)
		}
		b["publicKey"] = hex.EncodeToString(raw)
		_, err = validateWireGuardSettings(wireGuardValidationJSON(t, settings))
		assertValidationErrorContains(t, err, "duplicates")
	}
}

func TestWireGuardWriteAndImportAudit(t *testing.T) {
	setupInboundServiceTestDB(t)
	svc := &InboundService{}
	settings, _, _ := wireGuardValidationFixture(t)
	in := &model.Inbound{
		Protocol: model.WireGuard, Port: 51820, Tag: "inbound-51820", Enable: false,
		Settings: wireGuardValidationJSON(t, settings), StreamSettings: "{}", Sniffing: "{}",
	}
	invalid := *in
	invalid.Protocol = "WireGuard"
	invalid.Settings = `{"pubKey":"invalid-secret-value"}`
	if _, _, err := svc.AddInbound(&invalid); err == nil {
		t.Fatal("invalid creation was accepted")
	}
	if _, _, err := svc.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	original := in.Settings
	in.Protocol = "WireGuard"
	in.Settings = invalid.Settings
	if _, _, err := svc.UpdateInbound(in); err == nil {
		t.Fatal("invalid update was accepted")
	}
	stored, err := svc.GetInbound(in.Id)
	if err != nil || stored.Settings != original {
		t.Fatalf("failed update changed stored configuration: %v", err)
	}
	db := database.GetDB()
	legacy := &model.Inbound{Protocol: "WireGuard", Port: 51821, Tag: "imported", Settings: in.Settings}
	if err := db.Create(legacy).Error; err != nil {
		t.Fatal(err)
	}
	var warnings []string
	auditImportedWireGuard(db, func(format string, args ...any) {
		warnings = append(warnings, fmt.Sprintf(format, args...))
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "pubKey") || strings.Contains(warnings[0], "invalid-secret-value") {
		t.Fatal("expected exactly one redacted audit warning")
	}
	stored, err = svc.GetInbound(legacy.Id)
	if err != nil || stored.Settings != in.Settings {
		t.Fatalf("import audit changed legacy data: %v", err)
	}
}
