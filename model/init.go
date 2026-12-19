package model

import (
	"Slink/utils"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

// InitConfig 初始化配置表
// 存储系统初始化配置信息
type InitConfig struct {
	ID        uint   `gorm:"primaryKey;comment:配置ID"`
	Key       string `gorm:"type:varchar(191);unique;not null;comment:配置键名"`
	Value     string `gorm:"not null;comment:配置值"`
	CreatedAt int64  `gorm:"autoCreateTime;comment:创建时间"`
}

// InitStatus 初始化状态
type InitStatus struct {
	IsInitialized bool   `json:"is_initialized"`
	AdminAccount  string `json:"admin_account,omitempty"`
	// AdminEmail 仅用于兼容旧版 init.json，新保存请使用 AdminAccount
	AdminEmail string `json:"admin_email,omitempty"`
}

// SetupRequest 初始化设置请求
type SetupRequest struct {
	AdminAccount   string    `json:"admin_account"`
	AdminEmail     string    `json:"admin_email"` // 兼容旧前端；与 AdminAccount 二选一
	AdminPassword  string    `json:"admin_password" binding:"required,min=6"`
	DatabaseConfig *DBConfig `json:"database_config" binding:"required"`
	CacheType      string    `json:"cache_type"` // "memory", "file", "redis"
	CachePath      string    `json:"cache_path,omitempty"`
	// Redis 配置
	RedisHost     string `json:"redis_host,omitempty"`
	RedisPort     int    `json:"redis_port,omitempty"`
	RedisPassword string `json:"redis_password,omitempty"`
	RedisDB       int    `json:"redis_db,omitempty"`
}

// ResolvedAdminAccount 返回非空的站长登录名（admin_account 或兼容 admin_email）
func (r *SetupRequest) ResolvedAdminAccount() string {
	a := strings.TrimSpace(r.AdminAccount)
	if a != "" {
		return a
	}
	return strings.TrimSpace(r.AdminEmail)
}

// ErrAlreadyInitialized 系统已初始化时重复 setup 的错误。
var ErrAlreadyInitialized = errors.New("系统已经初始化，无法重复初始化")

// hasAdminUser 当前 DB 中是否存在管理员。DB 未就绪/表不存在时返回 false。
func hasAdminUser() bool {
	if DB == nil {
		return false
	}
	var count int64
	if err := DB.Model(&User{}).Where("is_admin = ?", 1).Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

// CheckInitStatus 检查系统是否已初始化。
//
// 双校验（任一为真即视为已初始化，fail-closed）：
//  1. 数据库中存在管理员账号 —— 权威依据，init.json 丢失也无法重跑向导抢注；
//  2. config/init.json 标记已初始化 —— DB 被换成空库时也不开放向导，
//     需运维手动删除 init.json 才能重新初始化。
//
// 返回值不包含管理员账号名，避免未登录接口泄露。
func CheckInitStatus() (*InitStatus, error) {
	if hasAdminUser() {
		return &InitStatus{IsInitialized: true}, nil
	}
	data, err := os.ReadFile("config/init.json")
	if err != nil {
		if os.IsNotExist(err) {
			return &InitStatus{IsInitialized: false}, nil
		}
		return nil, err
	}
	var status InitStatus
	if err := json.Unmarshal(data, &status); err != nil {
		// init.json 损坏：fail-closed，拒绝开放向导（DB 有管理员时上面已返回）
		return nil, fmt.Errorf("init.json 损坏，请手动修复或删除后重启: %w", err)
	}
	return &InitStatus{IsInitialized: status.IsInitialized}, nil
}

// SaveInitStatus 保存初始化状态
func SaveInitStatus(status *InitStatus) error {
	// 确保配置目录存在
	if err := os.MkdirAll("config", 0755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	// 不落盘管理员账号名，只存初始化标记
	data, err := json.MarshalIndent(&InitStatus{IsInitialized: status.IsInitialized}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化初始化状态失败: %w", err)
	}

	// 写入配置文件
	configFile := "config/init.json"
	if err := os.WriteFile(configFile, data, 0600); err != nil {
		return fmt.Errorf("写入初始化状态失败: %w", err)
	}

	return nil
}

// setupMu 串行化初始化，防止并发两个 setup 请求各建一个管理员。
var setupMu sync.Mutex

// PerformInitialSetup 执行初始化设置
func PerformInitialSetup(req *SetupRequest) error {
	setupMu.Lock()
	defer setupMu.Unlock()

	// 检查是否已经初始化（DB 管理员 + init.json 双校验）
	status, err := CheckInitStatus()
	if err != nil {
		return fmt.Errorf("检查初始化状态失败: %w", err)
	}
	if status.IsInitialized {
		return ErrAlreadyInitialized
	}

	adminAccount := req.ResolvedAdminAccount()
	if adminAccount == "" {
		return fmt.Errorf("请提供站长登录账号 admin_account")
	}
	if err := utils.ValidatePassword(req.AdminPassword); err != nil {
		return err
	}
	if req.DatabaseConfig == nil {
		return fmt.Errorf("缺少数据库配置")
	}

	// 初始化数据库（切换到向导所选 DB）
	if err := InitDBWithConfig(req.DatabaseConfig); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}

	// 切换 DB 后再次校验：目标库里若已有管理员，拒绝再建（防指向现有库抢注）
	if hasAdminUser() {
		return ErrAlreadyInitialized
	}

	hashedPassword, err := utils.HashPassword(req.AdminPassword)
	if err != nil {
		return fmt.Errorf("密码加密失败: %w", err)
	}

	// 创建默认配置
	defaultConfig := GetDefaultUserConfig()
	configJSON, err := defaultConfig.ToJSON()
	if err != nil {
		return fmt.Errorf("创建默认配置失败: %w", err)
	}

	admin := User{
		Email:        adminAccount,
		Password:     hashedPassword,
		Name:         "站长",
		GroupID:      1,
		IsAdmin:      1,
		Configs:      configJSON,
		RegisteredIP: "127.0.0.1",
	}

	if err := CreateUser(DB, &admin); err != nil {
		return fmt.Errorf("创建管理员账号失败: %w", err)
	}

	// 保存数据库配置到文件（含 DB 密码，0600）
	if err := saveDatabaseConfig(req.DatabaseConfig); err != nil {
		return fmt.Errorf("保存数据库配置失败: %w", err)
	}

	// 保存缓存配置（含 Redis 密码，0600）
	if err := saveCacheConfig(req.CacheType, req.CachePath, req.RedisHost, req.RedisPort, req.RedisPassword, req.RedisDB); err != nil {
		return fmt.Errorf("保存缓存配置失败: %w", err)
	}

	if err := SaveInitStatus(&InitStatus{IsInitialized: true}); err != nil {
		return fmt.Errorf("保存初始化状态失败: %w", err)
	}

	return nil
}

// saveDatabaseConfig 保存数据库配置到文件
func saveDatabaseConfig(config *DBConfig) error {
	// 确保配置目录存在
	if err := os.MkdirAll("config", 0755); err != nil {
		return err
	}

	// 序列化配置
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	// 写入配置文件
	configFile := "config/database.json"
	return os.WriteFile(configFile, data, 0600)
}

// LoadDatabaseConfigFromFile 从指定路径解析数据库配置（用于备份包校验，路径不受 cd 外约束）
func LoadDatabaseConfigFromFile(path string) (*DBConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var config DBConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	return &config, nil
}

// LoadDatabaseConfig 从文件加载数据库配置
func LoadDatabaseConfig() (*DBConfig, error) {
	configFile := "config/database.json"

	// 如果配置文件不存在，返回默认配置
	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		return GetDBConfigFromEnv(), nil
	}

	return LoadDatabaseConfigFromFile(configFile)
}

// saveCacheConfig 保存缓存配置（支持Redis参数）
func saveCacheConfig(cacheType, cachePath string, redisHost string, redisPort int, redisPassword string, redisDB int) error {
	// 确保配置目录存在
	if err := os.MkdirAll("config", 0755); err != nil {
		return err
	}

	config := map[string]interface{}{
		"type": cacheType,
		"path": cachePath,
	}

	// 如果是Redis类型，保存Redis连接参数
	if cacheType == "redis" {
		config["redis_host"] = redisHost
		config["redis_port"] = redisPort
		config["redis_password"] = redisPassword
		config["redis_db"] = redisDB
	}

	// 序列化配置
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	// 写入配置文件
	configFile := "config/cache.json"
	return os.WriteFile(configFile, data, 0600)
}

// LoadCacheConfig 加载缓存配置（支持Redis参数）
// 优先级：config/cache.json > 环境变量（容器部署）> 默认内存缓存
func LoadCacheConfig() (map[string]string, error) {
	configFile := "config/cache.json"

	// 如果配置文件不存在，尝试环境变量（Docker/容器部署场景）
	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		if cacheType := strings.TrimSpace(os.Getenv("CACHE_TYPE")); cacheType != "" {
			return map[string]string{
				"type":           cacheType,
				"path":           os.Getenv("CACHE_PATH"),
				"redis_host":     os.Getenv("REDIS_HOST"),
				"redis_port":     os.Getenv("REDIS_PORT"),
				"redis_password": os.Getenv("REDIS_PASSWORD"),
				"redis_db":       os.Getenv("REDIS_DB"),
			}, nil
		}
		return map[string]string{
			"type": "memory",
			"path": "",
		}, nil
	}

	// 读取配置文件
	data, err := os.ReadFile(configFile)
	if err != nil {
		return nil, err
	}

	// 解析配置
	var configRaw map[string]interface{}
	if err := json.Unmarshal(data, &configRaw); err != nil {
		return nil, err
	}

	// 转换为 map[string]string
	config := make(map[string]string)
	for k, v := range configRaw {
		switch val := v.(type) {
		case string:
			config[k] = val
		case float64:
			config[k] = fmt.Sprintf("%.0f", val)
		default:
			config[k] = fmt.Sprint(val)
		}
	}

	return config, nil
}
