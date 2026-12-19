package utils

import (
	"testing"
	"time"
)

func TestAuthRateLimitLocksAfterFiveFailures(t *testing.T) {
	authLimiter = newSlidingWindowLimiter()
	ip, acc := "1.2.3.4", "alice"
	for i := 0; i < AuthFailureLimit-1; i++ {
		RecordAuthFailure(ip, acc)
		if locked, _ := CheckAuthRateLimit(ip, acc); locked {
			t.Fatalf("locked too early after %d failures", i+1)
		}
	}
	RecordAuthFailure(ip, acc)
	locked, retry := CheckAuthRateLimit(ip, acc)
	if !locked {
		t.Fatal("should be locked after 5 failures")
	}
	if retry <= 0 || retry > AuthFailureWindow {
		t.Fatalf("retry out of range: %v", retry)
	}
	// 其他账号同 IP 未达 IP 阈值，不受影响
	if locked, _ := CheckAuthRateLimit(ip, "bob"); locked {
		t.Fatal("other account should not be locked yet")
	}
	// 成功清零账号维度
	RecordAuthSuccess(ip, acc)
	if locked, _ := CheckAuthRateLimit(ip, acc); locked {
		t.Fatal("success should reset account counter")
	}
}

func TestAuthRateLimitIPSpraying(t *testing.T) {
	authLimiter = newSlidingWindowLimiter()
	ip := "5.6.7.8"
	for i := 0; i < AuthIPFailureLimit; i++ {
		RecordAuthFailure(ip, "user"+string(rune('a'+i%26))+string(rune('0'+i/26)))
	}
	if locked, _ := CheckAuthRateLimit(ip, "never-tried"); !locked {
		t.Fatal("IP dimension should lock after spraying many accounts")
	}
}

func TestSlidingWindowExpiry(t *testing.T) {
	l := newSlidingWindowLimiter()
	now := time.Now()
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		l.record("k", time.Minute, 10)
	}
	if blocked, _ := l.check("k", 3, time.Minute); !blocked {
		t.Fatal("should be blocked at limit")
	}
	now = now.Add(61 * time.Second)
	if blocked, _ := l.check("k", 3, time.Minute); blocked {
		t.Fatal("window should have slid past old entries")
	}
}

func TestUploadRateLimit(t *testing.T) {
	uploadLimiter = newSlidingWindowLimiter()
	cfg := &GroupConfig{LimitPerMinute: 2}
	if err := CheckRateLimit(42, cfg); err != nil {
		t.Fatal(err)
	}
	if err := CheckRateLimit(42, cfg); err != nil {
		t.Fatal(err)
	}
	if err := CheckRateLimit(42, cfg); err == nil {
		t.Fatal("third upload in a minute should be rejected")
	}
	// 其他用户不受影响；limit=0 不限
	if err := CheckRateLimit(43, cfg); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if err := CheckRateLimit(44, &GroupConfig{}); err != nil {
			t.Fatal("zero limits should mean unlimited")
		}
	}
	info := GetRateLimitInfo(42, cfg)
	if info["enabled"] != true {
		t.Fatal("info should report enabled")
	}
	if err := ResetRateLimit(42); err != nil {
		t.Fatal(err)
	}
	if err := CheckRateLimit(42, cfg); err != nil {
		t.Fatal("after reset should pass")
	}
}

func TestValidatePassword(t *testing.T) {
	if err := ValidatePassword("12345"); err == nil {
		t.Fatal("too short should fail")
	}
	if err := ValidatePassword("123456"); err != nil {
		t.Fatal(err)
	}
	long := make([]byte, 73)
	for i := range long {
		long[i] = 'a'
	}
	if err := ValidatePassword(string(long)); err == nil {
		t.Fatal("over 72 bytes should fail")
	}
	if _, err := HashPassword(string(long)); err == nil {
		t.Fatal("HashPassword should reject over 72 bytes")
	}
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "correct horse") || CheckPassword(hash, "wrong") {
		t.Fatal("password check mismatch")
	}
}
