package service

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/web/entity"
	"gorm.io/gorm"
)

func TestSettingServiceFallsBackToDefaultForEmptyRequiredSetting(t *testing.T) {
	setupSettingServiceTestDB(t)
	if err := database.GetDB().Create(&model.Setting{Key: "webPort", Value: ""}).Error; err != nil {
		t.Fatalf("create empty webPort setting failed: %v", err)
	}

	port, err := (&SettingService{}).GetPort()
	if err != nil {
		t.Fatalf("GetPort returned error for empty persisted webPort: %v", err)
	}
	if port != 2053 {
		t.Fatalf("GetPort = %d, want default 2053 for empty persisted webPort", port)
	}
}

func TestSettingServiceDoesNotFallbackToSecuritySensitiveDefaultsForEmptyValues(t *testing.T) {
	setupSettingServiceTestDB(t)
	settings := []*model.Setting{
		{Key: "subEnable", Value: ""},
		{Key: "subShowInfo", Value: ""},
		{Key: "subPath", Value: ""},
	}
	if err := database.GetDB().Create(&settings).Error; err != nil {
		t.Fatalf("create empty sensitive settings failed: %v", err)
	}

	if enabled, err := (&SettingService{}).GetSubEnable(); err == nil || enabled {
		t.Fatalf("GetSubEnable = %v, %v; want parse error and no default true fallback", enabled, err)
	}
	if showInfo, err := (&SettingService{}).GetSubShowInfo(); err == nil || showInfo {
		t.Fatalf("GetSubShowInfo = %v, %v; want parse error and no default true fallback", showInfo, err)
	}
	subPath, err := (&SettingService{}).GetSubPath()
	if err != nil {
		t.Fatalf("GetSubPath returned error for empty persisted subPath: %v", err)
	}
	if subPath != "" {
		t.Fatalf("GetSubPath = %q, want empty value instead of default /sub/ fallback", subPath)
	}
}

func TestSettingServiceGetAllSettingFallsBackForEmptyRequiredSetting(t *testing.T) {
	setupSettingServiceTestDB(t)
	if err := database.GetDB().Create(&model.Setting{Key: "webPort", Value: ""}).Error; err != nil {
		t.Fatalf("create empty webPort setting failed: %v", err)
	}

	allSetting, err := (&SettingService{}).GetAllSetting()
	if err != nil {
		t.Fatalf("GetAllSetting returned error for empty persisted webPort: %v", err)
	}
	if allSetting.WebPort != 2053 {
		t.Fatalf("GetAllSetting WebPort = %d, want default 2053", allSetting.WebPort)
	}
}

func TestSettingServicePanelProxyDefaultsPersistsAndBuildsClient(t *testing.T) {
	setupSettingServiceTestDB(t)
	settingSvc := &SettingService{}

	proxyURL, err := settingSvc.GetPanelProxy()
	if err != nil {
		t.Fatalf("GetPanelProxy default returned error: %v", err)
	}
	if proxyURL != "" {
		t.Fatalf("GetPanelProxy default = %q, want empty", proxyURL)
	}

	if err := settingSvc.SetPanelProxy("http://127.0.0.1:18080"); err != nil {
		t.Fatalf("SetPanelProxy returned error: %v", err)
	}
	allSetting, err := settingSvc.GetAllSetting()
	if err != nil {
		t.Fatalf("GetAllSetting returned error: %v", err)
	}
	if allSetting.PanelProxy != "http://127.0.0.1:18080" {
		t.Fatalf("AllSetting.PanelProxy = %q", allSetting.PanelProxy)
	}

	client := settingSvc.NewProxiedHTTPClient(9 * time.Second)
	if client.Timeout != 9*time.Second {
		t.Fatalf("NewProxiedHTTPClient timeout = %v, want 9s", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("NewProxiedHTTPClient transport = %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy == nil {
		t.Fatal("NewProxiedHTTPClient did not configure HTTP proxy transport")
	}
}

func TestSettingServiceUpdateAllSettingRejectsInvalidPanelProxy(t *testing.T) {
	setupSettingServiceTestDB(t)
	settings := validAllSettingForServiceTest()
	settings.PanelProxy = "socks5://"

	if err := (&SettingService{}).UpdateAllSetting(settings); err == nil {
		t.Fatal("UpdateAllSetting accepted invalid panelProxy")
	}
}

func TestSettingsRevisionStaysAtCommittedVersionDuringBatchWrite(t *testing.T) {
	setupSettingServiceTestDB(t)
	db := database.GetDB()
	service := &SettingService{}
	before := SettingsRevision()
	observed := false
	// Sample the published revision while the write transaction contains a new
	// port. Another WAL reader still sees the previously committed setting.
	const callback = "test:settings-revision-before-commit"
	err := db.Callback().Create().After("gorm:create").Register(callback, func(tx *gorm.DB) {
		field, ok := tx.Statement.Dest.(*model.Setting)
		if !ok || field.Key != "subPort" {
			return
		}
		observed = true
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		reader := NewSettingService(database.NewRepositories(db.WithContext(ctx)).Settings)
		if port, err := reader.GetPort(); err != nil || port != 2053 {
			t.Errorf("concurrent reader returned port %d, error %v; want old port 2053", port, err)
		}
		if got := SettingsRevision(); got != before {
			t.Errorf("revision during pending transaction = %d, want %d", got, before)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Callback().Create().Remove(callback)
	next := validAllSettingForServiceTest()
	next.WebPort = 9555
	if err := service.UpdateAllSetting(next); err != nil {
		t.Fatal(err)
	}
	if !observed || SettingsRevision() != before+1 {
		t.Fatalf("transaction observed=%t, committed revision=%d, want %d", observed, SettingsRevision(), before+1)
	}
	if port, err := service.GetPort(); err != nil || port != 9555 {
		t.Fatalf("port after commit = %d, error %v; want 9555", port, err)
	}
}

func TestSettingServiceUsesRepositoryBoundary(t *testing.T) {
	repo := newFakeSettingRepository()
	repo.settings["webPort"] = &model.Setting{Key: "webPort", Value: "2053"}
	settingSvc := NewSettingService(repo)

	if err := settingSvc.setString("panelProxy", "http://127.0.0.1:18080"); err != nil {
		t.Fatalf("setString through repository returned error: %v", err)
	}
	if repo.settings["panelProxy"].Value != "http://127.0.0.1:18080" {
		t.Fatalf("panelProxy persisted through repository = %q", repo.settings["panelProxy"].Value)
	}

	panelProxy, err := settingSvc.getString("panelProxy")
	if err != nil {
		t.Fatalf("getString through repository returned error: %v", err)
	}
	if panelProxy != "http://127.0.0.1:18080" {
		t.Fatalf("getString through repository = %q", panelProxy)
	}

	allSetting, err := settingSvc.GetAllSetting()
	if err != nil {
		t.Fatalf("GetAllSetting through repository returned error: %v", err)
	}
	if allSetting.WebPort != 2053 {
		t.Fatalf("GetAllSetting WebPort = %d, want 2053", allSetting.WebPort)
	}
	if len(repo.allExceptKeys) != 1 || repo.allExceptKeys[0] != "xrayTemplateConfig" {
		t.Fatalf("GetAllSetting excluded keys = %v, want [xrayTemplateConfig]", repo.allExceptKeys)
	}

	if err := settingSvc.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings through repository returned error: %v", err)
	}
	if !repo.deleteAllCalled {
		t.Fatal("ResetSettings did not call repository DeleteAll")
	}
}

func setupSettingServiceTestDB(t *testing.T) {
	t.Helper()
	dbDir := t.TempDir()
	if err := database.InitDB(filepath.Join(dbDir, "SuperXray.db")); err != nil {
		t.Fatalf("database.InitDB failed: %v", err)
	}
	t.Cleanup(func() {
		if err := database.CloseDB(); err != nil {
			t.Logf("database.CloseDB warning: %v", err)
		}
	})
}

func validAllSettingForServiceTest() *entity.AllSetting {
	return &entity.AllSetting{
		WebPort:      2053,
		SubPort:      2096,
		WebBasePath:  "/super/",
		SubPath:      "/sub/",
		SubJsonPath:  "/json/",
		SubClashPath: "/clash/",
		TimeLocation: "Local",
	}
}

type fakeSettingRepository struct {
	settings        map[string]*model.Setting
	allExceptKeys   []string
	deleteAllCalled bool
}

func newFakeSettingRepository() *fakeSettingRepository {
	return &fakeSettingRepository{
		settings: make(map[string]*model.Setting),
	}
}

func (r *fakeSettingRepository) Get(key string) (*model.Setting, error) {
	setting, ok := r.settings[key]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	copy := *setting
	return &copy, nil
}

func (r *fakeSettingRepository) Save(key string, value string) error {
	r.settings[key] = &model.Setting{
		Key:   key,
		Value: value,
	}
	return nil
}

func (r *fakeSettingRepository) GetMany(keys []string) ([]*model.Setting, error) {
	var rows []*model.Setting
	for _, key := range keys {
		if row, ok := r.settings[key]; ok {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (r *fakeSettingRepository) AllExcept(keys ...string) ([]*model.Setting, error) {
	r.allExceptKeys = append([]string(nil), keys...)
	excluded := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		excluded[key] = struct{}{}
	}

	settings := make([]*model.Setting, 0, len(r.settings))
	for key, setting := range r.settings {
		if _, ok := excluded[key]; ok {
			continue
		}
		copy := *setting
		settings = append(settings, &copy)
	}
	return settings, nil
}

func (r *fakeSettingRepository) DeleteAll() error {
	r.deleteAllCalled = true
	r.settings = make(map[string]*model.Setting)
	return nil
}

func TestSettingServiceClashAIPolicyValidationAndDefaults(t *testing.T) {
	setupSettingServiceTestDB(t)
	svc := &SettingService{}

	if mode, err := svc.GetSubClashAiPolicyMode(); err != nil || mode != entity.ClashAIPolicyModeClaudeOnly {
		t.Fatalf("default GetSubClashAiPolicyMode = (%q, %v), want %q", mode, err, entity.ClashAIPolicyModeClaudeOnly)
	}
	if gType, err := svc.GetSubClashAiGroupType(); err != nil || gType != entity.ClashAIGroupTypeSelect {
		t.Fatalf("default GetSubClashAiGroupType = (%q, %v), want %q", gType, err, entity.ClashAIGroupTypeSelect)
	}
	if dnsFollow, err := svc.GetSubClashDnsFollowAiGroup(); err != nil || !dnsFollow {
		t.Fatalf("default GetSubClashDnsFollowAiGroup = (%v, %v), want true", dnsFollow, err)
	}

	if _, err := entity.ValidateClashAIExtraRules("gemini:DOMAIN-SUFFIX,google.com"); err == nil {
		t.Fatal("ValidateClashAIExtraRules accepted blocked shared root google.com")
	}
	if _, err := entity.ValidateClashAIExtraRules("claude:IP-CIDR,1.1.1.1/32"); err == nil {
		t.Fatal("ValidateClashAIExtraRules accepted non-DOMAIN rule")
	}
	rules, err := entity.ValidateClashAIExtraRules("claude:DOMAIN-SUFFIX,poe.com\nopenai:DOMAIN,api.openai.com")
	if err != nil || len(rules) != 2 {
		t.Fatalf("ValidateClashAIExtraRules valid = (%#v, %v)", rules, err)
	}

	if _, err := entity.ValidateClashRuleProviderBase("http://insecure.example.com/"); err == nil {
		t.Fatal("ValidateClashRuleProviderBase accepted non-https URL")
	}
	if _, err := entity.ValidateClashRuleProviderBase("https://user:pass@cdn.example.com/"); err == nil {
		t.Fatal("ValidateClashRuleProviderBase accepted URL with credentials")
	}
	base, err := entity.ValidateClashRuleProviderBase("https://cdn.example.com/mihomo")
	if err != nil || base != "https://cdn.example.com/mihomo/" {
		t.Fatalf("ValidateClashRuleProviderBase valid = (%q, %v)", base, err)
	}

	beforeRev := SettingsRevision()
	valid := validAllSettingForServiceTest()
	valid.SubClashAiPolicyMode = entity.ClashAIPolicyModeSplit
	valid.SubClashAiGroupType = entity.ClashAIGroupTypeFallback
	valid.SubClashAiResidentialOnly = true
	valid.SubClashAiBlockQuic = true
	valid.SubClashDnsFollowAiGroup = false
	valid.SubClashAiExtraRules = "claude:DOMAIN-SUFFIX,poe.com"
	valid.SubClashRuleProviderBase = "https://cdn.example.com/mihomo"
	if err := svc.UpdateAllSetting(valid); err != nil {
		t.Fatalf("UpdateAllSetting valid AI policy failed: %v", err)
	}
	if got := SettingsRevision(); got != beforeRev+1 {
		t.Fatalf("published %d revisions for one settings transaction, want 1", got-beforeRev)
	}
	gotBase, err := svc.GetSubClashRuleProviderBase()
	if err != nil || gotBase != "https://cdn.example.com/mihomo/" {
		t.Fatalf("persisted GetSubClashRuleProviderBase = (%q, %v)", gotBase, err)
	}

	invalid := validAllSettingForServiceTest()
	invalid.SubClashAiPolicyMode = "invalid-mode"
	if err := svc.UpdateAllSetting(invalid); err == nil {
		t.Fatal("UpdateAllSetting accepted invalid SubClashAiPolicyMode")
	}
}

func TestDefaultXrayTemplateOmitsDeprecatedFreedomNoises(t *testing.T) {
	cfgAny, err := (&SettingService{}).GetDefaultXrayConfig()
	if err != nil {
		t.Fatalf("GetDefaultXrayConfig failed: %v", err)
	}
	cfg, ok := cfgAny.(map[string]any)
	if !ok {
		t.Fatalf("GetDefaultXrayConfig returned %T, want map[string]any", cfgAny)
	}
	outbounds, _ := cfg["outbounds"].([]any)
	if len(outbounds) == 0 {
		t.Fatal("default xray config has no outbounds")
	}
	for _, rawOb := range outbounds {
		ob, _ := rawOb.(map[string]any)
		if ob["protocol"] == "freedom" {
			settings, _ := ob["settings"].(map[string]any)
			if _, exists := settings["noises"]; exists {
				t.Fatalf("freedom outbound %v still contains deprecated noises field", ob["tag"])
			}
		}
	}
}
