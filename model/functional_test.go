package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func functionalDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Config{}, &UploadPolicyGroup{}, &GlobalUploadPolicy{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// 站点信息等未种子化键保存应 upsert 落库，字符串配置可清空，
// 容量双键互相同步。
func TestUpdateConfigsUpsertClearAndCapacitySync(t *testing.T) {
	db := functionalDB(t)
	if err := InitDefaultConfigs(db); err != nil {
		t.Fatal(err)
	}
	// 种子应含站点信息键
	for _, key := range []string{"app_name", "site_description", "site_notice", "icp_no"} {
		if _, err := GetConfigValue(db, key); err != nil {
			t.Fatalf("seed missing %s: %v", key, err)
		}
		if !PublicConfigKeys[key] {
			t.Fatalf("%s should be public", key)
		}
	}
	if err := UpdateConfigs(db, []Config{
		{ConfigKey: "app_name", Value: "我的图床"},
		{ConfigKey: "antihotlink_domains", Value: "example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetConfigValue(db, "app_name"); v != "我的图床" {
		t.Fatalf("app_name not saved: %q", v)
	}
	// 清空字符串
	if err := UpdateConfigs(db, []Config{{ConfigKey: "antihotlink_domains", Value: ""}}); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetConfigValue(db, "antihotlink_domains"); v != "" {
		t.Fatalf("antihotlink_domains not cleared: %q", v)
	}
	// 全新键 upsert
	if err := UpdateConfigs(db, []Config{{ConfigKey: "brand_new_key", Value: "x"}}); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetConfigValue(db, "brand_new_key"); v != "x" {
		t.Fatalf("upsert failed: %q", v)
	}
	// 容量同步：改字节同步 GB
	if err := UpdateConfigs(db, []Config{{ConfigKey: "user_initial_capacity", Value: "2147483648"}}); err != nil {
		t.Fatal(err)
	}
	if v, _ := GetConfigValue(db, "default_storage_gb"); v != "2" {
		t.Fatalf("default_storage_gb not synced: %q", v)
	}
	// 改 GB 同步字节
	if err := UpdateConfigs(db, []Config{{ConfigKey: "default_storage_gb", Value: "3"}}); err != nil {
		t.Fatal(err)
	}
	if got := GetDefaultUserCapacityBytes(db); got != 3*1024*1024*1024 {
		t.Fatalf("capacity not synced from GB: %d", got)
	}
}

// 管理员改过默认策略组后，启动迁移不能用旧单例表回滚。
func TestMigrateLegacyUploadPolicyNoRollback(t *testing.T) {
	db := functionalDB(t)
	if err := InitDefaultUploadPolicyGroup(db); err != nil {
		t.Fatal(err)
	}
	// 旧单例表里有一份不同的策略
	legacy := NewDefaultGroupConfig()
	legacy.MaximumFileSize = 999
	if err := SaveGlobalUploadPolicyFromGroupConfig(db, &legacy); err != nil {
		t.Fatal(err)
	}
	// 默认组仍是种子时允许迁移
	if err := MigrateLegacyUploadPolicy(db); err != nil {
		t.Fatal(err)
	}
	pg, _ := GetDefaultUploadPolicyGroup(db)
	if pg.MaximumFileSize != 999 {
		t.Fatalf("legacy migration should apply to untouched seed, got %d", pg.MaximumFileSize)
	}
	// 管理员改过默认组后，重启迁移不得回滚
	cfg := pg.ToGroupConfig()
	cfg.MaximumFileSize = 2048
	pg.SetGroupConfig(cfg)
	if err := UpdateUploadPolicyGroup(db, pg); err != nil {
		t.Fatal(err)
	}
	if err := MigrateLegacyUploadPolicy(db); err != nil {
		t.Fatal(err)
	}
	pg, _ = GetDefaultUploadPolicyGroup(db)
	if pg.MaximumFileSize != 2048 {
		t.Fatalf("admin edit rolled back by legacy migration: %d", pg.MaximumFileSize)
	}
}

func TestWatermarkDefaultsUsable(t *testing.T) {
	def := NewDefaultGroupConfig()
	font := def.WatermarkConfigs.Drivers.Font
	if font.Font != "" {
		t.Fatalf("default watermark font should be empty (system font), got %q", font.Font)
	}
	if font.Text == "" || font.Text == "image.darkmagic.site" {
		t.Fatalf("default watermark text unusable: %q", font.Text)
	}
	// 存量旧默认值读时清理
	wc := &WatermarkConfig{Drivers: &WatermarkDrivers{Font: &WatermarkFontDriver{Font: "2.ttf", Text: "image.darkmagic.site"}}}
	SanitizeLegacyWatermarkDefaults(wc)
	if wc.Drivers.Font.Font != "" || wc.Drivers.Font.Text != "Slink" {
		t.Fatalf("legacy watermark not sanitized: %+v", wc.Drivers.Font)
	}
	// 用户自定义不被清理
	wc2 := &WatermarkConfig{Drivers: &WatermarkDrivers{Font: &WatermarkFontDriver{Font: "my.ttf", Text: "hello"}}}
	SanitizeLegacyWatermarkDefaults(wc2)
	if wc2.Drivers.Font.Font != "my.ttf" || wc2.Drivers.Font.Text != "hello" {
		t.Fatalf("custom watermark altered: %+v", wc2.Drivers.Font)
	}
}

func TestPastedActionConvention(t *testing.T) {
	if PASTED_ACTION_DIRECT_UPLOAD != 1 || PASTED_ACTION_WAIT_UPLOAD != 0 {
		t.Fatal("pasted_action convention must be 1=direct, 0=wait (frontend labels)")
	}
	if GetDefaultUserConfig().PastedAction != PASTED_ACTION_DIRECT_UPLOAD {
		t.Fatal("new user default should be direct upload")
	}
}
