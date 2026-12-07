package service

import (
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestInboundServiceAddTrafficRollsBackOnClientSaveError(t *testing.T) {
	setupInboundServiceTestDB(t)
	db := database.GetDB()
	inbound := createTrafficTestInbound(t, "client-save-error")
	client := xray.ClientTraffic{
		InboundId: inbound.Id,
		Email:     "client-save-error@example.test",
		Enable:    true,
		Up:        10,
		Down:      20,
	}
	if err := db.Create(&client).Error; err != nil {
		t.Fatalf("create client traffic: %v", err)
	}
	if err := db.Exec(`
		CREATE TRIGGER fail_client_traffic_save
		BEFORE UPDATE ON client_traffics
		WHEN OLD.email = 'client-save-error@example.test'
		BEGIN
			SELECT RAISE(ABORT, 'forced client traffic save failure');
		END;
	`).Error; err != nil {
		t.Fatalf("create client traffic failure trigger: %v", err)
	}

	err, _ := (&InboundService{}).AddTraffic(
		[]*xray.Traffic{{IsInbound: true, Tag: inbound.Tag, Up: 3, Down: 4}},
		[]*xray.ClientTraffic{{Email: client.Email, Up: 5, Down: 6}},
	)
	if err == nil || !strings.Contains(err.Error(), "forced client traffic save failure") {
		t.Fatalf("AddTraffic() error = %v, want forced client save failure", err)
	}

	assertInboundTraffic(t, inbound.Id, 0, 0)
	var storedClient xray.ClientTraffic
	if err := db.First(&storedClient, client.Id).Error; err != nil {
		t.Fatalf("reload client traffic: %v", err)
	}
	if storedClient.Up != 10 || storedClient.Down != 20 {
		t.Fatalf("client traffic after rollback = %d/%d, want 10/20", storedClient.Up, storedClient.Down)
	}
}

func TestInboundServiceAddTrafficRollsBackOnMaintenanceError(t *testing.T) {
	setupInboundServiceTestDB(t)
	setTrafficTestProcess(t, nil)
	db := database.GetDB()
	inbound := createTrafficTestInbound(t, "maintenance-error")
	if err := db.Migrator().DropTable(&xray.ClientTraffic{}); err != nil {
		t.Fatalf("drop client traffic table: %v", err)
	}

	err, _ := (&InboundService{}).AddTraffic(
		[]*xray.Traffic{{IsInbound: true, Tag: inbound.Tag, Up: 7, Down: 8}},
		nil,
	)
	if err == nil {
		t.Fatal("AddTraffic() error = nil, want maintenance query failure")
	}

	assertInboundTraffic(t, inbound.Id, 0, 0)
}

func TestInboundServiceAddTrafficReturnsCommitError(t *testing.T) {
	setupInboundServiceTestDB(t)
	setTrafficTestProcess(t, nil)
	inbound := createTrafficTestInbound(t, "inbound-commit-error")
	installDeferredCommitFailure(t, "inbounds", "UPDATE OF up", "fail_inbound_traffic_commit")

	err, _ := (&InboundService{}).AddTraffic(
		[]*xray.Traffic{{IsInbound: true, Tag: inbound.Tag, Up: 11, Down: 12}},
		nil,
	)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Fatalf("AddTraffic() error = %v, want deferred foreign key commit failure", err)
	}

	assertInboundTraffic(t, inbound.Id, 0, 0)
}

func TestOutboundServiceAddTrafficReturnsCommitError(t *testing.T) {
	setupInboundServiceTestDB(t)
	db := database.GetDB()
	outbound := model.OutboundTraffics{Tag: "outbound-commit-error"}
	if err := db.Create(&outbound).Error; err != nil {
		t.Fatalf("create outbound traffic: %v", err)
	}
	installDeferredCommitFailure(t, "outbound_traffics", "UPDATE OF up", "fail_outbound_traffic_commit")

	err, _ := (&OutboundService{}).AddTraffic(
		[]*xray.Traffic{{IsOutbound: true, Tag: outbound.Tag, Up: 13, Down: 14}},
		nil,
	)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "foreign key") {
		t.Fatalf("AddTraffic() error = %v, want deferred foreign key commit failure", err)
	}

	var stored model.OutboundTraffics
	if err := db.First(&stored, outbound.Id).Error; err != nil {
		t.Fatalf("reload outbound traffic: %v", err)
	}
	if stored.Up != 0 || stored.Down != 0 || stored.Total != 0 {
		t.Fatalf("outbound traffic after failed commit = %d/%d/%d, want 0/0/0", stored.Up, stored.Down, stored.Total)
	}
}

func createTrafficTestInbound(t *testing.T, tag string) *model.Inbound {
	t.Helper()
	inbound := &model.Inbound{
		UserId:         1,
		Remark:         tag,
		Enable:         true,
		TrafficReset:   "never",
		Protocol:       model.VLESS,
		Settings:       `{"clients":[]}`,
		StreamSettings: `{}`,
		Tag:            tag,
		Sniffing:       `{}`,
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound %q: %v", tag, err)
	}
	return inbound
}

func assertInboundTraffic(t *testing.T, id int, wantUp, wantDown int64) {
	t.Helper()
	var stored model.Inbound
	if err := database.GetDB().First(&stored, id).Error; err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	if stored.Up != wantUp || stored.Down != wantDown {
		t.Fatalf("inbound traffic after rollback = %d/%d, want %d/%d", stored.Up, stored.Down, wantUp, wantDown)
	}
}

func installDeferredCommitFailure(t *testing.T, table, event, trigger string) {
	t.Helper()
	db := database.GetDB()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql database: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	statements := []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE traffic_commit_parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE traffic_commit_child (parent_id INTEGER, FOREIGN KEY(parent_id) REFERENCES traffic_commit_parent(id) DEFERRABLE INITIALLY DEFERRED)",
		"CREATE TRIGGER " + trigger + " AFTER " + event + " ON " + table + " BEGIN INSERT INTO traffic_commit_child(parent_id) VALUES (1); END",
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatalf("install deferred commit failure %q: %v", statement, err)
		}
	}
}

func setTrafficTestProcess(t *testing.T, process *xray.Process) {
	t.Helper()
	oldProcess := p
	p = process
	t.Cleanup(func() {
		p = oldProcess
	})
}

func TestDelDepletedClientsDeletesEmptyInboundAtomically(t *testing.T) {
	setupInboundServiceTestDB(t)
	setTrafficTestProcess(t, nil)
	db := database.GetDB()
	inbound := &model.Inbound{
		UserId:         1,
		Remark:         "depleted-empty",
		Enable:         false,
		TrafficReset:   "never",
		Protocol:       model.VLESS,
		Settings:       `{"clients":[{"id":"11111111-1111-1111-1111-111111111111","email":"gone@example.test","enable":true}]}`,
		StreamSettings: `{}`,
		Tag:            "depleted-empty",
		Sniffing:       `{}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId: inbound.Id,
		Email:     "gone@example.test",
		Enable:    false,
		Total:     100,
		Up:        60,
		Down:      60,
	}).Error; err != nil {
		t.Fatalf("create client traffic: %v", err)
	}

	if err := (&InboundService{}).DelDepletedClients(inbound.Id); err != nil {
		t.Fatalf("DelDepletedClients() error = %v", err)
	}

	var count int64
	if err := db.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Count(&count).Error; err != nil {
		t.Fatalf("count inbounds: %v", err)
	}
	if count != 0 {
		t.Fatalf("inbound count = %d, want 0", count)
	}
}

func TestAutoRenewDoesNotReactivateManuallyDisabledClient(t *testing.T) {
	setupInboundServiceTestDB(t)
	setTrafficTestProcess(t, nil)
	db := database.GetDB()
	inbound := &model.Inbound{
		UserId:         1,
		Remark:         "manual-disabled-renew",
		Enable:         true,
		TrafficReset:   "never",
		Protocol:       model.VLESS,
		Settings:       `{"clients":[{"id":"22222222-2222-2222-2222-222222222222","email":"disabled-renew@example.test","enable":false,"expiryTime":1000,"reset":1}]}`,
		StreamSettings: `{}`,
		Tag:            "manual-disabled-renew",
		Sniffing:       `{}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId:  inbound.Id,
		Email:      "disabled-renew@example.test",
		Enable:     false,
		ExpiryTime: 1000,
		Reset:      1,
	}).Error; err != nil {
		t.Fatalf("create client traffic: %v", err)
	}

	if err, _ := (&InboundService{}).AddTraffic(nil, nil); err != nil {
		t.Fatalf("AddTraffic() error = %v", err)
	}

	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", "disabled-renew@example.test").First(&traffic).Error; err != nil {
		t.Fatalf("reload traffic: %v", err)
	}
	if traffic.Enable {
		t.Fatal("autoRenewClientsTracked reactivated a manually disabled client")
	}
}
