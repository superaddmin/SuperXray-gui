package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
	"github.com/xtls/xray-core/infra/conf"
)

func TestEditorRejectsStaleRevisionIncludingURLOnlyChanges(t *testing.T) {
	setupSettingServiceTestDB(t)
	s := &XraySettingService{validateConfig: func(*xray.Config) error { return nil }}
	wasDirty := xrayTemplateDirty.Load()
	t.Cleanup(func() { xrayTemplateDirty.Store(wasDirty) })
	const template = `{"outbounds":[{"protocol":"freedom"}]}`
	first, err := s.UpdateEditorSettings(template, defaultValueMap["xrayOutboundTestUrl"], "")
	if err != nil || first.Revision == "" {
		t.Fatalf("first save: %+v, %v", first, err)
	}
	next, err := s.UpdateEditorSettings(template, "https://1.1.1.1/test", first.Revision)
	if err != nil || next.Revision == first.Revision {
		t.Fatalf("URL update: %+v, %v", next, err)
	}
	before := SettingsRevision()
	if _, err := s.UpdateEditorSettings(template, "", first.Revision); err == nil || SettingsRevision() != before {
		t.Fatal("stale save was not rejected atomically")
	}
	stored, url, err := s.EditorSettings()
	if err != nil || (&XrayService{}).TemplateStatus(stored, url) != next {
		t.Fatalf("stored revision changed: %v", err)
	}
}

func TestUpdateXraySettingCommitsTemplateAndURLTogether(t *testing.T) {
	setupSettingServiceTestDB(t)
	s := &XraySettingService{validateConfig: func(*xray.Config) error { return nil }}
	const original = `{"outbounds":[{"protocol":"freedom","tag":"original"}]}`
	const candidate = `{"outbounds":[{"protocol":"freedom","tag":"candidate"}]}`
	const originalURL = "https://1.1.1.1/test"
	wasDirty := xrayTemplateDirty.Load()
	t.Cleanup(func() { xrayTemplateDirty.Store(wasDirty) })
	if err := s.UpdateXraySetting(original, originalURL); err != nil {
		t.Fatal(err)
	}
	xrayTemplateDirty.Store(false)
	revision := SettingsRevision()
	assertUnchanged := func() {
		t.Helper()
		if template, err := s.GetXrayConfigTemplate(); err != nil || template != original {
			t.Fatalf("stored template = %q, err = %v", template, err)
		}
		if url, err := s.GetXrayOutboundTestUrl(); err != nil || url != originalURL {
			t.Fatalf("stored test URL = %q, err = %v", url, err)
		}
		if SettingsRevision() != revision || xrayTemplateDirty.Load() {
			t.Fatal("failed update announced a settings change")
		}
	}
	if err := s.UpdateXraySetting(candidate, "invalid"); err == nil {
		t.Fatal("accepted an invalid test URL")
	}
	assertUnchanged()
	if err := database.GetDB().Exec(`CREATE TRIGGER reject_test_url BEFORE UPDATE ON settings
		WHEN NEW.key = 'xrayOutboundTestUrl' BEGIN SELECT RAISE(ABORT, 'test URL write failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateXraySetting(candidate, ""); err == nil || !strings.Contains(err.Error(), "test URL write failed") {
		t.Fatalf("expected test URL write failure, got %v", err)
	}
	assertUnchanged()
	if err := database.GetDB().Exec("DROP TRIGGER reject_test_url").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateXraySetting(candidate, ""); err != nil {
		t.Fatal(err)
	}
	if template, err := s.GetXrayConfigTemplate(); err != nil || template != candidate {
		t.Fatalf("updated template = %q, err = %v", template, err)
	}
	if url, err := s.GetXrayOutboundTestUrl(); err != nil || url != defaultValueMap["xrayOutboundTestUrl"] {
		t.Fatalf("default test URL = %q, err = %v", url, err)
	}
	if SettingsRevision() == revision || !xrayTemplateDirty.Load() {
		t.Fatal("successful update did not announce a settings change")
	}
}

func TestSaveXrayTemplateValidatesBeforePersisting(t *testing.T) {
	setupSettingServiceTestDB(t)
	s := &XraySettingService{}
	original := `{"outbounds":[{"protocol":"freedom","tag":"original"}]}`
	if err := s.saveSetting("xrayTemplateConfig", original); err != nil {
		t.Fatal(err)
	}
	s.validateConfig = func(*xray.Config) error { return errors.New("candidate rejected") }
	if err := s.SaveXraySetting(`{"outbounds":[{"protocol":"freedom","tag":"candidate"}]}`); err == nil {
		t.Fatal("expected validation error")
	}
	stored, err := s.GetXrayConfigTemplate()
	if err != nil || stored != original {
		t.Fatal("failed validation changed the persisted template")
	}
	s.validateConfig = func(cfg *xray.Config) error {
		data, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if !strings.Contains(string(data), "9007199254740993") {
			t.Fatal("unknown numeric field lost precision")
		}
		var core conf.Config
		if err := json.Unmarshal(data, &core); err != nil {
			return err
		}
		_, err = core.Build()
		return err
	}
	legacy := `{"vendor":9007199254740993,"outbounds":[{"protocol":"freedom","settings":{"domainStrategy":"UseIPv4"}}]}`
	if err := s.SaveXraySetting(legacy); err != nil {
		t.Fatal(err)
	}
	stored, err = s.GetXrayConfigTemplate()
	if err != nil || !strings.Contains(stored, `"sockopt"`) || !strings.Contains(stored, "9007199254740993") {
		t.Fatal("normalized template was not persisted losslessly")
	}
}

func TestLegacyTemplateRepairPreservesConcurrentSave(t *testing.T) {
	setupSettingServiceTestDB(t)
	const original = `{"outbounds":[{"protocol":"freedom","tag":"old"}]}`
	const wrapper = `{"xraySetting":` + original + `}`
	const replacement = `{"outbounds":[{"protocol":"freedom","tag":"new"}]}`
	s := &XraySettingService{validateConfig: func(*xray.Config) error { return nil }}
	wasDirty := xrayTemplateDirty.Load()
	t.Cleanup(func() { xrayTemplateDirty.Store(wasDirty) })
	if err := s.saveSetting("xrayTemplateConfig", wrapper); err != nil {
		t.Fatal(err)
	}
	if got := s.RepairWrappedTemplate(wrapper); got != original {
		t.Fatalf("repair returned %q", got)
	}
	if got, err := s.GetXrayConfigTemplate(); err != nil || got != original {
		t.Fatal("repair did not persist the unwrapped template", err)
	}
	if err := s.UpdateXraySetting(replacement, ""); err != nil {
		t.Fatal(err)
	}
	revision := SettingsRevision()
	s.RepairWrappedTemplate(wrapper)
	if got, err := s.GetXrayConfigTemplate(); err != nil || got != replacement || SettingsRevision() != revision {
		t.Fatal("a stale read modified a newer template", err)
	}
}

func TestFreedomRuntimeProjectionPreservesStoredTemplate(t *testing.T) {
	setupSettingServiceTestDB(t)
	s := &XraySettingService{}
	s.validateConfig = func(cfg *xray.Config) error {
		wire, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if strings.Contains(string(wire), `"delay"`) || !strings.Contains(string(wire), `"blockDelay":1`) {
			t.Fatalf("staged and installed cores need the same block delay: %s", wire)
		}
		return nil
	}
	raw := `{"outbounds":[{"protocol":"freedom","settings":{"finalRules":[{"action":"allow","blockDelay":9},{"action":"block","delay":1}]}}]}`
	if err := s.SaveXraySetting(raw); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveXraySetting(strings.Replace(raw, `"blockDelay":9`, `"delay":9`, 1)); err == nil {
		t.Fatal("invalid allow rule was saved")
	}
	if stored, err := s.GetXrayConfigTemplate(); err != nil || stored != raw {
		t.Fatalf("stored template changed: %s, %v", stored, err)
	}
}
