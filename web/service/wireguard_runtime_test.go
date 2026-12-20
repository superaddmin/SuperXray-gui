package service

import (
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

func TestExpirySkipsOnlyKnownAbsentWireGuardListeners(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol model.Protocol
		settings string
		pending  bool
	}{
		{"inactive", model.WireGuard, `{"peers":[{"enable":false}]}`, false},
		{"quota", model.WireGuard, `{"peers":[]}`, false},
		{"active", model.WireGuard, `{"peers":[{"enable":false},{}]}`, true},
		{"legacy", model.WireGuard, `{}`, true},
		{"ordinary", model.VLESS, `{"clients":[]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupInboundServiceTestDB(t) // process has no API port; a removal attempt requires reconciliation
			db := database.GetDB()
			in := &model.Inbound{Tag: "expiry", Enable: true, Protocol: tc.protocol, Settings: tc.settings, ExpiryTime: 1}
			if tc.name == "quota" {
				in.ExpiryTime, in.Total, in.Up = 0, 1, 1
			}
			if err := db.Create(in).Error; err != nil {
				t.Fatal(err)
			}
			pending, count, err := (&InboundService{}).disableInvalidInbounds(db)
			if err != nil || count != 1 || pending != tc.pending {
				t.Fatalf("disabled=%d pending=%t, want %t, err=%v", count, pending, tc.pending, err)
			}
		})
	}
}

func TestWireGuardListenerRemovalFollowsPeerProjection(t *testing.T) {
	for _, test := range []struct {
		settings string
		remove   bool
	}{
		{`{"peers":[{"enable":false}]}`, false},
		{`{"peers":[{"enable":false},{}]}`, true},
		{`{"peers":[{"Enable":false}]}`, true},
		{`{"peers":[]}`, false},
		{`{}`, true},
	} {
		in := &model.Inbound{Protocol: model.WireGuard, Enable: true, Settings: test.settings}
		projected, err := projectRuntimeInbound(in, nil)
		if err != nil || (projected != nil) != test.remove || shouldRemoveRuntimeInbound(in) != test.remove {
			t.Fatalf("projection and removal disagree for %s: %v", test.settings, err)
		}
		in.Enable = false
		if shouldRemoveRuntimeInbound(in) {
			t.Fatal("disabled inbound should not be removed twice")
		}
	}
}

func TestWireGuardPreflightProtectsStoredSettings(t *testing.T) {
	setupInboundServiceTestDB(t)
	t.Setenv("XUI_BIN_FOLDER", t.TempDir()) // no installed core
	settings, active, _ := wireGuardValidationFixture(t)
	svc := &InboundService{}
	in := &model.Inbound{Protocol: model.WireGuard, Port: 51820, Tag: "inbound-51820",
		Listen: "127.0.0.1", Enable: true, Settings: wireGuardValidationJSON(t, settings),
		StreamSettings: "{}", Sniffing: "{}"}
	if _, _, err := svc.AddInbound(in); err == nil || !strings.Contains(err.Error(), "preflight") {
		t.Fatalf("expected preflight to reject creation: %v", err)
	}
	in.Enable = false
	if _, _, err := svc.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	original := in.Settings
	if _, _, err := svc.SetInboundEnabled(in.Id, true, in.Revision); err == nil {
		t.Fatal("enabling a listener without a core should fail")
	}
	in.Enable = true
	active["keepAlive"] = 21
	in.Settings = wireGuardValidationJSON(t, settings)
	if _, _, err := svc.UpdateInbound(in); err == nil || !strings.Contains(err.Error(), "preflight") {
		t.Fatalf("expected preflight to reject edit: %v", err)
	}
	stored, err := svc.GetInbound(in.Id)
	if err != nil || stored.Enable || stored.Settings != original {
		t.Fatalf("rejected changes reached storage: %v", err)
	}
	active["enable"] = false
	in.Settings = wireGuardValidationJSON(t, settings)
	if _, pending, err := svc.UpdateInbound(in); pending || err != nil {
		t.Fatalf("no active peer should require no RPC or restart: pending=%t, err=%v", pending, err)
	}
}
