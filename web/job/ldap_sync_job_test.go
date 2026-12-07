package job

import (
	"path/filepath"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestLDAPConfiguredValueParsing(t *testing.T) {
	if got := truthyValuesOrDefault(""); len(got) != len(DefaultTruthyValues) {
		t.Fatalf("default truthy values = %#v", got)
	}
	if got := splitConfiguredTags(""); got != nil {
		t.Fatalf("empty inbound tag setting = %#v, want nil", got)
	}
	got := splitConfiguredTags(" inbound-a, ,inbound-b ")
	if len(got) != 2 || got[0] != "inbound-a" || got[1] != "inbound-b" {
		t.Fatalf("configured tags = %#v", got)
	}
}

func TestLDAPBuildClientUsesBytesForTotalGB(t *testing.T) {
	j := NewLdapSyncJob()
	ib := &model.Inbound{Protocol: model.VLESS}
	client := j.buildClient(ib, "alice@example.test", 10, 0, 2)
	const want = int64(10) * 1024 * 1024 * 1024
	if client.TotalGB != want {
		t.Fatalf("TotalGB = %d, want %d", client.TotalGB, want)
	}
}

func TestLDAPBatchSetEnableTogglesExistingClient(t *testing.T) {
	if err := database.InitDB(filepath.Join(t.TempDir(), "ldap-sync.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	db := database.GetDB()
	inbound := &model.Inbound{
		UserId:         1,
		Remark:         "ldap-test",
		Enable:         true,
		Port:           18443,
		Protocol:       model.VLESS,
		Tag:            "inbound-18443",
		Settings:       `{"clients":[{"id":"11111111-1111-1111-1111-111111111111","email":"alice@example.test","enable":true,"totalGB":0,"expiryTime":0}]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Sniffing:       `{}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId: inbound.Id,
		Email:     "alice@example.test",
		Enable:    true,
	}).Error; err != nil {
		t.Fatalf("create traffic: %v", err)
	}

	j := NewLdapSyncJob()
	j.batchSetEnable(inbound, []string{"alice@example.test"}, false)

	reloaded, err := j.inboundService.GetInbound(inbound.Id)
	if err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	clients, err := j.inboundService.GetClients(reloaded)
	if err != nil || len(clients) != 1 {
		t.Fatalf("GetClients = %v (len=%d)", err, len(clients))
	}
	if clients[0].Enable {
		t.Fatal("expected LDAP batchSetEnable(..., false) to disable existing client")
	}
}
