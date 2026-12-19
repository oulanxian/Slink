package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"Slink/model"
	"Slink/utils"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupShareDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Share{}, &model.Images{}, &model.Strategies{}); err != nil {
		t.Fatal(err)
	}
	hash, err := utils.HashPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	share := model.Share{UserID: 1, ImageID: 1, ShareCode: "abc123", Password: hash, IsActive: true}
	if err := db.Create(&share).Error; err != nil {
		t.Fatal(err)
	}
	old := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = old })
}

func callGetShare(body string) (int, map[string]interface{}) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/share/abc123", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "code", Value: "abc123"}}
	GetShare(c)
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// 无密码访问带密码分享：明确 password_required、不用 401、不耗失败次数；
// 密码错误：403 + password_incorrect，不用 401。
func TestGetSharePasswordRequired(t *testing.T) {
	setupShareDB(t)
	for i := 0; i < 6; i++ {
		code, out := callGetShare(`{}`)
		if code == http.StatusUnauthorized {
			t.Fatal("empty password must not return 401")
		}
		if code != http.StatusBadRequest || out["code"] != "password_required" {
			t.Fatalf("expected 400 password_required, got %d %+v", code, out)
		}
		data, _ := out["data"].(map[string]interface{})
		if data["password_required"] != true {
			t.Fatalf("data.password_required missing: %+v", out)
		}
	}
	// 空密码访问多次后，错误密码仍应是 403 而非被限流 429
	code, out := callGetShare(`{"password":"wrong"}`)
	if code != http.StatusForbidden || out["code"] != "password_incorrect" {
		t.Fatalf("expected 403 password_incorrect, got %d %+v", code, out)
	}
}

func TestRewriteLoopbackStrategyURL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mk := func(host, proto string) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "http://"+host+"/api/image/list", nil)
		c.Request.Host = host
		if proto != "" {
			c.Request.Header.Set("X-Forwarded-Proto", proto)
		}
		return c
	}
	cases := []struct {
		host, proto, raw string
		local            bool
		want             string
	}{
		{"img.example.com", "https", "http://127.0.0.1:8080/static", true, "https://img.example.com/static"},
		{"1.2.3.4:8080", "", "http://localhost:8080/static", true, "http://1.2.3.4:8080/static"},
		{"img.example.com", "", "", true, "http://img.example.com/static"},
		{"img.example.com", "", "https://cdn.example.com/static", true, "https://cdn.example.com/static"},
		{"img.example.com", "", "http://127.0.0.1:8080/static", false, "http://127.0.0.1:8080/static"},
		{"evil.com@x", "", "http://127.0.0.1:8080/static", true, "/static"},
	}
	for _, tc := range cases {
		got := rewriteLoopbackStrategyURL(mk(tc.host, tc.proto), tc.raw, tc.local)
		if got != tc.want {
			t.Fatalf("host=%s raw=%q local=%v: got %q want %q", tc.host, tc.raw, tc.local, got, tc.want)
		}
	}
}

// 策略保存时请求未携带的字段保留原值，显式携带的零值尊重。
func TestMergeGroupConfigPreservesAbsentFields(t *testing.T) {
	format := "webp"
	existing := &model.GroupConfig{
		MaximumFileSize:            15120,
		ImageSaveFormat:            &format,
		ImageSaveQuality:           80,
		IsEnableOriginalProtection: 1,
		ImageCacheTTL:              3600,
		LimitPerMinute:             10,
		AcceptedFileSuffixes:       []string{"jpg", "png"},
	}
	cfg, err := mergeGroupConfig(existing, json.RawMessage(`{"maximum_file_size":2048}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaximumFileSize != 2048 {
		t.Fatalf("explicit field not applied: %d", cfg.MaximumFileSize)
	}
	if cfg.ImageSaveFormat == nil || *cfg.ImageSaveFormat != "webp" || cfg.ImageSaveQuality != 80 ||
		cfg.IsEnableOriginalProtection != 1 || cfg.ImageCacheTTL != 3600 || cfg.LimitPerMinute != 10 {
		t.Fatalf("absent fields cleared: %+v", cfg)
	}
	cfg, err = mergeGroupConfig(existing, json.RawMessage(`{"image_save_quality":0,"limit_per_minute":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ImageSaveQuality != 0 || cfg.LimitPerMinute != 0 {
		t.Fatalf("explicit zero not respected: %+v", cfg)
	}
}
