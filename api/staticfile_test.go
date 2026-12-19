package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveStaticPath(t *testing.T) {
	root := t.TempDir()
	staticDir := filepath.Join(root, "static")
	if err := os.MkdirAll(filepath.Join(staticDir, "2026", "01"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(staticDir, "2026", "01", "a.jpg")
	if err := os.WriteFile(img, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secret, []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 正常文件
	got, err := resolveStaticPath(staticDir, "/2026/01/a.jpg")
	if err != nil || got == "" {
		t.Fatalf("normal path failed: %v", err)
	}
	// 目录拒绝（不列目录）
	if _, err := resolveStaticPath(staticDir, "/2026/01"); err == nil {
		t.Fatal("directory request should be rejected")
	}
	if _, err := resolveStaticPath(staticDir, "/"); err == nil {
		t.Fatal("root directory request should be rejected")
	}
	// 路径穿越
	for _, p := range []string{"/../secret.txt", "/2026/../../secret.txt", "/..%2fsecret.txt"} {
		if _, err := resolveStaticPath(staticDir, p); err == nil {
			t.Fatalf("traversal %q should be rejected", p)
		}
	}
	// 不存在
	if _, err := resolveStaticPath(staticDir, "/nope.jpg"); err == nil {
		t.Fatal("missing file should error")
	}
	// 符号链接穿透到 static 之外
	link := filepath.Join(staticDir, "link.txt")
	if err := os.Symlink(secret, link); err == nil {
		if _, err := resolveStaticPath(staticDir, "/link.txt"); err == nil {
			t.Fatal("symlink escaping static root should be rejected")
		}
	}
}
