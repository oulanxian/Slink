package model

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestFilterPublicConfigs(t *testing.T) {
	configs := []Config{
		{ConfigKey: "enable_register", Value: "false"},
		{ConfigKey: "mail", Value: `{"smtp_password":"secret"}`},
		{ConfigKey: "antihotlink_domains", Value: "example.com"},
		{ConfigKey: "default_storage_gb", Value: "5"},
		{ConfigKey: "upload_policy", Value: "{}"},
	}
	out := FilterPublicConfigs(configs)
	if len(out) != 2 {
		t.Fatalf("expected 2 public configs, got %d: %+v", len(out), out)
	}
	for _, c := range out {
		if c.ConfigKey == "mail" || c.ConfigKey == "antihotlink_domains" {
			t.Fatalf("sensitive config leaked: %s", c.ConfigKey)
		}
	}
}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&User{}, &PersonalAccessToken{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestPATStoredAsHashAndLegacyUpgrade(t *testing.T) {
	db := testDB(t)
	user := User{Email: "alice", Password: "x", Name: "alice", Configs: "{}"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	// 新 token：落库只有哈希
	plain := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	tok := &PersonalAccessToken{ApiName: "cli", UserID: user.ID, Username: "alice", Token: plain}
	if err := CreatePersonalAccessToken(db, tok); err != nil {
		t.Fatal(err)
	}
	var stored PersonalAccessToken
	db.First(&stored, tok.ID)
	if stored.Token != "" {
		t.Fatal("plaintext token stored in DB")
	}
	if stored.TokenHash != HashPersonalAccessToken(plain) {
		t.Fatal("token hash mismatch")
	}
	got, err := GetPersonalAccessTokenByToken(db, plain)
	if err != nil || got.UserID != user.ID {
		t.Fatalf("hash lookup failed: %v %+v", err, got)
	}

	// 旧版明文记录：校验时自动升级并绑定 user_id
	legacyPlain := "legacy-plain-token-value"
	legacy := &PersonalAccessToken{ApiName: "old", Username: "alice", Token: legacyPlain}
	// 绕过 CreatePersonalAccessToken 的哈希转换，模拟旧数据
	if err := db.Create(legacy).Error; err != nil {
		t.Fatal(err)
	}
	got, err = GetPersonalAccessTokenByToken(db, legacyPlain)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != user.ID {
		t.Fatal("legacy token not bound to user_id")
	}
	var upgraded PersonalAccessToken
	db.First(&upgraded, legacy.ID)
	if upgraded.Token != "" || upgraded.TokenHash != HashPersonalAccessToken(legacyPlain) {
		t.Fatal("legacy token not upgraded to hash")
	}

	// 过期 token 拒绝
	past := time.Now().Add(-time.Hour)
	expired := &PersonalAccessToken{ApiName: "exp", UserID: user.ID, Username: "alice", Token: "expired-token", ExpiresAt: &past}
	if err := CreatePersonalAccessToken(db, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := GetPersonalAccessTokenByToken(db, "expired-token"); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestCheckInitStatusByAdminInDB(t *testing.T) {
	db := testDB(t)
	old := DB
	DB = db
	defer func() { DB = old }()

	// 无管理员且无 init.json（测试工作目录为 model/）→ 未初始化
	status, err := CheckInitStatus()
	if err != nil {
		t.Fatal(err)
	}
	if status.IsInitialized {
		t.Fatal("should not be initialized without admin")
	}

	admin := User{Email: "root", Password: "x", Name: "root", IsAdmin: 1, Configs: "{}"}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	// init.json 不存在也应判定已初始化，且不泄露账号名
	status, err = CheckInitStatus()
	if err != nil {
		t.Fatal(err)
	}
	if !status.IsInitialized {
		t.Fatal("admin in DB should mean initialized even without init.json")
	}
	if status.AdminAccount != "" || status.AdminEmail != "" {
		t.Fatal("init status must not leak admin account")
	}
}

func TestUpdateUserPasswordBumpsTokenVersion(t *testing.T) {
	db := testDB(t)
	user := User{Email: "bob", Password: "hash1", Name: "bob", Configs: "{}"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	// 只改名字不吊销
	user.Name = "bobby"
	if err := UpdateUser(db, &user); err != nil {
		t.Fatal(err)
	}
	if user.TokenVersion != 0 {
		t.Fatal("name change should not bump token version")
	}
	// 改密码吊销
	user.Password = "hash2"
	if err := UpdateUser(db, &user); err != nil {
		t.Fatal(err)
	}
	if user.TokenVersion != 1 || user.PasswordChangedAt == nil {
		t.Fatalf("password change should bump version, got %d", user.TokenVersion)
	}
	// 过期结构体 Save 不能回滚版本号
	stale := user
	stale.TokenVersion = 0
	stale.Name = "bob2"
	if err := UpdateUser(db, &stale); err != nil {
		t.Fatal(err)
	}
	var stored User
	db.First(&stored, user.ID)
	if stored.TokenVersion != 1 {
		t.Fatalf("token version rolled back to %d", stored.TokenVersion)
	}
}
