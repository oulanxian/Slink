package middleware

import (
	"Slink/model"
	"Slink/utils"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestRefererHostAllowed(t *testing.T) {
	allowed := []string{"example.com"}
	cases := []struct {
		referer string
		want    bool
	}{
		{"https://example.com/page", true},
		{"https://www.example.com/page", true},
		{"https://deep.sub.example.com/", true},
		{"https://example.com:8080/", true},
		{"https://example.com.evil.com/", false}, // 旧 Contains 实现会被绕过
		{"https://evil.com/?example.com", false}, // 旧 Contains 实现会被绕过
		{"https://evil-example.com/", false},
		{"https://notexample.com/", false},
		{"not a url", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := RefererHostAllowed(tc.referer, allowed); got != tc.want {
			t.Errorf("RefererHostAllowed(%q) = %v, want %v", tc.referer, got, tc.want)
		}
	}
	// 配置项归一化：带协议/端口/通配符
	if !RefererHostAllowed("https://img.example.com/x", []string{"https://example.com:443/path"}) {
		t.Error("normalized domain should match")
	}
	if !RefererHostAllowed("https://img.example.com/x", []string{"*.example.com"}) {
		t.Error("wildcard config should match subdomain")
	}
	// 空白名单 fail-closed
	if RefererHostAllowed("https://example.com/", nil) {
		t.Error("empty whitelist must deny")
	}
}

func TestCheckRefererEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/static/x.jpg", nil)
	if !CheckReferer(c, []string{"example.com"}, true) {
		t.Error("empty referer allowed when allowEmpty=true")
	}
	if CheckReferer(c, []string{"example.com"}, false) {
		t.Error("empty referer denied when allowEmpty=false")
	}
	if CheckReferer(c, nil, false) {
		t.Error("empty whitelist + no referer + allowEmpty=false must deny")
	}
}

func TestJWTSecretFailClosed(t *testing.T) {
	t.Setenv("SLINK_JWT_SECRET", "short")
	if err := ValidateJWTSecret(); err == nil {
		t.Fatal("short secret should fail validation")
	}
	if _, err := GenerateTokenWithVersion(1, "a", 0); err == nil {
		t.Fatal("signing with short secret should fail")
	}
	t.Setenv("SLINK_JWT_SECRET", "")
	if err := ValidateJWTSecret(); err == nil {
		t.Fatal("empty secret should fail validation")
	}
}

func TestJWTTokenVersionClaim(t *testing.T) {
	t.Setenv("SLINK_JWT_SECRET", strings.Repeat("s", 48))
	token, err := GenerateTokenWithVersion(7, "alice", 3)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := ParseToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if claims.UserID != 7 || claims.TokenVersion != 3 {
		t.Fatalf("claims mismatch: %+v", claims)
	}
	// 篡改签名应失败
	if _, err := ParseToken(token + "x"); err == nil {
		t.Fatal("tampered token should fail")
	}
}

func TestStaticSignature(t *testing.T) {
	t.Setenv("SLINK_JWT_SECRET", strings.Repeat("k", 48))
	query, err := SignStaticPath("2026/01/01/abc.jpg", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(query, "&")
	exp := strings.TrimPrefix(parts[0], "exp=")
	sig := strings.TrimPrefix(parts[1], "sig=")
	if !VerifyStaticSignature("2026/01/01/abc.jpg", exp, sig) {
		t.Fatal("valid signature rejected")
	}
	if !VerifyStaticSignature("static/2026/01/01/abc.jpg", exp, sig) {
		t.Fatal("static/ prefix variant should verify")
	}
	if VerifyStaticSignature("2026/01/01/other.jpg", exp, sig) {
		t.Fatal("signature for other path accepted")
	}
	if VerifyStaticSignature("2026/01/01/abc.jpg", exp, strings.Repeat("0", 64)) {
		t.Fatal("forged signature accepted")
	}
	// 过期签名
	expiredQuery, _ := SignStaticPath("2026/01/01/abc.jpg", -time.Hour)
	ep := strings.Split(expiredQuery, "&")
	if VerifyStaticSignature("2026/01/01/abc.jpg", strings.TrimPrefix(ep[0], "exp="), strings.TrimPrefix(ep[1], "sig=")) {
		t.Fatal("expired signature accepted")
	}
}

func TestRequireOldPasswordForChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	hash, _ := utils.HashPassword("old-password")
	user := model.User{Email: "carol", Password: hash, Name: "carol", Configs: "{}"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	oldDB := model.DB
	model.DB = db
	defer func() { model.DB = oldDB }()

	run := func(body string) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/api/user/info", strings.NewReader(body))
		c.Set("userID", user.ID)
		RequireOldPasswordForChange()(c)
		if c.IsAborted() {
			return w.Code
		}
		return http.StatusOK
	}
	if code := run(`{"name":"x"}`); code != http.StatusOK {
		t.Fatalf("non-password update should pass, got %d", code)
	}
	if code := run(`{"password":"new-password"}`); code != http.StatusBadRequest {
		t.Fatalf("missing old password should 400, got %d", code)
	}
	if code := run(`{"password":"new-password","old_password":"wrong"}`); code != http.StatusUnauthorized {
		t.Fatalf("wrong old password should 401, got %d", code)
	}
	if code := run(`{"password":"123","old_password":"old-password"}`); code != http.StatusBadRequest {
		t.Fatalf("short new password should 400, got %d", code)
	}
	if code := run(`{"password":"new-password","old_password":"old-password"}`); code != http.StatusOK {
		t.Fatalf("correct old password should pass, got %d", code)
	}
}
