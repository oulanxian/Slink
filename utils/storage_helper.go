package utils

import (
	"Slink/storage"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"path"
	"path/filepath"
	"strings"
)

// SaveImageWithStorage 使用存储策略保存图片
func SaveImageWithStorage(file *multipart.FileHeader, userID uint, pathRule, fileRule string, storageConfig *storage.Config) (*ImageInfo, error) {
	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %w", err)
	}
	defer src.Close()
	data, err := io.ReadAll(src)
	if err != nil {
		return nil, fmt.Errorf("读取文件失败: %w", err)
	}
	return SaveImageBytesWithStorage(data, file.Filename, userID, pathRule, fileRule, storageConfig)
}

// SaveImageBytesWithStorage 使用存储策略保存字节数据。
// 落盘前按魔数+解码校验真实图片类型，校验不过不写入存储。
func SaveImageBytesWithStorage(data []byte, filename string, userID uint, pathRule, fileRule string, storageConfig *storage.Config) (*ImageInfo, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	_, width, height, err := ValidateImageContent(data, ext)
	if err != nil {
		return nil, err
	}

	md5Hash := md5.Sum(data)
	sha1Hash := sha1.Sum(data)

	pathDir := GeneratePathFromRule(pathRule, userID, filename)
	newFilename := GenerateFileNameFromRule(fileRule, userID, filename, strings.TrimPrefix(ext, "."))
	fullPath := path.Join(pathDir, newFilename)

	store, err := storage.NewStorage(storageConfig)
	if err != nil {
		return nil, fmt.Errorf("创建存储实例失败: %w", err)
	}
	defer store.Close()

	uploadedPath, err := store.UploadBytes(data, newFilename, fullPath)
	if err != nil {
		return nil, fmt.Errorf("上传文件失败: %w", err)
	}

	return &ImageInfo{
		Path:       uploadedPath,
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

// DeleteImageFromStorage 按存储配置删除物理文件（删除图片记录/清理孤儿文件用）。
// storedPath 为 images.path 中保存的路径：本地存储为相对 static 的路径
// （兼容带 static/ 前缀的旧记录），远程存储为含 BasePath 的完整 key。
func DeleteImageFromStorage(storedPath string, storageConfig *storage.Config) error {
	if strings.TrimSpace(storedPath) == "" {
		return nil
	}
	store, err := storage.NewStorage(storageConfig)
	if err != nil {
		return fmt.Errorf("创建存储实例失败: %w", err)
	}
	defer store.Close()

	p := strings.ReplaceAll(storedPath, "\\", "/")
	if storageConfig.Type == "" || storageConfig.Type == "local" {
		p = strings.TrimPrefix(p, "static/")
		p = strings.TrimPrefix(p, "/")
	}
	return store.Delete(p)
}

// GetStorageConfigFromStrategy 从策略配置转换为存储配置
func GetStorageConfigFromStrategy(strategyConfig map[string]interface{}) *storage.Config {
	config := &storage.Config{
		Extra: make(map[string]string),
	}

	// 提取基本配置
	if v, ok := strategyConfig["type"].(string); ok {
		config.Type = v
	}
	if v, ok := strategyConfig["endpoint"].(string); ok {
		config.Endpoint = v
	}
	if v, ok := strategyConfig["access_key"].(string); ok {
		config.AccessKey = v
	}
	if v, ok := strategyConfig["secret_key"].(string); ok {
		config.SecretKey = v
	}
	if v, ok := strategyConfig["bucket"].(string); ok {
		config.Bucket = v
	}
	if v, ok := strategyConfig["region"].(string); ok {
		config.Region = v
	}
	if v, ok := strategyConfig["domain"].(string); ok {
		config.Domain = v
	}
	if v, ok := strategyConfig["base_path"].(string); ok {
		config.BasePath = v
	}
	if v, ok := strategyConfig["use_ssl"].(bool); ok {
		config.UseSSL = v
	}

	// 提取额外配置
	for key, value := range strategyConfig {
		if key != "type" && key != "endpoint" && key != "access_key" &&
			key != "secret_key" && key != "bucket" && key != "region" &&
			key != "domain" && key != "base_path" && key != "use_ssl" {
			if strValue, ok := value.(string); ok {
				config.Extra[key] = strValue
			}
		}
	}

	return config
}
