package storage

import (
	"context"
	"fmt"
	"mime/multipart"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
)

// Storage 存储接口
type Storage interface {
	// Upload 上传文件
	Upload(file *multipart.FileHeader, path string) (string, error)

	// UploadBytes 上传字节数据
	UploadBytes(data []byte, filename string, path string) (string, error)

	// Delete 删除文件
	Delete(path string) error

	// GetURL 获取文件访问URL
	GetURL(path string) string

	// Exists 检查文件是否存在
	Exists(path string) (bool, error)

	// GetSize 获取文件大小
	GetSize(path string) (int64, error)

	// Close 释放连接等资源（FTP/SFTP 必须调用，其余后端为空操作）
	Close() error
}

const (
	// uploadTimeout 单次上传/删除的网络超时，避免慢后端长期占用 goroutine
	uploadTimeout = 120 * time.Second
	// probeTimeout Exists/GetSize 等探测操作超时
	probeTimeout = 20 * time.Second
)

func uploadCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), uploadTimeout)
}

func probeCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), probeTimeout)
}

// contentTypeForPath 按扩展名推断 Content-Type（UploadBytes 设置对象元数据用）
func contentTypeForPath(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	case ".webp":
		return "image/webp"
	}
	return "application/octet-stream"
}

// objectKey 拼接远程存储 key，统一正斜杠（Windows 下 filepath.Join 会产生反斜杠）
func objectKey(basePath, p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	basePath = strings.ReplaceAll(basePath, "\\", "/")
	return strings.TrimPrefix(path.Join(basePath, p), "/")
}

// isNotFoundErr 粗略区分"对象不存在"与其它错误（各 SDK 错误形态不一）
func isNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, kw := range []string{"not found", "notfound", "no such key", "nosuchkey", "404", "612", "does not exist", "no such file"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

// Config 存储配置
type Config struct {
	Type      string            `json:"type"`       // local, s3, oss, cos, qiniu, upyun, sftp, ftp, webdav, minio
	Endpoint  string            `json:"endpoint"`   // 端点地址
	AccessKey string            `json:"access_key"` // 访问密钥
	SecretKey string            `json:"secret_key"` // 密钥
	Bucket    string            `json:"bucket"`     // 存储桶名称
	Region    string            `json:"region"`     // 区域
	Domain    string            `json:"domain"`     // 自定义域名
	BasePath  string            `json:"base_path"`  // 基础路径
	UseSSL    bool              `json:"use_ssl"`    // 是否使用SSL
	Extra     map[string]string `json:"extra"`      // 额外配置
}

// NewStorage 创建存储实例
func NewStorage(config *Config) (Storage, error) {
	switch config.Type {
	case "local":
		return NewLocalStorage(config)
	case "s3":
		return NewS3Storage(config)
	case "oss":
		return NewOSSStorage(config)
	case "cos":
		return NewCOSStorage(config)
	case "qiniu":
		return NewQiniuStorage(config)
	case "upyun":
		return NewUpyunStorage(config)
	case "minio":
		return NewMinioStorage(config)
	case "sftp":
		return NewSFTPStorage(config)
	case "ftp":
		return NewFTPStorage(config)
	case "webdav":
		return NewWebDAVStorage(config)
	case "":
		// 未指定类型时按本地存储（默认策略的兼容行为）
		return NewLocalStorage(config)
	default:
		return nil, fmt.Errorf("不支持的存储类型: %q", config.Type)
	}
}

// normalizeHostPort 给 FTP/SFTP endpoint 补默认端口；已带端口不重复拼，
// 裸 IPv6 自动加方括号，scheme 前缀会被剥掉。
func normalizeHostPort(endpoint, scheme, defaultPort string) string {
	endpoint = strings.TrimSpace(endpoint)
	endpoint = strings.TrimPrefix(endpoint, scheme+"://")
	endpoint = strings.TrimSuffix(endpoint, "/")
	if endpoint == "" {
		return "localhost:" + defaultPort
	}
	if _, port, err := net.SplitHostPort(endpoint); err == nil && port != "" {
		return endpoint
	}
	port, err := strconv.Atoi(defaultPort)
	if err != nil {
		return endpoint
	}
	if strings.HasPrefix(endpoint, "[") && strings.HasSuffix(endpoint, "]") {
		return endpoint + ":" + strconv.Itoa(port)
	}
	return net.JoinHostPort(endpoint, strconv.Itoa(port))
}
