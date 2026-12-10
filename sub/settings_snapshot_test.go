package sub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
	"github.com/superaddmin/SuperXray-gui/v2/web/service"
	"gorm.io/gorm"
)

func TestSubscriptionSettingsRefreshIsAllOrNothing(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	client := matrixClient("snapshot@example.invalid")
	client.SubID = "snapshot-fixture"
	inbound := matrixInbound(model.VLESS, 14011, client)
	inbound.Enable = true
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	NewSUBController(router.Group("/"), "/sub/", "/json/", "/clash/", true, true, false, false, "", "12", "", "", "", "", "", "", "", "", false, "", false).
		WithSettingService(&service.SettingService{})
	repo := database.NewRepositories(database.GetDB()).Settings
	save := func(key, value string) {
		t.Helper()
		if err := repo.Save(key, value); err != nil {
			t.Fatal(err)
		}
	}
	fetch := func(wantStatus int, full bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/clash/snapshot-fixture", nil))
		if rec.Code != wantStatus {
			t.Fatalf("subscription status = %d, want %d", rec.Code, wantStatus)
		}
		if got := strings.Contains(rec.Body.String(), "rule-providers:"); got != full {
			t.Fatalf("full template = %v, want %v", got, full)
		}
	}
	save("subEnableRouting", "invalid")
	fetch(http.StatusServiceUnavailable, false)
	save("subEnableRouting", "false")
	fetch(http.StatusOK, false)

	save("subClashFullTemplateEnable", "true")
	save("subEnableRouting", "invalid")
	service.BumpSettingsRevision()
	fetch(http.StatusOK, false) // Preserve the entire last good snapshot.
	save("subEnableRouting", "true")
	fetch(http.StatusOK, true) // Retry even without another revision change.

	setupSubscriptionDiagnosticDB(t)
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	repo = database.NewRepositories(database.GetDB()).Settings
	save("subEnableRouting", "invalid")
	fetch(http.StatusServiceUnavailable, false) // Don't reuse the previous database's cached policy.
	save("subEnableRouting", "true")
	fetch(http.StatusOK, false)
}

func TestSubscriptionSnapshotWhileSettingsCommit(t *testing.T) {
	setupSubscriptionDiagnosticDB(t)
	settings := &service.SettingService{}
	config := &entity.AllSetting{WebPort: 2053, SubPort: 2096, WebBasePath: "/panel-test/",
		SubPath: "/sub/", SubJsonPath: "/json/", SubClashPath: "/clash/", TimeLocation: "Local",
		SubTitle: "before", SubUpdates: 12}
	if err := settings.UpdateAllSetting(config); err != nil {
		t.Fatal(err)
	}
	controller := &SUBController{settingService: settings}
	check := func(title string, interval string) {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		s := controller.runtimeSnapshot(c)
		if s == nil || s.subTitle != title || s.updateInterval != interval {
			t.Fatalf("expected settings %s/%s", title, interval)
		}
	}
	// Pause after the last update but before the outer transaction commits.
	// A first reader here must not pin old values to the committed revision.
	observed := false
	callback := database.GetDB().Callback().Update()
	if err := callback.After("gorm:update").Register("test:pause-settings-commit", func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*model.Setting); ok && row.Key == "ldapDefaultLimitIP" {
			observed = true
			check("before", "12") // Uses another connection to the same WAL database.
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { callback.Remove("test:pause-settings-commit") })
	config.SubTitle, config.SubUpdates = "after", 24
	if err := settings.UpdateAllSetting(config); err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("writer did not reach the pre-commit barrier")
	}
	check("after", "24")
}
