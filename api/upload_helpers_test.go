package api

import (
	"net"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0", "::1",
		"fe80::1", "fd00::1", "192.0.2.1", "198.18.0.1",
	}
	for _, s := range blocked {
		if !isBlockedIP(net.ParseIP(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if isBlockedIP(net.ParseIP(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

func TestFilenameFromRemoteURL(t *testing.T) {
	// CDN 签名链接带 query
	if got := filenameFromRemoteURL("https://cdn.example.com/a/b/photo.jpg?sign=abc&x=1", "image/jpeg", nil); got != "photo.jpg" {
		t.Fatalf("query string handling: %s", got)
	}
	if got := filenameFromRemoteURL("https://cdn.example.com/img?id=123", "image/png", nil); got != "img.png" {
		t.Fatalf("no ext fallback: %s", got)
	}
	if got := filenameFromRemoteURL("https://cdn.example.com/../../etc/passwd", "image/png", nil); got != "passwd.png" {
		t.Fatalf("traversal: %s", got)
	}
}

func TestIsAllowedImportZipPath(t *testing.T) {
	allowed := []string{"manifest.json", "database.sqlite", "config/database.json", "static/2026/01/01/a.jpg", "static/", "config/"}
	for _, p := range allowed {
		if !isAllowedImportZipPath(p) {
			t.Errorf("%s should be allowed", p)
		}
	}
	denied := []string{"../etc/passwd", "config/../../etc/passwd", "/etc/passwd", `config\database.json`, "C:/windows/x", "evil.sh", "", "static/../config/database.json"}
	for _, p := range denied {
		if isAllowedImportZipPath(p) {
			t.Errorf("%s should be denied", p)
		}
	}
}

func TestSafeRestoreSQLitePath(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	// 包内任意绝对路径应被映射到当前目录下，不能覆盖系统文件
	got, err := safeRestoreSQLitePath("/etc/cron.d/evil.db", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != cwd+"/evil.db" {
		t.Fatalf("arbitrary path not remapped: %s", got)
	}
	// 非数据库扩展名拒绝
	if _, err := safeRestoreSQLitePath("/tmp/x.sh", nil); err == nil {
		t.Fatal("non-db extension should be rejected")
	}
	// 相对路径在 cwd 内原样
	got, err = safeRestoreSQLitePath("data/data.db", nil)
	if err != nil || got != cwd+"/data/data.db" {
		t.Fatalf("relative path: %s %v", got, err)
	}
}
