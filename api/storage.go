package api

import (
	"Slink/model"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// StorageResponse 存储响应结构
type StorageResponse struct {
	Status  bool        `json:"status"`
	Message string      `json:"message"`
	Data    interface{} `json:"data"`
}

// StrategyResponse 策略响应结构。Configs 始终为对象；密钥脱敏为空字符串，
// 并通过 _secrets_configured 告知前端哪些密钥已保存（编辑留空=保留原值）。
type StrategyResponse struct {
	ID           uint                   `json:"id"`
	Name         string                 `json:"name"`
	Introduction string                 `json:"introduction"`
	Key          string                 `json:"key"`
	Configs      map[string]interface{} `json:"configs"`
	Roles        []uint                 `json:"roles"`
}

// StrategyRequest 策略请求。Key 创建时可省略/传旧版类型编号，后端生成唯一 key；
// 更新时忽略 Key，保留原 key。
type StrategyRequest struct {
	Name         string                 `json:"name" binding:"required"`
	Introduction string                 `json:"introduction"`
	Key          string                 `json:"key"`
	Configs      map[string]interface{} `json:"configs" binding:"required"`
}

var storageTypeByLegacyKey = map[string]string{
	"1": "local", "2": "ftp", "3": "sftp", "4": "oss", "5": "cos",
	"6": "qiniu", "7": "webdav", "8": "s3", "9": "minio", "10": "upyun",
}

var knownStorageTypes = map[string]bool{
	"local": true, "s3": true, "oss": true, "cos": true, "qiniu": true,
	"upyun": true, "minio": true, "sftp": true, "ftp": true, "webdav": true,
}

var strategySecretKeys = map[string]bool{
	"secret_key": true, "access_key_secret": true, "secret_access_key": true, "password": true,
}

func parseStrategyConfigs(raw string) map[string]interface{} {
	configs := make(map[string]interface{})
	if strings.TrimSpace(raw) == "" {
		return configs
	}
	if err := json.Unmarshal([]byte(raw), &configs); err != nil || configs == nil {
		return make(map[string]interface{})
	}
	return configs
}

func maskedStrategyConfigs(configs map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(configs)+1)
	configured := make([]string, 0)
	for key, value := range configs {
		if key == "_secrets_configured" {
			continue
		}
		if strategySecretKeys[key] {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				configured = append(configured, key)
			}
			out[key] = ""
			continue
		}
		if key == "extra" {
			if extra, ok := value.(map[string]interface{}); ok {
				copied := make(map[string]interface{}, len(extra))
				for k, v := range extra {
					copied[k] = v
				}
				out[key] = copied
				continue
			}
		}
		out[key] = value
	}
	sort.Strings(configured)
	out["_secrets_configured"] = configured
	return out
}

func makeStrategyResponse(strategy *model.Strategies) *StrategyResponse {
	return &StrategyResponse{
		ID: strategy.ID, Name: strategy.Name, Introduction: strategy.Introduction,
		Key: strategy.StrategyKey, Configs: maskedStrategyConfigs(parseStrategyConfigs(strategy.Configs)),
		Roles: []uint{},
	}
}

func configText(configs map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := configs[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func setConfigAliases(configs map[string]interface{}, value string, keys ...string) {
	if value == "" {
		return
	}
	for _, key := range keys {
		configs[key] = value
	}
}

func resolveStorageType(key string, configs map[string]interface{}) string {
	if t := strings.ToLower(configText(configs, "storage_type")); t != "" {
		return t
	}
	key = strings.ToLower(strings.TrimSpace(key))
	if t, ok := storageTypeByLegacyKey[key]; ok {
		return t
	}
	for _, sep := range []string{"-", "_", ":"} {
		if prefix, _, found := strings.Cut(key, sep); found && knownStorageTypes[prefix] {
			return prefix
		}
	}
	if knownStorageTypes[key] {
		return key
	}
	return ""
}

func parseConfigPort(value interface{}) (int, error) {
	switch port := value.(type) {
	case float64:
		if port != float64(int(port)) {
			return 0, fmt.Errorf("端口必须是整数")
		}
		return int(port), nil
	case string:
		if strings.TrimSpace(port) == "" {
			return 0, nil
		}
		return strconv.Atoi(strings.TrimSpace(port))
	case nil:
		return 0, nil
	default:
		return 0, fmt.Errorf("端口格式不正确")
	}
}

func cleanStrategyHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "ftp://")
	host = strings.TrimPrefix(host, "sftp://")
	return strings.TrimSuffix(host, "/")
}

func joinStrategyHostPort(host string, port int) string {
	host = cleanStrategyHost(host)
	if host == "" || port == 0 {
		return host
	}
	if _, p, err := net.SplitHostPort(host); err == nil && p != "" {
		return host
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host + ":" + strconv.Itoa(port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func splitStrategyHostPort(endpoint string) (string, int) {
	endpoint = cleanStrategyHost(endpoint)
	if host, portText, err := net.SplitHostPort(endpoint); err == nil {
		port, _ := strconv.Atoi(portText)
		return host, port
	}
	return endpoint, 0
}

// normalizeStrategyConfigs 同步前端别名字段与规范字段，补 storage_type/endpoint，
// 未知键全部保留。
func normalizeStrategyConfigs(key string, configs map[string]interface{}) (string, error) {
	storageType := resolveStorageType(key, configs)
	if !knownStorageTypes[storageType] {
		return "", fmt.Errorf("不支持的存储类型: %q", configText(configs, "storage_type"))
	}
	configs["storage_type"] = storageType
	accessKey := configText(configs, "access_key", "access_key_id", "secret_id", "username", "operator")
	secretKey := configText(configs, "secret_key", "access_key_secret", "secret_access_key", "password")
	basePath := configText(configs, "base_path", "path")
	accessURL := configText(configs, "url", "domain")

	switch storageType {
	case "local":
		if basePath == "" {
			basePath = "static"
		}
		configs["base_path"] = basePath
	case "ftp", "sftp":
		host := configText(configs, "host")
		endpoint := configText(configs, "endpoint")
		port, err := parseConfigPort(configs["port"])
		if err != nil {
			return "", err
		}
		if host == "" && endpoint != "" {
			var ep int
			host, ep = splitStrategyHostPort(endpoint)
			if port == 0 {
				port = ep
			}
		} else if h, hp := splitStrategyHostPort(host); hp != 0 {
			host = h
			if port == 0 {
				port = hp
			}
		} else {
			host = cleanStrategyHost(host)
		}
		if port == 0 {
			if storageType == "ftp" {
				port = 21
			} else {
				port = 22
			}
		}
		if port < 1 || port > 65535 {
			return "", fmt.Errorf("端口必须在 1-65535 之间")
		}
		configs["host"] = host
		configs["port"] = port
		configs["endpoint"] = joinStrategyHostPort(host, port)
		setConfigAliases(configs, accessKey, "access_key", "username")
		setConfigAliases(configs, secretKey, "secret_key", "password")
		setConfigAliases(configs, basePath, "base_path", "path")
		if fp := configText(configs, "host_key_fingerprint", "fingerprint"); fp != "" {
			configs["host_key_fingerprint"] = fp
			extra, _ := configs["extra"].(map[string]interface{})
			if extra == nil {
				extra = make(map[string]interface{})
			}
			extra["host_key_fingerprint"] = fp
			configs["extra"] = extra
		}
	case "webdav":
		endpoint := configText(configs, "webdav_url", "endpoint")
		setConfigAliases(configs, endpoint, "webdav_url", "endpoint")
		setConfigAliases(configs, accessKey, "access_key", "username")
		setConfigAliases(configs, secretKey, "secret_key", "password")
		setConfigAliases(configs, basePath, "base_path", "path")
	case "oss":
		setConfigAliases(configs, accessKey, "access_key", "access_key_id")
		setConfigAliases(configs, secretKey, "secret_key", "access_key_secret")
		setConfigAliases(configs, basePath, "base_path", "path")
	case "cos":
		setConfigAliases(configs, accessKey, "access_key", "secret_id")
		setConfigAliases(configs, secretKey, "secret_key")
		setConfigAliases(configs, basePath, "base_path", "path")
	case "s3":
		setConfigAliases(configs, accessKey, "access_key", "access_key_id")
		setConfigAliases(configs, secretKey, "secret_key", "secret_access_key")
		setConfigAliases(configs, basePath, "base_path", "path")
	case "upyun":
		setConfigAliases(configs, accessKey, "access_key", "operator")
		setConfigAliases(configs, secretKey, "secret_key", "password")
		setConfigAliases(configs, basePath, "base_path", "path")
	default:
		setConfigAliases(configs, accessKey, "access_key")
		setConfigAliases(configs, secretKey, "secret_key")
		setConfigAliases(configs, basePath, "base_path", "path")
	}
	if accessURL != "" {
		configs["url"] = accessURL
		if configText(configs, "domain") == "" {
			configs["domain"] = accessURL
		}
	}
	return storageType, nil
}

func validateStrategyConfigs(storageType string, configs map[string]interface{}) error {
	type requirement struct {
		label string
		keys  []string
	}
	reqs := []requirement{{"访问网址", []string{"url", "domain"}}}
	switch storageType {
	case "ftp", "sftp":
		reqs = append(reqs, requirement{"服务器地址", []string{"host", "endpoint"}},
			requirement{"用户名", []string{"username", "access_key"}},
			requirement{"密码", []string{"password", "secret_key"}})
	case "webdav":
		reqs = append(reqs, requirement{"WebDAV 服务器地址", []string{"webdav_url", "endpoint"}},
			requirement{"用户名", []string{"username", "access_key"}},
			requirement{"密码", []string{"password", "secret_key"}})
	case "oss":
		reqs = append(reqs, requirement{"AccessKey ID", []string{"access_key_id", "access_key"}},
			requirement{"AccessKey Secret", []string{"access_key_secret", "secret_key"}},
			requirement{"Bucket 名称", []string{"bucket"}},
			requirement{"Endpoint", []string{"endpoint"}})
	case "cos":
		reqs = append(reqs, requirement{"SecretId", []string{"secret_id", "access_key"}},
			requirement{"SecretKey", []string{"secret_key"}},
			requirement{"Bucket 名称", []string{"bucket"}},
			requirement{"地域", []string{"region"}})
	case "qiniu":
		reqs = append(reqs, requirement{"AccessKey", []string{"access_key"}},
			requirement{"SecretKey", []string{"secret_key"}},
			requirement{"Bucket 名称", []string{"bucket"}},
			requirement{"存储区域", []string{"region"}})
	case "s3":
		reqs = append(reqs, requirement{"Access Key ID", []string{"access_key_id", "access_key"}},
			requirement{"Secret Access Key", []string{"secret_access_key", "secret_key"}},
			requirement{"Bucket 名称", []string{"bucket"}},
			requirement{"Region", []string{"region"}})
	case "minio":
		reqs = append(reqs, requirement{"Endpoint", []string{"endpoint"}},
			requirement{"Access Key", []string{"access_key"}},
			requirement{"Secret Key", []string{"secret_key"}},
			requirement{"Bucket 名称", []string{"bucket"}})
	case "upyun":
		reqs = append(reqs, requirement{"服务名称", []string{"bucket"}},
			requirement{"操作员账号", []string{"operator", "access_key"}},
			requirement{"操作员密码", []string{"password", "secret_key"}})
	}
	missing := []string{}
	for _, r := range reqs {
		if configText(configs, r.keys...) == "" {
			missing = append(missing, r.label)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("以下必填项不能为空：%s", strings.Join(missing, "、"))
	}
	return nil
}

func mergeStrategyConfigs(existing, incoming map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{}, len(existing)+len(incoming))
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range incoming {
		if k == "_secrets_configured" {
			continue
		}
		if strategySecretKeys[k] {
			if text, ok := v.(string); ok && strings.TrimSpace(text) == "" {
				continue
			}
		}
		if k == "extra" {
			inExtra, inOK := v.(map[string]interface{})
			exExtra, exOK := merged[k].(map[string]interface{})
			if inOK && exOK {
				extra := make(map[string]interface{}, len(exExtra)+len(inExtra))
				for ek, ev := range exExtra {
					extra[ek] = ev
				}
				for ek, ev := range inExtra {
					if text, ok := ev.(string); ok && strings.TrimSpace(text) == "" {
						continue
					}
					extra[ek] = ev
				}
				merged[k] = extra
				continue
			}
		}
		merged[k] = v
	}
	return merged
}

func strategyNameConflict(name string, excludeID uint) (bool, error) {
	var existing model.Strategies
	err := model.DB.Where("name = ?", name).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return existing.ID != excludeID, nil
}

func strategyKeyExists(key string) (bool, error) {
	var count int64
	err := model.DB.Model(&model.Strategies{}).Where("strategy_key = ?", key).Count(&count).Error
	return count > 0, err
}

func generateStrategyKey(storageType string) (string, error) {
	for i := 0; i < 20; i++ {
		random := make([]byte, 4)
		if _, err := rand.Read(random); err != nil {
			return "", err
		}
		key := fmt.Sprintf("%s-%s-%s", storageType, strconv.FormatInt(time.Now().UnixMilli(), 36), hex.EncodeToString(random))
		exists, err := strategyKeyExists(key)
		if err != nil {
			return "", err
		}
		if !exists {
			return key, nil
		}
	}
	return "", fmt.Errorf("生成唯一策略标识失败，请重试")
}

func strategyWriteError(err error, action string) (int, string) {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") || strings.Contains(msg, "duplicate") {
		if strings.Contains(msg, "strategy_key") {
			return http.StatusConflict, "策略标识已存在，请重试创建"
		}
		if strings.Contains(msg, "name") {
			return http.StatusConflict, "策略名称已存在，请换一个名称"
		}
		return http.StatusConflict, "策略名称或标识已存在"
	}
	return http.StatusInternalServerError, action + "策略失败: " + err.Error()
}

func prepareStrategyRequest(request *StrategyRequest, existing map[string]interface{}, keyForType string) (map[string]interface{}, string, error) {
	var configs map[string]interface{}
	if existing != nil {
		configs = mergeStrategyConfigs(existing, request.Configs)
	} else {
		configs = make(map[string]interface{}, len(request.Configs))
		for k, v := range request.Configs {
			if k != "_secrets_configured" {
				configs[k] = v
			}
		}
	}
	storageType, err := normalizeStrategyConfigs(keyForType, configs)
	if err != nil {
		return nil, "", err
	}
	if err := validateStrategyConfigs(storageType, configs); err != nil {
		return nil, "", err
	}
	return configs, storageType, nil
}

// Storage 获取存储信息
func Storage(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户未认证"})
		return
	}
	user, err := model.GetUserByID(model.DB, userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户信息失败"})
		return
	}
	images, err := model.GetImagesByUserID(model.DB, userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取图片列表失败"})
		return
	}
	var totalSize int64
	for _, img := range images {
		totalSize += img.Size
	}
	strategies, err := model.GetAllStrategies(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取存储策略失败"})
		return
	}
	responses := make([]StrategyResponse, 0, len(strategies))
	for i := range strategies {
		responses = append(responses, *makeStrategyResponse(&strategies[i]))
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "获取成功", Data: map[string]interface{}{
		"user_id": user.ID, "user_name": user.Name, "total_images": len(images),
		"total_size": totalSize, "used_size_mb": float64(totalSize) / (1024 * 1024),
		"strategies": responses,
	}})
}

// GetStrategyByID 策略详情（管理员路由，密钥脱敏）
func GetStrategyByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的策略ID"})
		return
	}
	strategy, err := model.GetStrategyByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "策略不存在"})
		return
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "获取成功", Data: makeStrategyResponse(strategy)})
}

// GetStrategies 策略列表（configs 与详情一致：对象、密钥脱敏）
func GetStrategies(c *gin.Context) {
	strategies, err := model.GetStrategyStats(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取存储策略失败"})
		return
	}
	for i := range strategies {
		strategies[i].Configs = maskedStrategyConfigs(strategies[i].Configs)
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "获取成功", Data: strategies})
}

// CreateStrategy 创建策略；同类型可建多个，旧数字 key/空 key/已占用 key 自动生成唯一 key。
func CreateStrategy(c *gin.Context) {
	var request StrategyRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "策略名称不能为空"})
		return
	}
	if conflict, err := strategyNameConflict(request.Name, 0); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检查策略名称失败: " + err.Error()})
		return
	} else if conflict {
		c.JSON(http.StatusConflict, gin.H{"error": "策略名称已存在，请换一个名称"})
		return
	}
	configs, storageType, err := prepareStrategyRequest(&request, nil, request.Key)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	key := strings.TrimSpace(request.Key)
	_, isLegacy := storageTypeByLegacyKey[key]
	keyExists := false
	if key != "" && !isLegacy {
		keyExists, err = strategyKeyExists(key)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "检查策略标识失败: " + err.Error()})
			return
		}
	}
	if key == "" || isLegacy || keyExists {
		key, err = generateStrategyKey(storageType)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	configsJSON, err := json.Marshal(configs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "配置格式错误"})
		return
	}
	strategy := model.Strategies{Name: request.Name, Introduction: request.Introduction, StrategyKey: key, Configs: string(configsJSON)}
	if err := model.CreateStrategy(model.DB, &strategy); err != nil {
		status, message := strategyWriteError(err, "创建")
		c.JSON(status, gin.H{"error": message})
		return
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "创建成功", Data: makeStrategyResponse(&strategy)})
}

// UpdateStrategy 更新策略；保留原 key，configs 合并，留空密钥与表单外键不丢失。
func UpdateStrategy(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的策略ID"})
		return
	}
	existing, err := model.GetStrategyByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "策略不存在"})
		return
	}
	var request StrategyRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "策略名称不能为空"})
		return
	}
	if conflict, err := strategyNameConflict(request.Name, existing.ID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检查策略名称失败: " + err.Error()})
		return
	} else if conflict {
		c.JSON(http.StatusConflict, gin.H{"error": "策略名称已存在，请换一个名称"})
		return
	}
	configs, _, err := prepareStrategyRequest(&request, parseStrategyConfigs(existing.Configs), existing.StrategyKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	configsJSON, err := json.Marshal(configs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "配置格式错误"})
		return
	}
	existing.Name = request.Name
	existing.Introduction = request.Introduction
	existing.Configs = string(configsJSON)
	if err := model.UpdateStrategy(model.DB, existing); err != nil {
		status, message := strategyWriteError(err, "更新")
		c.JSON(status, gin.H{"error": message})
		return
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "更新成功", Data: makeStrategyResponse(existing)})
}

// DeleteStrategy 删除存储策略
func DeleteStrategy(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的策略ID"})
		return
	}
	strategy, err := model.GetStrategyByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "策略不存在"})
		return
	}
	if strategy.StrategyKey == "1" {
		c.JSON(http.StatusForbidden, gin.H{"error": "不能删除默认策略"})
		return
	}
	if err := model.DeleteStrategy(model.DB, uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除策略失败"})
		return
	}
	if err := model.DeleteGroupStrategiesByStrategyID(model.DB, uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除策略关联失败"})
		return
	}
	c.JSON(http.StatusOK, &StorageResponse{Status: true, Message: "删除成功", Data: nil})
}
