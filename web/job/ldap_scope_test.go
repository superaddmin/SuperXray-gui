package job

import (
	"encoding/json"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	ldaputil "github.com/superaddmin/SuperXray-gui/v2/util/ldap"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

func TestLDAPAutoDeleteResetsTrustForNewScope(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	settings := database.NewRepositories(db).Settings
	for k, v := range map[string]string{"ldapEnable": "true", "ldapAutoDelete": "true", "ldapAutoCreate": "false", "ldapInboundTags": "X"} {
		if err := settings.Save(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for tag, names := range map[string][]string{"X": {"a", "b"}, "Y": {"c", "x", "y", "z"}} {
		var clients []model.Client
		for _, name := range names {
			clients = append(clients, model.Client{Email: name, ID: "sample-" + name, Enable: true})
		}
		data, err := json.Marshal(map[string]any{"clients": clients, "decryption": "none"})
		if err != nil {
			t.Fatal(err)
		}
		ib := model.Inbound{Tag: tag, Protocol: model.VLESS, Settings: string(data)}
		if err := db.Create(&ib).Error; err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if err := db.Create(&xray.ClientTraffic{InboundId: ib.Id, Email: name}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	j := NewLdapSyncJob()
	fetch := func(ldaputil.Config) (map[string]bool, error) {
		return map[string]bool{"a": true, "b": true, "c": true}, nil
	}
	j.run(fetch)
	for _, key := range []string{"ldapAutoDelete", "ldapInboundTags", "revision"} {
		j.run(func(ldaputil.Config) (map[string]bool, error) {
			if key == "revision" {
				service.BumpSettingsRevision()
			} else if err := settings.Save(key, "false"); err != nil {
				t.Fatal(err)
			}
			return map[string]bool{"a": true, "c": true}, nil
		})
		if j.directoryConfirmed || j.referenceEmails != nil {
			t.Fatalf("changed %s during LDAP query did not cancel stale sync", key)
		}
		if err := settings.Save("ldapAutoDelete", "true"); err != nil {
			t.Fatal(err)
		}
		if err := settings.Save("ldapInboundTags", "X"); err != nil {
			t.Fatal(err)
		}
		j.run(fetch)
	}
	if err := settings.Save("ldapInboundTags", "Y"); err != nil {
		t.Fatal(err)
	}
	j.run(fetch)
	if j.directoryConfirmed || len(j.referenceEmails) != 4 {
		t.Fatal("new managed inbound inherited previous directory trust")
	}
	j.run(fetch)
	var n int64
	if err := db.Model(&xray.ClientTraffic{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Errorf("scope X then Y, 6 traffic records before, %d after", n)
	}
}
