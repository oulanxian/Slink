package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// InstallRequest 是安装来源，二选一：SourceURL 下载 zip 包，或 LocalPath 本地目录/zip。
// 两者都空时回退 catalog 条目的 download_url（无则报错，含"即将推出"条目）。
type InstallRequest struct {
	SourceURL string `json:"source_url"`
	LocalPath string `json:"local_path"`
}

const (
	maxZipEntries = 100000
)

// Install 安装（或覆盖升级）一个插件。运行中的插件须先停止。
// 安全取舍：安装接口仅管理员可用，能装插件即能执行任意代码——这是插件机制的
// 固有权限边界，与"管理员可部署服务"等价；因此不做签名校验（骨架阶段），
// 但包内容仍做路径穿越/符号链接/zip bomb 防护，避免误装恶意包时殃及核心目录外文件。
func (m *Manager) Install(ctx context.Context, id string, req InstallRequest) (Status, error) {
	if !idPattern.MatchString(id) {
		return Status{}, errf(CodePluginNotFound, "插件 id 不合法: %q", id)
	}
	source := strings.TrimSpace(req.SourceURL)
	local := strings.TrimSpace(req.LocalPath)
	sourceDesc := ""
	switch {
	case source != "":
		sourceDesc = "source_url"
	case local != "":
		sourceDesc = "local_path"
	default:
		if bundled := m.bundledSourceDir(id); bundled != "" {
			local = bundled
			sourceDesc = "bundled"
		} else if entry, ok := CatalogEntry(id); ok && entry.DownloadURL != "" {
			source = entry.DownloadURL
			sourceDesc = "catalog"
		} else if _, ok := CatalogEntry(id); ok {
			return Status{}, errf(CodeInstallFailed, "插件 %s 尚无官方下载地址，安装须提供 source_url 或 local_path", id)
		} else {
			return Status{}, errf(CodePluginNotFound, "插件 %s 不在内置目录中，安装须提供 source_url 或 local_path", id)
		}
	}

	m.mu.Lock()
	m.ensureLoadedLocked()
	if p, ok := m.running[id]; ok && !p.exited() {
		m.mu.Unlock()
		return Status{}, errf(CodeAlreadyRunning, "插件 %s 正在运行，请先停止再重新安装", id)
	}
	m.mu.Unlock()

	if err := os.MkdirAll(m.pluginsDir(), 0o755); err != nil {
		return Status{}, errf(CodeInstallFailed, "创建插件目录失败: %v", err)
	}
	tmpDir, err := os.MkdirTemp(m.pluginsDir(), ".tmp-install-*")
	if err != nil {
		return Status{}, errf(CodeInstallFailed, "创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	if source != "" {
		data, err := m.downloadPackage(ctx, source)
		if err != nil {
			return Status{}, err
		}
		if err := m.extractZip(data, tmpDir); err != nil {
			return Status{}, err
		}
	} else {
		if err := m.stageLocalPath(local, tmpDir); err != nil {
			return Status{}, err
		}
	}

	mf, err := readManifestDir(tmpDir)
	if err != nil {
		return Status{}, err
	}
	if mf.ID != id {
		return Status{}, errf(CodeInvalidManifest, "插件包 id %q 与请求 id %q 不一致", mf.ID, id)
	}
	if !mf.CompatibleArch() {
		return Status{}, errf(CodeArchMismatch, "插件 %s 架构 %q 与当前机器不兼容", id, mf.Arch)
	}
	entryPath := filepath.Join(tmpDir, filepath.FromSlash(mf.Entry))
	info, err := os.Stat(entryPath)
	if err != nil || info.IsDir() {
		return Status{}, errf(CodeInvalidManifest, "插件 entry %q 在包内不存在", mf.Entry)
	}
	_ = os.Chmod(entryPath, 0o755)

	// 原子落位：旧目录先挪走，新目录 rename 进来，失败回滚。
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.running[id]; ok && !p.exited() {
		return Status{}, errf(CodeAlreadyRunning, "插件 %s 正在运行，请先停止再重新安装", id)
	}
	dest := m.pluginDir(id)
	backup := ""
	if _, err := os.Stat(dest); err == nil {
		backup = dest + ".old-" + fmt.Sprint(time.Now().UnixNano())
		if err := os.Rename(dest, backup); err != nil {
			return Status{}, errf(CodeInstallFailed, "备份旧插件目录失败: %v", err)
		}
	}
	if err := os.Rename(tmpDir, dest); err != nil {
		if backup != "" {
			_ = os.Rename(backup, dest)
		}
		return Status{}, errf(CodeInstallFailed, "安装落位失败: %v", err)
	}
	// 保留插件私有数据与日志（升级不丢数据）：从备份目录搬回 data/。
	if backup != "" {
		if _, err := os.Stat(filepath.Join(backup, "data")); err == nil {
			_ = os.RemoveAll(filepath.Join(dest, "data"))
			_ = os.Rename(filepath.Join(backup, "data"), filepath.Join(dest, "data"))
		}
		_ = os.RemoveAll(backup)
	}
	_ = os.MkdirAll(filepath.Join(dest, "data"), 0o755)
	_ = os.MkdirAll(filepath.Join(dest, "logs"), 0o755)
	delete(m.running, id)
	m.installed[id] = InstalledRecord{Manifest: mf, Source: sourceDesc, InstalledAt: time.Now()}
	if err := m.saveStateLocked(); err != nil {
		return Status{}, errf(CodeInstallFailed, "保存安装状态失败: %v", err)
	}
	return m.statusFor(mf, m.installed, m.running), nil
}

// Uninstall 卸载插件：停进程、删目录、更新状态。
func (m *Manager) Uninstall(id string) error {
	m.mu.Lock()
	m.ensureLoadedLocked()
	if _, ok := m.installed[id]; !ok {
		m.mu.Unlock()
		return errf(CodePluginNotInstalled, "插件 %s 未安装", id)
	}
	m.mu.Unlock()

	_ = m.Stop(id) // 未运行也无妨

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.RemoveAll(m.pluginDir(id)); err != nil {
		return errf(CodeInstallFailed, "删除插件目录失败: %v", err)
	}
	delete(m.installed, id)
	delete(m.running, id)
	return m.saveStateLocked()
}

// downloadPackage 下载 zip 包并限大小。仅 http/https。
// 注：接口管理员限定，管理员本就能用 local_path 装任意代码，故不对内网地址做 SSRF 拦截；
// 若将来开放给非管理员或自动更新，必须在此加私网拦截与签名校验。
func (m *Manager) downloadPackage(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errf(CodeInstallFailed, "source_url 须为 http/https 地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errf(CodeInstallFailed, "构造下载请求失败: %v", err)
	}
	client := m.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errf(CodeInstallFailed, "下载插件包失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errf(CodeInstallFailed, "下载插件包失败: HTTP %d", resp.StatusCode)
	}
	limit := m.MaxPackageBytes
	if limit <= 0 {
		limit = 4 << 30
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errf(CodeInstallFailed, "读取插件包失败: %v", err)
	}
	if int64(len(data)) > limit {
		return nil, errf(CodePackageTooLarge, "插件包超过大小上限 %d 字节", limit)
	}
	return data, nil
}

// extractZip 解压到 dest：防路径穿越、拒绝符号链接、限制条目数与解压总大小。
// 若 zip 内所有文件都在同一个顶层目录下且 manifest 在其中，自动剥掉该层。
func (m *Manager) extractZip(data []byte, dest string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return errf(CodeInstallFailed, "插件包不是有效的 zip: %v", err)
	}
	if len(zr.File) > maxZipEntries {
		return errf(CodePackageTooLarge, "插件包文件数过多")
	}
	prefix := commonTopDir(zr)
	limit := m.MaxUncompressedBytes
	if limit <= 0 {
		limit = 8 << 30
	}
	var total int64
	for _, f := range zr.File {
		name := strings.TrimPrefix(f.Name, prefix)
		if name == "" {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return errf(CodeInstallFailed, "插件包内不允许符号链接: %q", f.Name)
		}
		if err := validateRelativePath(name); err != nil {
			return errf(CodeInstallFailed, "插件包内路径不合法: %v", err)
		}
		target := filepath.Join(dest, filepath.FromSlash(path.Clean(name)))
		if !strings.HasPrefix(target, filepath.Clean(dest)+string(os.PathSeparator)) {
			return errf(CodeInstallFailed, "插件包内路径穿越: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return errf(CodeInstallFailed, "解压失败: %v", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return errf(CodeInstallFailed, "解压失败: %v", err)
		}
		rc, err := f.Open()
		if err != nil {
			return errf(CodeInstallFailed, "解压失败: %v", err)
		}
		perm := f.Mode().Perm()
		if perm == 0 {
			perm = 0o644
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
		if err != nil {
			rc.Close()
			return errf(CodeInstallFailed, "解压失败: %v", err)
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, limit-total+1))
		rc.Close()
		out.Close()
		if copyErr != nil {
			return errf(CodeInstallFailed, "解压失败: %v", copyErr)
		}
		total += written
		if total > limit {
			return errf(CodePackageTooLarge, "插件包解压后超过大小上限 %d 字节", limit)
		}
	}
	return nil
}

// commonTopDir 若 manifest.json 只在某个顶层目录内，返回该目录前缀（如 "echo/"）。
func commonTopDir(zr *zip.Reader) string {
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			return ""
		}
	}
	prefix := ""
	for _, f := range zr.File {
		parts := strings.SplitN(f.Name, "/", 2)
		if len(parts) != 2 {
			return ""
		}
		if prefix == "" {
			prefix = parts[0] + "/"
		} else if prefix != parts[0]+"/" {
			return ""
		}
	}
	if prefix == "" {
		return ""
	}
	for _, f := range zr.File {
		if f.Name == prefix+"manifest.json" {
			return prefix
		}
	}
	return ""
}

// stageLocalPath 把本地目录或 zip 暂存到 tmpDir。目录复制拒绝符号链接。
func (m *Manager) stageLocalPath(localPath, tmpDir string) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return errf(CodeInstallFailed, "local_path 不存在: %v", err)
	}
	if !info.IsDir() {
		if info.Size() > m.MaxPackageBytes && m.MaxPackageBytes > 0 {
			return errf(CodePackageTooLarge, "插件包超过大小上限 %d 字节", m.MaxPackageBytes)
		}
		data, err := os.ReadFile(localPath)
		if err != nil {
			return errf(CodeInstallFailed, "读取 local_path 失败: %v", err)
		}
		return m.extractZip(data, tmpDir)
	}
	limit := m.MaxUncompressedBytes
	if limit <= 0 {
		limit = 8 << 30
	}
	var total int64
	return filepath.Walk(localPath, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(localPath, p)
		if err != nil || rel == "." {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return errf(CodeInstallFailed, "插件目录内不允许符号链接: %q", rel)
		}
		target := filepath.Join(tmpDir, rel)
		if fi.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		total += fi.Size()
		if total > limit {
			return errf(CodePackageTooLarge, "插件包超过大小上限 %d 字节", limit)
		}
		return copyFile(p, target, fi.Mode().Perm())
	})
}

func copyFile(src, dst string, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func readManifestDir(dir string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Manifest{}, errf(CodeInvalidManifest, "插件包根部缺少 manifest.json")
	}
	return ParseManifest(data)
}

// bundledSourceDir 查找随程序预置的插件源码目录，点安装即可用，无须手填路径。
// 依次找：SLINK_PLUGIN_SRC_DIR/<id>、程序目录 plugins-src/<id> 与 plugins/<id>、
// 当前目录同名、数据目录上一级 plugins-src/<id>。含 manifest.json 才算命中。
func (m *Manager) bundledSourceDir(id string) string {
	var candidates []string
	if dir := strings.TrimSpace(os.Getenv("SLINK_PLUGIN_SRC_DIR")); dir != "" {
		candidates = append(candidates, filepath.Join(dir, id))
	}
	if exe, err := os.Executable(); err == nil {
		base := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(base, "plugins-src", id),
			filepath.Join(base, "plugins", id))
	}
	candidates = append(candidates,
		filepath.Join("plugins-src", id),
		filepath.Join("plugins", id),
		filepath.Join(m.DataDir, "..", "plugins-src", id))
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "manifest.json")); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}
