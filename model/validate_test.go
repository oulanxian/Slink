package model

import "testing"

func TestValidateGroupConfig(t *testing.T) {
	def := NewDefaultGroupConfig()
	if err := ValidateGroupConfig(&def); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
	bad := def
	bad.MaximumFileSize = 0
	if err := ValidateGroupConfig(&bad); err == nil {
		t.Fatal("MaximumFileSize=0 should be rejected")
	}
	bad = def
	bad.AcceptedFileSuffixes = []string{"jpg", "svg"}
	if err := ValidateGroupConfig(&bad); err == nil {
		t.Fatal("svg suffix should be rejected")
	}
	bad = def
	bad.PathNamingRule = "../{Y}"
	if err := ValidateGroupConfig(&bad); err == nil {
		t.Fatal("path rule with .. should be rejected")
	}
	if got := (&GroupConfig{MaximumFileSize: 0}).EffectiveMaximumFileSizeKB(); got != DefaultUploadFileSizeKB {
		t.Fatalf("effective size fallback: %d", got)
	}
	if got := (&GroupConfig{MaximumFileSize: 999999}).EffectiveMaximumFileSizeKB(); got != MaxUploadFileSizeKB {
		t.Fatalf("effective size cap: %d", got)
	}
}

func TestValidateShareParams(t *testing.T) {
	if err := ValidateShareParams(-1, 0); err == nil {
		t.Fatal("negative expires should be rejected")
	}
	if err := ValidateShareParams(0, -5); err == nil {
		t.Fatal("negative max_views should be rejected")
	}
	if err := ValidateShareParams(1<<40, 0); err == nil {
		t.Fatal("huge expires should be rejected (overflow)")
	}
	if _, err := ShareExpiry(24); err != nil {
		t.Fatalf("valid expiry: %v", err)
	}
}

func TestValidateDBIdentifier(t *testing.T) {
	for _, ok := range []string{"slink", "my_db-1", "db123"} {
		if err := ValidateDBIdentifier(ok); err != nil {
			t.Errorf("%s should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"db;DROP TABLE users", "db`x", "db name", "", "a/b", `db"x`} {
		if err := ValidateDBIdentifier(bad); err == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
	if err := ValidateCharset("utf8mb4; DROP"); err == nil {
		t.Fatal("bad charset should be rejected")
	}
}
