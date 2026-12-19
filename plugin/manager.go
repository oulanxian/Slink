package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// 错误码（API 层透传给前端，前端据此区分提示）。
const (
	CodeInvalidManifest    = "invalid_manifest"
	CodePluginNotFound     = "plugin_not_found"
	CodePluginNotInstalled = "plugin_not_installed"
	CodePluginNotRunning   = "plugin_not_running"
	CodePluginUnhealthy    = "plugin_unhealthy"
	CodeCapabilityNotFound = "capability_not_found"
	CodeAlreadyRunning     = "plugin_already_running"
	CodePackageTooLarge    = "package_too_large"
	CodeArchMismatch       = "arch_mismatch"
	CodeInstallFailed      = "install_failed"
	CodeStartFailed        = "start_failed"
)

// Error 是带机器可读 code 的插件错误。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// HTTPStatus 把错误码映射到 HTTP 状态。
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodeInvalidManifest, CodeArchMismatch:
		return http.StatusBadRequest
	case CodePluginNotFound, CodePluginNotInstalled, CodeCapabilityNotFound:
		return http.StatusNotFound
	case CodePackageTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeAlreadyRunning:
		return http.StatusConflict
	case CodePluginNotRunning, CodePluginUnhealthy:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// InstalledRecord 是一条已安装插件的持久化记录（state.json）。
type InstalledRecord struct {
	Manifest    Manifest  `json:"manifest"`
	Source      string    `json:"source"` // source_url / local_path / catalog
	InstalledAt time.Time `json:"installed_at"`
}

// Status 是目录条目 + 安装/运行/健康状态的合并视图（管理列表用）。
type Status struct {
	Manifest
	Installed   bool       `json:"installed"`
	Running     bool       `json:"running"`
	Healthy     bool       `json:"healthy"`
	State       string     `json:"state"` // not_installed | installed | running | unhealthy
	Port        int        `json:"port,omitempty"`
	InstalledAt *time.Time `json:"installed_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

// Capability 是 GET /api/plugins/capabilities 的一条可用能力。
type Capability struct {
	PluginID   string `json:"plugin_id"`
	PluginName string `json:"plugin_name"`
	Capability string `json:"capability"`
}

// Manager 管理插件的安装状态与进程生命周期。并发安全。
//
// 数据目录布局（<DataDir>/plugins/）：
//
//	state.json            安装状态持久化（不建 DB 表）
//	<id>/manifest.json    插件包内容（entry、模型文件等）
//	<id>/data/            插件私有数据目录（SLINK_PLUGIN_DATA_DIR）
//	<id>/logs/plugin.log  插件 stdout/stderr
type Manager struct {
	// DataDir 是核心数据目录，插件装在 <DataDir>/plugins/<id>/。
	DataDir string
	// CoreURL 是核心回调地址，注入插件环境变量 SLINK_CORE_URL。
	CoreURL string
	// MaxPackageBytes 限制下载/本地 zip 包大小（模型包较大，默认 4GiB）。
	MaxPackageBytes int64
	// MaxUncompressedBytes 限制解压后总大小（防 zip bomb，默认 8GiB）。
	MaxUncompressedBytes int64
	// StartHealthTimeout 启动后等待健康检查通过的上限。
	StartHealthTimeout time.Duration
	// HTTPClient 下载插件包与健康检查/转发共用（转发另设长超时，见 Forward）。
	HTTPClient *http.Client

	mu        sync.Mutex
	installed map[string]InstalledRecord
	running   map[string]*process
	loaded    bool
}

// NewManager 创建管理器。dataDir 为空时取 SLINK_DATA_DIR，再空取 "data"。
func NewManager(dataDir, coreURL string) *Manager {
	if dataDir == "" {
		dataDir = os.Getenv("SLINK_DATA_DIR")
	}
	if dataDir == "" {
		dataDir = "data"
	}
	if coreURL == "" {
		coreURL = os.Getenv("SLINK_CORE_URL")
	}
	if coreURL == "" {
		coreURL = "http://127.0.0.1:8080"
	}
	return &Manager{
		DataDir:              dataDir,
		CoreURL:              coreURL,
		MaxPackageBytes:      4 << 30,
		MaxUncompressedBytes: 8 << 30,
		StartHealthTimeout:   15 * time.Second,
		HTTPClient:           &http.Client{},
		installed:            map[string]InstalledRecord{},
		running:              map[string]*process{},
	}
}

func (m *Manager) pluginsDir() string { return filepath.Join(m.DataDir, "plugins") }
func (m *Manager) statePath() string  { return filepath.Join(m.pluginsDir(), "state.json") }
func (m *Manager) pluginDir(id string) string {
	return filepath.Join(m.pluginsDir(), id)
}

// ensureLoadedLocked 首次使用时从 state.json 恢复安装状态；
// state.json 缺失/损坏时回退扫描 plugins/*/manifest.json（目录即真相）。
func (m *Manager) ensureLoadedLocked() {
	if m.loaded {
		return
	}
	m.loaded = true
	if data, err := os.ReadFile(m.statePath()); err == nil {
		var state struct {
			Installed map[string]InstalledRecord `json:"installed"`
		}
		if json.Unmarshal(data, &state) == nil && state.Installed != nil {
			for id, rec := range state.Installed {
				if _, err := os.Stat(m.pluginDir(id)); err == nil {
					m.installed[id] = rec
				}
			}
			return
		}
	}
	entries, err := os.ReadDir(m.pluginsDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.pluginsDir(), e.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		if mf, err := ParseManifest(data); err == nil && mf.ID == e.Name() {
			m.installed[mf.ID] = InstalledRecord{Manifest: mf, Source: "scan"}
		}
	}
}

// saveStateLocked 原子写 state.json（临时文件 + rename）。
func (m *Manager) saveStateLocked() error {
	if err := os.MkdirAll(m.pluginsDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(map[string]any{"installed": m.installed}, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.statePath())
}

// List 返回内置目录 + 已装目录外插件的合并状态列表。
// 健康状态对运行中插件实时探测（2s 超时）。
func (m *Manager) List() []Status {
	m.mu.Lock()
	m.ensureLoadedLocked()
	installed := make(map[string]InstalledRecord, len(m.installed))
	for id, rec := range m.installed {
		installed[id] = rec
	}
	running := make(map[string]*process, len(m.running))
	for id, p := range m.running {
		running[id] = p
	}
	m.mu.Unlock()

	seen := map[string]bool{}
	var out []Status
	for _, mf := range Catalog() {
		seen[mf.ID] = true
		out = append(out, m.statusFor(mf, installed, running))
	}
	var extra []string
	for id := range installed {
		if !seen[id] {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		out = append(out, m.statusFor(installed[id].Manifest, installed, running))
	}
	return out
}

func (m *Manager) statusFor(mf Manifest, installed map[string]InstalledRecord, running map[string]*process) Status {
	st := Status{Manifest: mf, State: "not_installed"}
	if rec, ok := installed[mf.ID]; ok {
		st.Manifest = rec.Manifest // 已装以包内 manifest 为准
		st.Installed = true
		st.State = "installed"
		if !rec.InstalledAt.IsZero() {
			t := rec.InstalledAt
			st.InstalledAt = &t
		}
	}
	if p, ok := running[mf.ID]; ok {
		st.Port = p.port
		if p.exited() {
			st.State = "unhealthy"
			st.LastError = p.exitError()
		} else {
			st.Running = true
			st.Healthy = m.checkHealth(p.port, st.Manifest.HealthPath)
			if st.Healthy {
				st.State = "running"
			} else {
				st.State = "unhealthy"
			}
		}
	}
	return st
}

// Capabilities 返回当前运行且健康的插件能力列表（前端据此显示入口）。
func (m *Manager) Capabilities() []Capability {
	var out []Capability
	for _, st := range m.List() {
		if !st.Running || !st.Healthy {
			continue
		}
		for _, c := range st.Capabilities {
			out = append(out, Capability{PluginID: st.ID, PluginName: st.Name, Capability: c})
		}
	}
	if out == nil {
		out = []Capability{}
	}
	return out
}

// installedRecordLocked 取已装记录（调用方持有 mu）。
func (m *Manager) installedRecordLocked(id string) (InstalledRecord, bool) {
	m.ensureLoadedLocked()
	rec, ok := m.installed[id]
	return rec, ok
}
