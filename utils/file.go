package utils

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// ImageInfo 图片信息结构
type ImageInfo struct {
	Path       string
	OriginName string
	Size       float64 // MB（兼容旧字段，精确字节数见 SizeBytes）
	SizeBytes  int64
	Mimetype   string
	Extension  string
	MD5        string
	SHA1       string
	Width      int64
	Height     int64
}

// SupportedImageExts 落盘层支持的扩展名（与默认上传策略后缀表保持一致）。
// SVG/HTML 等可携带脚本的格式一律不在此列：即使管理员在策略里加上，
// 上传侧也会拒绝，避免存储型 XSS（静态响应头无法覆盖对象存储直链）。
var SupportedImageExts = []string{".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp"}

// extToFormat 扩展名 -> image.DecodeConfig 返回的格式名
var extToFormat = map[string]string{
	".jpg":  "jpeg",
	".jpeg": "jpeg",
	".png":  "png",
	".gif":  "gif",
	".bmp":  "bmp",
	".webp": "webp",
}

const (
	maxImageDimension = 30000
	maxImagePixels    = 150_000_000 // 防解压炸弹式超大画布
)

// SniffImageFormat 按魔数识别真实图片格式，识别不出返回 ""。
func SniffImageFormat(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "jpeg"
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		return "png"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "gif"
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return "bmp"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

// ValidateImageContent 校验图片内容：魔数、扩展名、解码格式三者必须一致，
// 且 DecodeConfig 必须成功。返回真实格式与宽高。
func ValidateImageContent(data []byte, ext string) (format string, width, height int64, err error) {
	ext = strings.ToLower(strings.TrimSpace(ext))
	want, ok := extToFormat[ext]
	if !ok {
		return "", 0, 0, fmt.Errorf("不支持的文件类型: %s（仅支持 jpg/jpeg/png/gif/bmp/webp，SVG 等脚本型格式不允许上传）", ext)
	}
	if len(data) == 0 {
		return "", 0, 0, fmt.Errorf("文件为空")
	}
	sniffed := SniffImageFormat(data)
	if sniffed == "" {
		return "", 0, 0, fmt.Errorf("文件内容不是有效的图片")
	}
	if sniffed != want {
		return "", 0, 0, fmt.Errorf("文件内容与扩展名不一致（内容为 %s，扩展名为 %s）", sniffed, ext)
	}
	cfg, decoded, derr := image.DecodeConfig(bytes.NewReader(data))
	if derr != nil {
		return "", 0, 0, fmt.Errorf("图片解码失败，文件可能已损坏: %w", derr)
	}
	if decoded != want {
		return "", 0, 0, fmt.Errorf("文件内容与扩展名不一致（解码为 %s，扩展名为 %s）", decoded, ext)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageDimension || cfg.Height > maxImageDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return "", 0, 0, fmt.Errorf("图片尺寸异常（%dx%d）", cfg.Width, cfg.Height)
	}
	return want, int64(cfg.Width), int64(cfg.Height), nil
}

// SaveImageToStatic 保存图片到static目录，根据用户组配置生成路径
func SaveImageToStatic(file *multipart.FileHeader, userID uint, pathRule, fileRule string) (*ImageInfo, error) {
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		return nil, err
	}
	return SaveImageFromBytes(data, file.Filename, userID, pathRule, fileRule)
}

// SaveImageFromBytes 从字节数据保存图片（先校验内容再落盘）
func SaveImageFromBytes(data []byte, filename string, userID uint, pathRule, fileRule string) (*ImageInfo, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	_, width, height, err := ValidateImageContent(data, ext)
	if err != nil {
		return nil, err
	}

	pathDir := GeneratePathFromRule(pathRule, userID, filename)
	newFilename := GenerateFileNameFromRule(fileRule, userID, filename, strings.TrimPrefix(ext, "."))
	fullPath := filepath.Join("static", filepath.FromSlash(pathDir), newFilename)

	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(fullPath, data, 0644); err != nil {
		return nil, err
	}

	md5Hash := md5.Sum(data)
	sha1Hash := sha1.Sum(data)
	return &ImageInfo{
		Path:       filepath.ToSlash(fullPath),
		OriginName: filename,
		Size:       float64(len(data)) / (1024 * 1024),
		SizeBytes:  int64(len(data)),
		Mimetype:   getMimeType(ext),
		Extension:  strings.TrimPrefix(ext, "."),
		MD5:        hex.EncodeToString(md5Hash[:]),
		SHA1:       hex.EncodeToString(sha1Hash[:]),
		Width:      width,
		Height:     height,
	}, nil
}

// isValidImageExt 检查是否为有效的图片扩展名
func isValidImageExt(ext string) bool {
	_, ok := extToFormat[strings.ToLower(ext)]
	return ok
}

// IsSupportedImageExt 导出版，供策略校验等使用
func IsSupportedImageExt(ext string) bool { return isValidImageExt(ext) }

// getMimeType 根据扩展名获取MIME类型
func getMimeType(ext string) string {
	mimeTypes := map[string]string{
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".gif":  "image/gif",
		".bmp":  "image/bmp",
		".webp": "image/webp",
	}
	if mimeType, exists := mimeTypes[strings.ToLower(ext)]; exists {
		return mimeType
	}
	return "application/octet-stream"
}

// MimeTypeForExt 导出版，供 storage 层设置 Content-Type
func MimeTypeForExt(ext string) string { return getMimeType(ext) }

// calculateHashes 计算文件的MD5和SHA1值
func calculateHashes(filePath string) (string, string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", "", err
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return "", "", err
	}

	md5Hash := md5.Sum(data)
	sha1Hash := sha1.Sum(data)
	return hex.EncodeToString(md5Hash[:]), hex.EncodeToString(sha1Hash[:]), nil
}

// getImageDimensions 获取图片尺寸
func getImageDimensions(filePath string) (int64, int64, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return 0, 0, err
	}
	defer file.Close()

	img, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0, err
	}
	return int64(img.Width), int64(img.Height), nil
}

// StrategyConfig 策略配置结构
type StrategyConfig struct {
	URL      string            `json:"url"`
	Root     string            `json:"root"`
	Queries  map[string]string `json:"queries"`
	AuthType string            `json:"auth_type"`
}

// escapeMarkdownText 转义 Markdown 链接文本中的特殊字符
func escapeMarkdownText(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]", "(", "\\(", ")", "\\)")
	return r.Replace(s)
}

// GenerateImageLinksWithConfig 根据策略配置生成图片链接。
// 原始文件名在 HTML 属性中做 HTML 转义、在 Markdown 中做转义，防链接注入。
// thumbnail_url：后端没有缩略图生成，返回原图 URL（前端有使用该字段，
// 返回假地址只会裂图；真正的缩略图需另行实现生成与路由）。
func GenerateImageLinksWithConfig(pathname string, originName string, config *StrategyConfig) map[string]string {
	baseURL := ""
	var queries map[string]string
	if config != nil {
		baseURL = strings.TrimSuffix(config.URL, "/")
		queries = config.Queries
	}
	p := strings.ReplaceAll(pathname, "\\", "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	// 路径段逐段转义，保留斜杠
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	imgURL := baseURL + strings.Join(segs, "/")

	if len(queries) > 0 {
		q := url.Values{}
		for k, v := range queries {
			q.Set(k, v)
		}
		imgURL += "?" + q.Encode()
	}

	escAttr := html.EscapeString(originName)
	escMD := escapeMarkdownText(originName)
	return map[string]string{
		"url":                imgURL,
		"html":               fmt.Sprintf(`<img src="%s" alt="%s" title="%s" />`, html.EscapeString(imgURL), escAttr, escAttr),
		"bbcode":             fmt.Sprintf("[img]%s[/img]", imgURL),
		"markdown":           fmt.Sprintf("![%s](%s)", escMD, imgURL),
		"markdown_with_link": fmt.Sprintf("[![%s](%s)](%s)", escMD, imgURL, imgURL),
		"thumbnail_url":      imgURL,
	}
}

// sanitizePathSegments 把规则生成的路径清理为安全的相对路径：
// 去掉空段、"."、".."，拒绝绝对路径逃逸。清理后为空时返回 fallback。
func sanitizePathSegments(p, fallback string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return fallback
	}
	return path.Join(out...)
}

// ValidateNamingRule 校验路径/文件名规则：禁止 ..、绝对路径、反斜杠与控制字符
func ValidateNamingRule(rule string) error {
	if len(rule) > 512 {
		return fmt.Errorf("命名规则过长")
	}
	if strings.Contains(rule, "\\") {
		return fmt.Errorf("命名规则不能包含反斜杠")
	}
	if strings.HasPrefix(rule, "/") {
		return fmt.Errorf("命名规则不能是绝对路径")
	}
	for _, seg := range strings.Split(rule, "/") {
		if seg == ".." {
			return fmt.Errorf("命名规则不能包含 ..")
		}
	}
	for _, r := range rule {
		if unicode.IsControl(r) {
			return fmt.Errorf("命名规则包含控制字符")
		}
	}
	return nil
}

func applyTimePlaceholders(s string, now time.Time, userID uint) string {
	s = strings.ReplaceAll(s, "{Y}", strconv.Itoa(now.Year()))
	s = strings.ReplaceAll(s, "{y}", fmt.Sprintf("%02d", now.Year()%100))
	s = strings.ReplaceAll(s, "{m}", fmt.Sprintf("%02d", int(now.Month())))
	s = strings.ReplaceAll(s, "{d}", fmt.Sprintf("%02d", now.Day()))
	s = strings.ReplaceAll(s, "{H}", fmt.Sprintf("%02d", now.Hour()))
	s = strings.ReplaceAll(s, "{i}", fmt.Sprintf("%02d", now.Minute()))
	s = strings.ReplaceAll(s, "{s}", fmt.Sprintf("%02d", now.Second()))
	s = strings.ReplaceAll(s, "{timestamp}", strconv.FormatInt(now.Unix(), 10))
	s = strings.ReplaceAll(s, "{uid}", strconv.FormatUint(uint64(userID), 10))
	return s
}

// GeneratePathFromRule 根据规则生成路径（占位符替换后做安全清理）
func GeneratePathFromRule(rule string, userID uint, originalName string) string {
	now := time.Now()
	p := rule
	if strings.TrimSpace(p) == "" {
		p = "{Y}/{m}/{d}"
	}
	p = applyTimePlaceholders(p, now, userID)
	p = strings.ReplaceAll(p, "{uniqid}", generateUniqID())
	p = strings.ReplaceAll(p, "{uuid}", generateUniqID())
	p = strings.ReplaceAll(p, "{md5-16}", generateMD5()[:16])
	p = strings.ReplaceAll(p, "{md5}", generateMD5())
	p = strings.ReplaceAll(p, "{str-random-16}", generateRandomString(16))
	p = strings.ReplaceAll(p, "{str-random-10}", generateRandomString(10))
	p = strings.ReplaceAll(p, "{original}", sanitizeFileBase(originalName))
	fallback := fmt.Sprintf("%04d/%02d/%02d", now.Year(), int(now.Month()), now.Day())
	return sanitizePathSegments(p, fallback)
}

// sanitizeFileBase 取原始文件名的安全主干（去目录、去扩展名、去危险字符）
func sanitizeFileBase(name string) string {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	s := strings.Trim(b.String(), "._")
	if s == "" {
		s = "image"
	}
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

// GenerateFileNameFromRule 根据规则生成文件名。
// 支持占位符：{uniqid} {uuid} {timestamp} {Y}{m}{d}{H}{i}{s} {uid}
// {original}/{filename}（原始文件名安全主干）{md5} {md5-16}
// {str-random-16} {str-random-10} {ext}。规则为空时用 UUID。
// 结果经安全清理且保证以 .extension 结尾。
func GenerateFileNameFromRule(rule string, userID uint, originalName string, extension string) string {
	extension = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(extension), "."))
	now := time.Now()
	name := strings.TrimSpace(rule)
	if name == "" {
		name = "{uniqid}"
	}
	name = applyTimePlaceholders(name, now, userID)
	name = strings.ReplaceAll(name, "{uniqid}", generateUniqID())
	name = strings.ReplaceAll(name, "{uuid}", generateUniqID())
	name = strings.ReplaceAll(name, "{md5-16}", generateMD5()[:16])
	name = strings.ReplaceAll(name, "{md5}", generateMD5())
	name = strings.ReplaceAll(name, "{str-random-16}", generateRandomString(16))
	name = strings.ReplaceAll(name, "{str-random-10}", generateRandomString(10))
	name = strings.ReplaceAll(name, "{original}", sanitizeFileBase(originalName))
	name = strings.ReplaceAll(name, "{filename}", sanitizeFileBase(originalName))

	hasExtPlaceholder := strings.Contains(name, "{ext}")
	name = strings.ReplaceAll(name, "{ext}", extension)

	// 文件名不允许包含路径分隔符
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.Trim(b.String(), " .")
	if name == "" || name == ".." {
		name = generateUniqID()
	}
	if len([]rune(name)) > 180 {
		name = string([]rune(name)[:180])
	}
	if !hasExtPlaceholder && !strings.HasSuffix(strings.ToLower(name), "."+extension) {
		name += "." + extension
	}
	return name
}

// generateUniqID 生成唯一ID（UUID 形态，crypto/rand）
func generateUniqID() string {
	uuid := make([]byte, 16)
	if _, err := rand.Read(uuid); err != nil {
		// crypto/rand 失败极罕见，退化为时间戳哈希避免空文件名
		return generateMD5()
	}
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", uuid[0:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
}

// generateMD5 生成随机 MD5 形态字符串（命名占位符用，非内容哈希）
func generateMD5() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		data := fmt.Sprintf("%d%d", time.Now().UnixNano(), time.Now().Unix())
		hash := md5.Sum([]byte(data))
		return hex.EncodeToString(hash[:])
	}
	return hex.EncodeToString(buf)
}

// generateRandomString 生成随机字符串（crypto/rand）
func generateRandomString(length int) string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, length)
	if _, err := rand.Read(buf); err != nil {
		for i := range buf {
			buf[i] = charset[time.Now().UnixNano()%int64(len(charset))]
		}
		return string(buf)
	}
	for i, v := range buf {
		buf[i] = charset[int(v)%len(charset)]
	}
	return string(buf)
}

// GetRealClientIP 获取真实的客户端IP地址
// 注意：无条件信任 X-Real-IP/X-Forwarded-For，仅应在可信反代后使用。
func GetRealClientIP(c *gin.Context) string {
	if realIP := c.GetHeader("X-Real-IP"); realIP != "" {
		return realIP
	}
	if forwardedFor := c.GetHeader("X-Forwarded-For"); forwardedFor != "" {
		if commaIndex := strings.Index(forwardedFor, ","); commaIndex != -1 {
			return strings.TrimSpace(forwardedFor[:commaIndex])
		}
		return strings.TrimSpace(forwardedFor)
	}
	return c.ClientIP()
}
