package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestManifestValidate(t *testing.T) {
	valid := Manifest{
		ID: "echo", Name: "Echo", Version: "0.1.0",
		Capabilities: []string{"echo"}, Entry: "echo",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("合法 manifest 应通过: %v", err)
	}
	cases := map[string]Manifest{
		"bad id":        {ID: "Echo!", Name: "x", Version: "1", Capabilities: []string{"a"}, Entry: "e"},
		"empty name":    {ID: "echo", Version: "1", Capabilities: []string{"a"}, Entry: "e"},
		"empty version": {ID: "echo", Name: "x", Capabilities: []string{"a"}, Entry: "e"},
		"no capability": {ID: "echo", Name: "x", Version: "1", Entry: "e"},
		"dup capability": {ID: "echo", Name: "x", Version: "1",
			Capabilities: []string{"a", "a"}, Entry: "e"},
		"entry traversal": {ID: "echo", Name: "x", Version: "1",
			Capabilities: []string{"a"}, Entry: "../evil"},
		"entry absolute": {ID: "echo", Name: "x", Version: "1",
			Capabilities: []string{"a"}, Entry: "/bin/sh"},
		"bad arch": {ID: "echo", Name: "x", Version: "1",
			Capabilities: []string{"a"}, Entry: "e", Arch: "linux/amd64/extra"},
	}
	for name, mf := range cases {
		if err := mf.Validate(); err == nil {
			t.Errorf("%s: 应校验失败", name)
		}
	}
	if _, err := ParseManifest([]byte(`{"id":"echo"}`)); err == nil {
		t.Error("不完整 manifest 应解析失败")
	}
	// catalog 六条目自身合法；semantic-search 已发布可安装，其余为"即将推出"
	cat := Catalog()
	if len(cat) != 6 {
		t.Fatalf("catalog 应有 6 条，实际 %d", len(cat))
	}
	for _, mf := range cat {
		if mf.ID == "semantic-search" {
			if !mf.IsAvailable() {
				t.Errorf("catalog 条目 %s 应为 available=true", mf.ID)
			}
		} else if mf.IsAvailable() {
			t.Errorf("catalog 条目 %s 应为 available=false", mf.ID)
		}
		if err := mf.Validate(); err != nil {
			t.Errorf("catalog 条目 %s 不合法: %v", mf.ID, err)
		}
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipTraversal(t *testing.T) {
	m := NewManager(t.TempDir(), "")
	dest := t.TempDir()
	evil := makeZip(t, map[string]string{
		"manifest.json": `{"id":"echo","name":"x","version":"1","capabilities":["echo"],"entry":"echo"}`,
		"../evil.txt":   "pwned",
	})
	if err := m.extractZip(evil, dest); err == nil {
		t.Fatal("路径穿越 zip 应被拦截")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "evil.txt")); err == nil {
		t.Fatal("evil.txt 不应写到 dest 之外")
	}
	abs := makeZip(t, map[string]string{"/tmp/evil.txt": "pwned"})
	if err := m.extractZip(abs, dest); err == nil {
		t.Fatal("绝对路径 zip 应被拦截")
	}
	// 单顶层目录自动剥层
	nested := makeZip(t, map[string]string{
		"echo/manifest.json": `{"id":"echo","name":"x","version":"1","capabilities":["echo"],"entry":"echo"}`,
		"echo/echo":          "binary",
	})
	dest2 := t.TempDir()
	if err := m.extractZip(nested, dest2); err != nil {
		t.Fatalf("嵌套目录 zip 应可解压: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest2, "manifest.json")); err != nil {
		t.Fatalf("剥层后 manifest 应在根部: %v", err)
	}
}

// buildEchoPlugin 构建示例 echo 插件到临时包目录，返回包目录。
func buildEchoPlugin(t *testing.T) string {
	t.Helper()
	srcDir := filepath.Join("..", "plugins-example", "echo")
	pkgDir := t.TempDir()
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	entry := "echo"
	if runtime.GOOS == "windows" {
		entry = "echo.exe"
	}
	cmd := exec.Command(goBin, "build", "-o", filepath.Join(pkgDir, entry), ".")
	cmd.Dir = srcDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建 echo 插件失败: %v\n%s", err, out)
	}
	mf := Manifest{
		ID: "echo", Name: "Echo 示例插件", Version: "0.1.0",
		Capabilities: []string{"echo"}, Entry: entry, HealthPath: "/health",
	}
	data, _ := json.Marshal(mf)
	if err := os.WriteFile(filepath.Join(pkgDir, "manifest.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return pkgDir
}

func TestInstallStartForwardStopUninstall(t *testing.T) {
	pkgDir := buildEchoPlugin(t)
	dataDir := t.TempDir()
	m := NewManager(dataDir, "http://127.0.0.1:8080")
	m.StartHealthTimeout = 10 * time.Second
	defer m.Shutdown()
	ctx := context.Background()

	// 未装时转发/启动的明确错误码
	if _, err := m.Forward(ctx, "echo", "echo", []byte(`{}`)); err == nil ||
		!strings.Contains(err.Error(), "未安装") {
		t.Fatalf("未装转发应报未安装，实际 %v", err)
	} else if pe, ok := err.(*Error); !ok || pe.Code != CodePluginNotInstalled {
		t.Fatalf("错误码应为 %s，实际 %v", CodePluginNotInstalled, err)
	}
	if _, err := m.Start("echo"); err == nil {
		t.Fatal("未装启动应失败")
	}

	// local_path 安装
	st, err := m.Install(ctx, "echo", InstallRequest{LocalPath: pkgDir})
	if err != nil {
		t.Fatalf("安装失败: %v", err)
	}
	if !st.Installed || st.State != "installed" {
		t.Fatalf("安装后状态异常: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "state.json")); err != nil {
		t.Fatalf("state.json 应已持久化: %v", err)
	}
	// 新 Manager 实例应能从 state.json 恢复安装状态
	m2 := NewManager(dataDir, "")
	found := false
	for _, s := range m2.List() {
		if s.ID == "echo" && s.Installed {
			found = true
		}
	}
	if !found {
		t.Fatal("新实例未恢复 echo 安装状态")
	}
	// 目录六条目 + echo 共 7 条
	if got := len(m.List()); got != 7 {
		t.Fatalf("List 应为 7 条，实际 %d", got)
	}

	// 已装未运行转发报 plugin_not_running
	if _, err := m.Forward(ctx, "echo", "echo", []byte(`{}`)); err == nil {
		t.Fatal("未运行转发应失败")
	} else if pe, ok := err.(*Error); !ok || pe.Code != CodePluginNotRunning {
		t.Fatalf("错误码应为 %s，实际 %v", CodePluginNotRunning, err)
	}

	// 启动 + 健康 + 能力列表
	st, err = m.Start("echo")
	if err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	if !st.Running || !st.Healthy || st.Port == 0 {
		t.Fatalf("启动后状态异常: %+v", st)
	}
	if _, err := m.Start("echo"); err == nil {
		t.Fatal("重复启动应失败")
	}
	caps := m.Capabilities()
	if len(caps) != 1 || caps[0].PluginID != "echo" || caps[0].Capability != "echo" {
		t.Fatalf("Capabilities 异常: %+v", caps)
	}

	// 转发 echo
	res, err := m.Forward(ctx, "echo", "echo", []byte(`{"hello":"world"}`))
	if err != nil {
		t.Fatalf("转发失败: %v", err)
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(string(res.Body), `"hello":"world"`) {
		t.Fatalf("转发响应异常: %d %s", res.StatusCode, res.Body)
	}
	// 不存在的能力
	if _, err := m.Forward(ctx, "echo", "nope", []byte(`{}`)); err == nil {
		t.Fatal("不存在的能力应失败")
	} else if pe, ok := err.(*Error); !ok || pe.Code != CodeCapabilityNotFound {
		t.Fatalf("错误码应为 %s，实际 %v", CodeCapabilityNotFound, err)
	}
	// 运行中重装应被拒
	if _, err := m.Install(ctx, "echo", InstallRequest{LocalPath: pkgDir}); err == nil {
		t.Fatal("运行中重装应失败")
	}

	// 停止 + 卸载
	if err := m.Stop("echo"); err != nil {
		t.Fatalf("停止失败: %v", err)
	}
	if err := m.Stop("echo"); err == nil {
		t.Fatal("重复停止应失败")
	}
	if err := m.Uninstall("echo"); err != nil {
		t.Fatalf("卸载失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "echo")); !os.IsNotExist(err) {
		t.Fatal("卸载后插件目录应删除")
	}
	if err := m.Uninstall("echo"); err == nil {
		t.Fatal("重复卸载应失败")
	}
}

func TestInstallFromSourceURL(t *testing.T) {
	pkgDir := buildEchoPlugin(t)
	// 把包目录打成 zip 挂到 httptest
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries, _ := os.ReadDir(pkgDir)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(pkgDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		hdr := &zip.FileHeader{Name: e.Name(), Method: zip.Deflate}
		hdr.SetMode(0o755)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	m := NewManager(t.TempDir(), "")
	m.StartHealthTimeout = 10 * time.Second
	defer m.Shutdown()
	st, err := m.Install(context.Background(), "echo", InstallRequest{SourceURL: srv.URL + "/echo.zip"})
	if err != nil {
		t.Fatalf("source_url 安装失败: %v", err)
	}
	if !st.Installed {
		t.Fatalf("安装状态异常: %+v", st)
	}
	if _, err := m.Start("echo"); err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	res, err := m.Forward(context.Background(), "echo", "echo", []byte(`{"via":"url"}`))
	if err != nil || !strings.Contains(string(res.Body), `"via":"url"`) {
		t.Fatalf("转发异常: %v %s", err, res.Body)
	}

	// catalog 即将推出条目无来源安装应明确报错
	if _, err := m.Install(context.Background(), "ocr", InstallRequest{}); err == nil ||
		!strings.Contains(err.Error(), "即将推出") {
		t.Fatalf("即将推出条目应报错，实际 %v", err)
	}
	// id 不一致的包应被拒
	if _, err := m.Install(context.Background(), "ocr", InstallRequest{SourceURL: srv.URL + "/echo.zip"}); err == nil {
		t.Fatal("包 id 与请求 id 不一致应失败")
	}
}
