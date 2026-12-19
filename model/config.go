package model

import (
	"Slink/cache"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// Config 系统配置表
// 存储系统运行所需的配置项
type Config struct {
	ID          uint      `gorm:"primaryKey;autoIncrement;comment:配置ID"`
	ConfigKey   string    `gorm:"type:varchar(191);unique;not null;column:config_key;comment:配置键名"`
	Value       string    `gorm:"not null;comment:配置值"`
	Description string    `gorm:"comment:配置描述"`
	CreatedAt   time.Time `gorm:"autoCreateTime;comment:创建时间"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime;comment:更新时间"`
}

// 指定表名
func (Config) TableName() string {
	return "configs"
}

// CreateConfig 创建配置
func CreateConfig(db *gorm.DB, config *Config) error {
	return db.Create(config).Error
}

// GetConfigByID 根据ID获取配置
func GetConfigByID(db *gorm.DB, id uint) (*Config, error) {
	var config Config
	err := db.First(&config, id).Error
	if err != nil {
		return nil, err
	}
	return &config, nil
}

// GetConfigByKey 根据Key获取配置
func GetConfigByKey(db *gorm.DB, key string) (*Config, error) {
	var config Config
	res := db.Where("config_key = ?", key).Limit(1).Find(&config)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &config, nil
}

// GetAllConfigs 获取所有配置
func GetAllConfigs(db *gorm.DB) ([]Config, error) {
	var configs []Config
	err := db.Find(&configs).Error
	return configs, err
}

// UpdateConfig 更新配置
func UpdateConfig(db *gorm.DB, config *Config) error {
	return db.Save(config).Error
}

// UpdateConfigByKey 根据Key更新配置
func UpdateConfigByKey(db *gorm.DB, key string, value string) error {
	return db.Model(&Config{}).Where("config_key = ?", key).Update("value", value).Error
}

// DeleteConfigByKey 根据Key删除配置
func DeleteConfigByKey(db *gorm.DB, key string) error {
	return db.Where("config_key = ?", key).Delete(&Config{}).Error
}

// 配置读取缓存（两级）：
//
//	L1 进程内 sync.Map(5s TTL)——热路径零网络开销;
//	L2 全局 cache.GlobalCache——配置 Redis 时数据落 Redis,多实例共享。
//
// 图片访问等热路径每请求会读多次配置（如防盗链开关）,
// 直连 Postgres/MySQL 时每次往返都要毫秒级,缓存可消除。
const (
	configCacheKeyPrefix = "slink:cfg:"
	configCacheTTL       = 5 * time.Second
)

type configCacheEntry struct {
	value string
	at    time.Time
}

var configL1 sync.Map // key: string(configKey)

// InvalidateConfigCache 使配置缓存失效（配置更新时调用；key 为空表示全部失效）
func InvalidateConfigCache(key string) {
	if key == "" {
		configL1.Range(func(k, _ any) bool { configL1.Delete(k); return true })
		if cache.GlobalCache != nil {
			_ = cache.GlobalCache.Clear()
		}
		return
	}
	configL1.Delete(key)
	if cache.GlobalCache != nil {
		_ = cache.GlobalCache.Delete(configCacheKeyPrefix + key)
	}
}

// GetConfigValue 通过 key 获取配置值（用 Find 而非 First，避免键不存在时 GORM 打印 record not found）
func GetConfigValue(db *gorm.DB, key string) (string, error) {
	// L1:进程内
	if v, ok := configL1.Load(key); ok {
		e := v.(configCacheEntry)
		if time.Since(e.at) < configCacheTTL {
			return e.value, nil
		}
		configL1.Delete(key)
	}

	// L2:全局缓存（Redis/文件/内存）
	cacheKey := configCacheKeyPrefix + key
	if cache.GlobalCache != nil {
		if v, err := cache.GlobalCache.Get(cacheKey); err == nil && v != nil {
			if s, ok := v.(string); ok {
				configL1.Store(key, configCacheEntry{value: s, at: time.Now()})
				return s, nil
			}
		}
	}

	var cfg Config
	res := db.Where("config_key = ?", key).Limit(1).Find(&cfg)
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected == 0 {
		return "", gorm.ErrRecordNotFound
	}
	if cache.GlobalCache != nil {
		_ = cache.GlobalCache.Set(cacheKey, cfg.Value, configCacheTTL)
	}
	configL1.Store(key, configCacheEntry{value: cfg.Value, at: time.Now()})
	return cfg.Value, nil
}

// SetConfigValue 设置配置值
func SetConfigValue(db *gorm.DB, key string, value string) error {
	InvalidateConfigCache(key)
	var cfg Config
	res := db.Where("config_key = ?", key).Limit(1).Find(&cfg)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		cfg = Config{
			ConfigKey: key,
			Value:     value,
		}
		return db.Create(&cfg).Error
	}
	return db.Model(&cfg).Update("value", value).Error
}

// DeleteConfig 删除配置
func DeleteConfig(db *gorm.DB, id uint) error {
	return db.Delete(&Config{}, id).Error
}

// UpdateConfigs 批量更新配置（upsert）。
// 键不存在时插入（此前只 UPDATE，站点信息等未种子化的键保存静默写 0 行）；
// 用 map 更新绕开 GORM 结构体零值忽略，字符串配置可清空（如防盗链域名）。
// default_storage_gb 与 user_initial_capacity 互相同步，保持同一口径：
// 前者是首页展示的 GB 数，后者是建用户实际用的字节数。
func UpdateConfigs(db *gorm.DB, configs []Config) error {
	InvalidateConfigCache("") // 全部失效
	configs = syncCapacityConfigs(configs)
	return db.Transaction(func(tx *gorm.DB) error {
		for _, cfg := range configs {
			if cfg.ConfigKey == "" {
				continue
			}
			updates := map[string]interface{}{"value": cfg.Value}
			if cfg.Description != "" {
				updates["description"] = cfg.Description
			}
			res := tx.Model(&Config{}).Where("config_key = ?", cfg.ConfigKey).Updates(updates)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				row := Config{ConfigKey: cfg.ConfigKey, Value: cfg.Value, Description: cfg.Description}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// syncCapacityConfigs 让 default_storage_gb / user_initial_capacity 保持一致：
// 只收到其一时补齐另一键；两者都收到时以字节数 user_initial_capacity 为准。
func syncCapacityConfigs(configs []Config) []Config {
	var capVal, gbVal *string
	for i := range configs {
		switch configs[i].ConfigKey {
		case "user_initial_capacity":
			v := configs[i].Value
			capVal = &v
		case "default_storage_gb":
			v := configs[i].Value
			gbVal = &v
		}
	}
	if capVal != nil {
		gb := "0"
		if f, err := strconv.ParseFloat(strings.TrimSpace(*capVal), 64); err == nil && f > 0 {
			gb = strconv.FormatFloat(f/(1024*1024*1024), 'f', -1, 64)
		}
		if gbVal == nil {
			configs = append(configs, Config{ConfigKey: "default_storage_gb", Value: gb, Description: "默认存储空间(GB)"})
		} else {
			for i := range configs {
				if configs[i].ConfigKey == "default_storage_gb" {
					configs[i].Value = gb
				}
			}
		}
	} else if gbVal != nil {
		capacity := "0"
		if f, err := strconv.ParseFloat(strings.TrimSpace(*gbVal), 64); err == nil && f > 0 {
			capacity = strconv.FormatInt(int64(f*1024*1024*1024), 10)
		}
		configs = append(configs, Config{ConfigKey: "user_initial_capacity", Value: capacity, Description: "新注册用户默认存储空间(字节,0表示无限制,默认5GiB)"})
	}
	return configs
}

func InitConfigTable(db *gorm.DB) error {
	return db.AutoMigrate(&Config{})
}

// 默认配置项
var defaultConfigs = []Config{
	{ConfigKey: "default_storage_gb", Value: "5", Description: "默认存储空间(GB)"},
	{ConfigKey: "enable_register", Value: "false", Description: "是否开启注册（个人图床固定关闭）"},
	{ConfigKey: "enable_gallery", Value: "true", Description: "是否启用画廊"},
	{ConfigKey: "enable_api", Value: "true", Description: "是否启用接口"},
	{ConfigKey: "guest_upload", Value: "false", Description: "是否允许游客上传"},
	{ConfigKey: "email_verify", Value: "false", Description: "是否开启邮箱验证"},
	{ConfigKey: "enable_antihotlink", Value: "false", Description: "是否启用防盗链"},
	{ConfigKey: "antihotlink_domains", Value: "", Description: "防盗链允许的域名列表（逗号分隔）"},
	{ConfigKey: "antihotlink_allow_empty", Value: "true", Description: "是否允许空Referer"},
	{ConfigKey: "user_initial_capacity", Value: "5368709120", Description: "新注册用户默认存储空间(字节,0表示无限制,默认5GiB)"},
	{ConfigKey: "app_name", Value: "Slink", Description: "站点名称"},
	{ConfigKey: "site_description", Value: "个人图床", Description: "站点描述"},
	{ConfigKey: "site_notice", Value: "", Description: "站点公告"},
	{ConfigKey: "icp_no", Value: "", Description: "ICP备案号"},
}

// GetDefaultUserCapacityBytes 读取"新注册用户默认存储空间"配置(单位:字节)
// 配置缺失或无法解析时返回 0(无限制);配置值兼容历史小数字符串(如 "5120000.00")
func GetDefaultUserCapacityBytes(db *gorm.DB) uint64 {
	val, err := GetConfigValue(db, "user_initial_capacity")
	if err != nil {
		// 兼容只配了 default_storage_gb 的存量库
		if gb, gerr := GetConfigValue(db, "default_storage_gb"); gerr == nil {
			if f, ferr := strconv.ParseFloat(strings.TrimSpace(gb), 64); ferr == nil && f > 0 {
				return uint64(f * 1024 * 1024 * 1024)
			}
		}
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return uint64(f)
}

// InitDefaultConfigs 检查并初始化默认配置
func InitDefaultConfigs(db *gorm.DB) error {
	// 逐键补齐缺失的默认配置：存量库升级后新增的键（如站点信息）
	// 也能落库，已有值不覆盖。
	for _, cfg := range defaultConfigs {
		var existing Config
		res := db.Where("config_key = ?", cfg.ConfigKey).Limit(1).Find(&existing)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			row := cfg
			if err := db.Create(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// PublicConfigKeys 是允许未登录访问的配置键白名单（/api/base_config）。
// 前端 stores/user.ts 实际只用这几个开关；mail(SMTP 密码)、
// antihotlink_domains 等敏感/内部配置绝不能出现在公开接口里。
var PublicConfigKeys = map[string]bool{
	"enable_register":    true,
	"enable_gallery":     true,
	"enable_api":         true,
	"guest_upload":       true,
	"email_verify":       true,
	"default_storage_gb": true,
	"app_name":           true,
	"site_description":   true,
	"site_notice":        true,
	"icp_no":             true,
}

// FilterPublicConfigs 从全部配置中筛出公开白名单内的项。
func FilterPublicConfigs(configs []Config) []Config {
	out := make([]Config, 0, len(PublicConfigKeys))
	for _, cfg := range configs {
		if PublicConfigKeys[cfg.ConfigKey] {
			out = append(out, cfg)
		}
	}
	return out
}

// GetPublicConfigs 读取公开配置（白名单过滤后）。
func GetPublicConfigs(db *gorm.DB) ([]Config, error) {
	configs, err := GetAllConfigs(db)
	if err != nil {
		return nil, err
	}
	return FilterPublicConfigs(configs), nil
}
