package utils

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
)

func makePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestValidateImageContent(t *testing.T) {
	pngData := makePNG(t)
	if format, w, h, err := ValidateImageContent(pngData, ".png"); err != nil || format != "png" || w != 4 || h != 3 {
		t.Fatalf("png ok expected, got %s %dx%d %v", format, w, h, err)
	}
	// 内容与扩展名不一致
	if _, _, _, err := ValidateImageContent(pngData, ".jpg"); err == nil {
		t.Fatal("png renamed jpg should be rejected")
	}
	// HTML 改名 jpg
	if _, _, _, err := ValidateImageContent([]byte("<html><script>alert(1)</script>"), ".jpg"); err == nil {
		t.Fatal("html renamed jpg should be rejected")
	}
	// SVG 一律拒绝
	if _, _, _, err := ValidateImageContent([]byte(`<svg onload="alert(1)"></svg>`), ".svg"); err == nil {
		t.Fatal("svg should be rejected")
	}
	// 空文件
	if _, _, _, err := ValidateImageContent(nil, ".png"); err == nil {
		t.Fatal("empty should be rejected")
	}
	// 魔数对但解码失败（截断 png）
	if _, _, _, err := ValidateImageContent(pngData[:20], ".png"); err == nil {
		t.Fatal("truncated png should be rejected")
	}

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var jpgBuf, gifBuf, bmpBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ValidateImageContent(jpgBuf.Bytes(), ".jpeg"); err != nil {
		t.Fatalf("jpeg: %v", err)
	}
	if err := gif.Encode(&gifBuf, img, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ValidateImageContent(gifBuf.Bytes(), ".gif"); err != nil {
		t.Fatalf("gif: %v", err)
	}
	if err := bmp.Encode(&bmpBuf, img); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ValidateImageContent(bmpBuf.Bytes(), ".bmp"); err != nil {
		t.Fatalf("bmp: %v", err)
	}
}

func TestGenerateImageLinksEscaping(t *testing.T) {
	links := GenerateImageLinksWithConfig("2026/01/01/a b.png", `x"><script>alert(1)</script>`, &StrategyConfig{URL: "https://img.example.com/static"})
	if strings.Contains(links["html"], "<script>") {
		t.Fatalf("html link not escaped: %s", links["html"])
	}
	if !strings.Contains(links["url"], "a%20b.png") {
		t.Fatalf("url path not escaped: %s", links["url"])
	}
	if links["thumbnail_url"] != links["url"] {
		t.Fatalf("thumbnail_url should be real url, got %s", links["thumbnail_url"])
	}
	if strings.Contains(links["url"], "intplg") {
		t.Fatal("hardcoded dead domain remains")
	}
}

func TestNamingRules(t *testing.T) {
	// 路径规则防穿越
	p := GeneratePathFromRule("../../etc/{Y}", 1, "a.png")
	if strings.Contains(p, "..") || strings.HasPrefix(p, "/") {
		t.Fatalf("path traversal not sanitized: %s", p)
	}
	// 文件名规则占位符
	name := GenerateFileNameFromRule("{original}-{uid}", 7, "my photo.png", "png")
	if name != "my_photo-7.png" {
		t.Fatalf("unexpected filename: %s", name)
	}
	name = GenerateFileNameFromRule("", 1, "a.jpg", "jpg")
	if !strings.HasSuffix(name, ".jpg") || len(name) < 10 {
		t.Fatalf("uuid filename expected: %s", name)
	}
	name = GenerateFileNameFromRule("../evil", 1, "a.jpg", "jpg")
	if strings.Contains(name, "/") || strings.Contains(name, "..") {
		t.Fatalf("filename traversal not sanitized: %s", name)
	}
	if err := ValidateNamingRule("../x"); err == nil {
		t.Fatal("ValidateNamingRule should reject ..")
	}
	if err := ValidateNamingRule("{Y}/{m}/{d}"); err != nil {
		t.Fatalf("valid rule rejected: %v", err)
	}
}
