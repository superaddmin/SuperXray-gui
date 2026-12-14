package service

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestShadowsocksRuntimeNeverFallsBackToSingleUser(t *testing.T) {
	for _, method := range []string{shadowsocks2022AES128GCM, "2022-blake3-aes-256-gcm"} {
		in := &model.Inbound{Protocol: model.Shadowsocks}
		for _, tc := range []struct {
			clients string
			omit    bool
		}{
			{"", false}, {`,"clients":[]`, false},
			{`,"clients":[{"enable":false},{"email":"expired","enable":true}]`, true},
			{`,"clients":[{"enable":true,"email":"active"}]`, false},
		} {
			in.Settings = fmt.Sprintf(`{"method":%q,"password":"sample"%s}`, method, tc.clients)
			got, err := projectRuntimeInbound(in, []xray.ClientTraffic{{Email: "expired", Enable: true, ExpiryTime: 1}})
			if err != nil || (got == nil) != tc.omit {
				t.Fatalf("method=%s clients=%s omit=%t err=%v", method, tc.clients, got == nil, err)
			}
		}
	}
}

func TestDeleteMissingClientOmitsCredential(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	in := inboundWriteFixture("delete", "existing")
	if _, _, err := s.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DelInboundClient(in.Id, "sensitive-placeholder"); err == nil || strings.Contains(err.Error(), "sensitive-placeholder") {
		t.Fatal("missing client error must omit its lookup key")
	}
}

func TestRenewAlreadyEnabledClientReconcilesRuntime(t *testing.T) {
	for _, extra := range []string{"", `,"level":3`, `,"testseed":[1,2,3,4]`, `,"testpre":true`} {
		t.Run(extra, func(t *testing.T) {
			setupInboundServiceTestDB(t)
			s := &InboundService{}
			in := inboundWriteFixture("renew", "renew")
			in.Enable = true
			in.Settings = fmt.Sprintf(`{"clients":[{"email":"renew","enable":true,"expiryTime":1,"reset":1%s}]}`, extra)
			db := database.GetDB()
			if err := db.Create(in).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&xray.ClientTraffic{Email: "renew", InboundId: in.Id, Enable: true, ExpiryTime: 1, Reset: 1}).Error; err != nil {
				t.Fatal(err)
			}
			// The test process has no RPC port. A missing re-add must request a restart.
			if err, restart := s.AddTraffic(nil, nil); err != nil || !restart {
				t.Fatalf("runtime reconciliation was skipped: restart=%t err=%v", restart, err)
			}
			var stat xray.ClientTraffic
			if err := db.First(&stat).Error; err != nil || stat.ExpiryTime <= time.Now().UnixMilli() || !stat.Enable {
				t.Fatalf("renewal failed: %+v, %v", stat, err)
			}
			_, raw, err := parseInboundSettingsEntry(in.Settings)
			if err != nil || clientNeedsReload(raw[0]) != (extra != "") {
				t.Fatalf("wrong RPC projection mode: %v", err)
			}
		})
	}
}

func TestSingleClientEditPreservesUnrepresentedExtensions(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	in := inboundWriteFixture("single", "selected")
	in.Settings = strings.Replace(in.Settings, `"enable"`, `"level":3,"vendor":{"value":9007199254740993},"other":7,"comment":"remove-me","subId":"clear-me","enable"`, 1)
	if _, _, err := s.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	edit := inboundWriteFixture("single", "selected")
	edit.Id = in.Id
	edit.Settings = strings.Replace(edit.Settings, `"enable"`, `"other":42,"enable"`, 1)
	if _, err := s.UpdateInboundClient(edit, "00000000-0000-4000-8000-000000000001"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInbound(in.Id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Settings, `"level": 3`) || !strings.Contains(got.Settings, `"value": 9007199254740993`) ||
		!strings.Contains(got.Settings, `"other": 42`) || strings.Contains(got.Settings, "remove-me") || strings.Contains(got.Settings, "clear-me") {
		t.Fatalf("client extension or optional field lost replacement semantics: %s", got.Settings)
	}
}

func TestInboundRevisionProtectsClientsButAllowsMetering(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	in := inboundWriteFixture("editor", "one")
	in.Up = 10
	if _, _, err := s.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(in).Update("up", 15).Error; err != nil {
		t.Fatal(err)
	}
	in.Remark = "changed"
	got, _, err := s.UpdateInbound(in)
	if err != nil || got.Up != 15 || got.Revision == "" {
		t.Fatalf("counter refresh interfered with normal editing: %v, %v", got, err)
	}
	appendClient := inboundWriteFixture("other", "two")
	appendClient.Id = got.Id
	appendClient.Settings = strings.ReplaceAll(appendClient.Settings, "000000000001", "000000000002")
	if _, err := s.AddInboundClient(appendClient); err != nil {
		t.Fatal(err)
	}
	if _, restart, err := s.UpdateInbound(got); !errors.Is(err, ErrInboundConflict) || restart {
		t.Fatalf("stale edit accepted: %v, restart=%v", err, restart)
	}
	if _, _, err := s.SetInboundEnabled(in.Id, false, got.Revision); !errors.Is(err, ErrInboundConflict) {
		t.Fatalf("stale enable change accepted: %v", err)
	}
	if _, err := s.UpdateInboundClient(got, "00000000-0000-4000-8000-000000000001"); !errors.Is(err, ErrInboundConflict) {
		t.Fatalf("stale client update accepted: %v", err)
	}
	current, _, err := s.SetInboundEnabled(in.Id, false, "")
	if err != nil || current.Up != 15 || !strings.Contains(current.Settings, "two") {
		t.Fatalf("enable-only change reverted another write: %v, %v", current, err)
	}
	assertInboundWriteCounts(t, 1, 2)
}

func TestInboundFullEditPreservesMeteredUsageOnRename(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	in := inboundWriteFixture("rename", "first")
	in.Settings = strings.Replace(in.Settings, "false", "true", 1)
	if _, _, err := s.AddInbound(in); err != nil {
		t.Fatal(err)
	}
	db := database.GetDB()
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", "first").Update("up", 12).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundClientIps{ClientEmail: "first", Ips: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	in.Settings = strings.Replace(in.Settings, `"enable"`, `"totalGB": 10, "enable"`, 1)
	in.Settings = strings.Replace(in.Settings, "first", "renamed", 1)
	got, _, err := s.UpdateInbound(in)
	if err != nil {
		t.Fatal(err)
	}
	var stat xray.ClientTraffic
	if err := db.First(&stat).Error; err != nil || stat.Total != 10 || stat.Up != 12 || stat.Email != "renamed" {
		t.Fatalf("wrong account after rename: %+v, %v", stat, err)
	}
	var ip model.InboundClientIps
	if err := db.First(&ip).Error; err != nil || ip.ClientEmail != "renamed" {
		t.Fatalf("IP history was not renamed: %v, %v", ip, err)
	}
	projected, err := s.buildRuntimeInboundForAPI(nil, got)
	if err != nil || strings.Contains(projected.Settings, "renamed") {
		t.Fatalf("over-quota account was projected: %v, %v", projected, err)
	}
}

func TestInboundWireGuardRuntimeExcludesDisabledPeersAndPrivateKeys(t *testing.T) {
	in := &model.Inbound{Protocol: model.WireGuard, Settings: `{"peers":[{"publicKey":"off","enable":false},{"publicKey":"on","privateKey":"hidden","enable":true,"vendor":9007199254740993}]}`}
	got, err := projectRuntimeInbound(in, nil)
	if err != nil || got == nil || strings.Contains(got.Settings, "hidden") || strings.Contains(got.Settings, "off") ||
		!strings.Contains(got.Settings, "9007199254740993") || !strings.Contains(in.Settings, "hidden") {
		t.Fatalf("incorrect runtime projection: %v, %v", got, err)
	}
	in.Settings = `{"peers":[{"publicKey":"off","enable":false}]}`
	if got, err := projectRuntimeInbound(in, nil); err != nil || got != nil {
		t.Fatalf("disabled peer set should omit the entire inbound: %v, %v", got, err)
	}
}

func TestDepletedClientCleanupTreatsEmailAsOpaque(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	db := database.GetDB()
	in := inboundWriteFixture("depleted", "alpha,beta")
	in.Settings = `{"clients":[{"email":"alpha,beta"},{"email":"alpha"},{"email":"beta","vendor":9007199254740993}]}`
	if err := db.Create(in).Error; err != nil {
		t.Fatal(err)
	}
	for i, email := range []string{"alpha,beta", "alpha", "beta"} {
		if err := db.Create(&xray.ClientTraffic{Email: email, InboundId: in.Id, Total: 3, Up: int64(3 - i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DelDepletedClients(in.Id); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInbound(in.Id)
	if err != nil || strings.Contains(got.Settings, "alpha,beta") || !strings.Contains(got.Settings, "9007199254740993") {
		t.Fatalf("wrong customer removed or extension corrupted: %v, %v", got, err)
	}
	clients, err := s.GetClients(got)
	if err != nil || len(clients) != 2 {
		t.Fatalf("wanted two clients: %v, %v", clients, err)
	}
	assertInboundWriteCounts(t, 1, 2)
}

func TestInboundMigrationAndTrafficAcrossSQLiteBatches(t *testing.T) {
	setupInboundServiceTestDB(t)
	s := &InboundService{}
	db := database.GetDB()
	rows := make([]*model.Inbound, 2000)
	for i := range rows {
		rows[i] = inboundWriteFixture(fmt.Sprintf("tag-%d", i), "")
		rows[i].Port = 10000 + i
		rows[i].Settings = `{"clients":[]}`
	}
	rows[0].Settings = `{"clients":null}`
	if err := db.CreateInBatches(&rows, 32).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.MigrationRequirements(); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows[:2] {
		payload := inboundWriteFixture("append", row.Tag)
		payload.Id = row.Id
		if _, err := s.AddInboundClient(payload); err != nil {
			t.Fatal(err)
		}
	}
	stats := make([]*xray.ClientTraffic, 3000)
	for i := range stats {
		stats[i] = &xray.ClientTraffic{Email: fmt.Sprintf("meter-%d", i), InboundId: rows[0].Id, Up: 1}
	}
	if err := db.CreateInBatches(&stats, 32).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER reject_late_traffic_update BEFORE UPDATE ON client_traffics
		WHEN NEW.email = 'meter-1999' BEGIN SELECT RAISE(ABORT, 'late traffic failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err, _ := s.AddTraffic(nil, stats); err == nil || !strings.Contains(err.Error(), "late traffic failure") {
		t.Fatalf("expected late traffic failure: %v", err)
	}
	var count int64
	if err := db.Model(&xray.ClientTraffic{}).Where("up = 2").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("a previous batch committed before rollback, count=%d, err=%v", count, err)
	}
	if err := db.Exec("DROP TRIGGER reject_late_traffic_update").Error; err != nil {
		t.Fatal(err)
	}
	if err, _ := s.AddTraffic(nil, stats); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&xray.ClientTraffic{}).Where("up = 2").Count(&count).Error; err != nil || count != int64(len(stats)) {
		t.Fatalf("expected all batches to be applied, count=%d, err=%v", count, err)
	}
}
