// Package plugin 实现 Slink 的插件管理器：AI 功能全部做成按需安装的独立进程插件，
// 核心只负责目录展示、安装/卸载、启停、健康检查与能力转发，自身保持小体积。
//
// 插件契约（与 ai 分支 aiext 契约同源，改为本地进程版）：
//   - 插件包 = zip 或目录，根部含 manifest.json 与 entry 可执行文件（可带模型文件）。
//   - 核心启动插件时注入环境变量 SLINK_PLUGIN_PORT，插件监听 127.0.0.1:<port>。
//   - 健康检查：GET <health_path>（默认 /health）返回 2xx。
//   - 能力调用：POST /<capability>，JSON 请求/响应透传，错误体 {"error":"..."}。
package plugin

import (
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"
)

// Manifest 是插件包根部 manifest.json 的结构。
type Manifest struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Version      string   `json:"version"`
	Capabilities []string `json:"capabilities"`
	// SizeMB / MemoryMB 为目录展示用的声明值（包体积 / 运行内存需求），装前给用户看。
	SizeMB   int `json:"size_mb"`
	MemoryMB int `json:"memory_mb"`
	// Arch 形如 "linux/amd64"、"amd64"、"any" 或空（不限）。
	Arch string `json:"arch"`
	// Entry 是插件目录内的可执行文件相对路径，不允许绝对路径或 ..。
	Entry string `json:"entry"`
	// HealthPath 默认 /health。
	HealthPath string `json:"health_path"`
	// Available=false 表示目录中"即将推出"、尚无可下载插件包（仅 catalog 条目用；
	// 真实插件包的 manifest 里应为 true 或省略——省略时按 true 处理，见 normalize）。
	Available *bool `json:"available,omitempty"`
	// DownloadURL 是 catalog 条目的官方包地址（可选）；安装时请求体 source_url 优先。
	DownloadURL string `json:"download_url,omitempty"`
}

// IsAvailable 返回该条目是否已有可安装的插件包。
func (m Manifest) IsAvailable() bool { return m.Available == nil || *m.Available }

func boolPtr(b bool) *bool { return &b }

var (
	idPattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	capabilityPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// normalize 补默认值（不做校验）。
func (m *Manifest) normalize() {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Entry = strings.TrimSpace(m.Entry)
	m.HealthPath = strings.TrimSpace(m.HealthPath)
	if m.HealthPath == "" {
		m.HealthPath = "/health"
	}
	if !strings.HasPrefix(m.HealthPath, "/") {
		m.HealthPath = "/" + m.HealthPath
	}
}

// Validate 校验 manifest 字段合法性。entry 是否真实存在由安装流程另行检查。
func (m Manifest) Validate() error {
	m.normalize()
	if !idPattern.MatchString(m.ID) {
		return &Error{Code: CodeInvalidManifest, Message: fmt.Sprintf("插件 id 不合法: %q（须为小写字母/数字/连字符）", m.ID)}
	}
	if m.Name == "" {
		return &Error{Code: CodeInvalidManifest, Message: "插件 name 不能为空"}
	}
	if m.Version == "" {
		return &Error{Code: CodeInvalidManifest, Message: "插件 version 不能为空"}
	}
	if len(m.Capabilities) == 0 {
		return &Error{Code: CodeInvalidManifest, Message: "插件 capabilities 不能为空"}
	}
	seen := map[string]bool{}
	for _, c := range m.Capabilities {
		if !capabilityPattern.MatchString(c) {
			return &Error{Code: CodeInvalidManifest, Message: fmt.Sprintf("capability 不合法: %q", c)}
		}
		if seen[c] {
			return &Error{Code: CodeInvalidManifest, Message: fmt.Sprintf("capability 重复: %q", c)}
		}
		seen[c] = true
	}
	if m.Entry == "" {
		return &Error{Code: CodeInvalidManifest, Message: "插件 entry 不能为空"}
	}
	if err := validateRelativePath(m.Entry); err != nil {
		return &Error{Code: CodeInvalidManifest, Message: "插件 entry 不合法: " + err.Error()}
	}
	if m.SizeMB < 0 || m.MemoryMB < 0 {
		return &Error{Code: CodeInvalidManifest, Message: "size_mb/memory_mb 不能为负数"}
	}
	if err := validateArch(m.Arch); err != nil {
		return &Error{Code: CodeInvalidManifest, Message: err.Error()}
	}
	return nil
}

// CompatibleArch 判断 manifest 声明的架构是否与当前机器兼容。
func (m Manifest) CompatibleArch() bool {
	arch := strings.TrimSpace(strings.ToLower(m.Arch))
	switch arch {
	case "", "any", "all":
		return true
	case runtime.GOARCH:
		return true
	case runtime.GOOS + "/" + runtime.GOARCH:
		return true
	}
	return false
}

func validateArch(arch string) error {
	arch = strings.TrimSpace(strings.ToLower(arch))
	if arch == "" || arch == "any" || arch == "all" {
		return nil
	}
	parts := strings.Split(arch, "/")
	if len(parts) > 2 {
		return fmt.Errorf("arch 不合法: %q", arch)
	}
	for _, p := range parts {
		if !regexp.MustCompile(`^[a-z0-9]+$`).MatchString(p) {
			return fmt.Errorf("arch 不合法: %q", arch)
		}
	}
	return nil
}

// validateRelativePath 拒绝绝对路径、盘符与 .. 穿越（统一按 / 分隔判断，兼容 zip 内路径）。
func validateRelativePath(p string) error {
	if p == "" {
		return fmt.Errorf("路径为空")
	}
	slash := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(slash, "/") || (len(slash) >= 2 && slash[1] == ':') {
		return fmt.Errorf("不允许绝对路径: %q", p)
	}
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return fmt.Errorf("不允许路径穿越: %q", p)
		}
	}
	return nil
}

// ParseManifest 解析并校验 manifest.json 内容。
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, &Error{Code: CodeInvalidManifest, Message: "manifest.json 解析失败: " + err.Error()}
	}
	m.normalize()
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Catalog 是内置插件目录。六个 AI 插件均按需安装（available=true 表示已有插件包，
// 仍可通过 source_url / local_path 安装任意符合契约的真实插件包）。
// size/memory 为估算声明值，集成时按各插件实测校准。
func Catalog() []Manifest {
	return []Manifest{
		{
			ID: "semantic-search", Name: "向量语义搜索",
			Description: "CLIP 向量以图搜图与文本语义搜索（搜“海边日落”直接出图）",
			Version:     "0.1.0", Capabilities: []string{"embed", "embed_batch", "search", "similar", "delete"},
			SizeMB: 360, MemoryMB: 768, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "face-cluster", Name: "人脸聚类",
			Description: "自动识别并聚合相同人物，按人找照片",
			Version:     "0.1.0", Capabilities: []string{"detect", "detect_batch", "persons", "person_images", "rename", "merge", "delete"},
			SizeMB: 180, MemoryMB: 384, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "face-cluster-insightface", Name: "人脸聚类（InsightFace 版）",
			Description: "SCRFD+ArcFace 人脸聚类，精度更高。⚠️ 模型权重为非商业研究许可：核心不分发权重，首次启动由你的机器从 InsightFace 官方下载，下载即自行确认许可并承担合规责任；商用请用默认版人脸聚类",
			Version:     "0.1.0", Capabilities: []string{"detect", "detect_batch", "persons", "person_images", "rename", "merge", "delete"},
			SizeMB: 360, MemoryMB: 640, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "auto-tag", Name: "自动标签",
			Description: "上传自动打标（猫/食物/建筑/文档等），含 NSFW 检测",
			Version:     "0.1.0", Capabilities: []string{"tag", "tag_batch", "delete"},
			SizeMB: 400, MemoryMB: 640, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "ocr", Name: "OCR 文字识别",
			Description: "截图、票据、文档照片中的文字可搜索",
			Version:     "0.1.0", Capabilities: []string{"ocr", "ocr_batch", "search_text", "delete"},
			SizeMB: 380, MemoryMB: 512, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "dewatermark", Name: "智能去水印",
			Description: "AI 修复去除图片水印",
			Version:     "0.1.0", Capabilities: []string{"inpaint", "detect_watermark"},
			SizeMB: 360, MemoryMB: 512, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
		{
			ID: "upscale", Name: "AI 超分辨率",
			Description: "AI 高清放大图片（Real-ESRGAN 类模型）",
			Version:     "0.1.0", Capabilities: []string{"upscale"},
			SizeMB: 180, MemoryMB: 1024, Arch: "any", Entry: "run.sh",
			HealthPath: "/health", Available: boolPtr(true),
		},
	}
}

// CatalogEntry 按 id 查内置目录。
func CatalogEntry(id string) (Manifest, bool) {
	for _, m := range Catalog() {
		if m.ID == id {
			return m, true
		}
	}
	return Manifest{}, false
}
