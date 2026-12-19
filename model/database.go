package model

import (
	"embed"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"

	sqliteDriver "github.com/glebarez/sqlite"
	mysqlDriver "gorm.io/driver/mysql"
	postgresDriver "gorm.io/driver/postgres"
	sqlserverDriver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
)

//go:embed sql/*.sql
var sqlFiles embed.FS

// DBConfig 数据库配置
// 存储连接各种数据库所需的配置信息
type DBConfig struct {
	Type     string // sqlite, mysql, postgres, sqlserver
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
	SSLMode  string // for postgres
	Charset  string // for mysql
}

// GetDBConfigFromEnv 从环境变量获取数据库配置
// 支持通过环境变量配置数据库连接参数
func GetDBConfigFromEnv() *DBConfig {
	dbType := os.Getenv("DB_TYPE")
	if dbType == "" {
		dbType = "sqlite"
	}

	config := &DBConfig{
		Type:     dbType,
		Host:     os.Getenv("DB_HOST"),
		User:     os.Getenv("DB_USER"),
		Password: os.Getenv("DB_PASSWORD"),
		DBName:   os.Getenv("DB_NAME"),
		SSLMode:  os.Getenv("DB_SSLMODE"),
		Charset:  os.Getenv("DB_CHARSET"),
	}

	// 设置默认值
	if config.Host == "" {
		config.Host = "localhost"
	}
	if config.SSLMode == "" {
		config.SSLMode = "disable"
	}
	if config.Charset == "" {
		config.Charset = "utf8mb4"
	}
	if config.DBName == "" {
		config.DBName = "data.db"
	}

	// 解析端口
	portStr := os.Getenv("DB_PORT")
	if portStr != "" {
		fmt.Sscanf(portStr, "%d", &config.Port)
	} else {
		// 设置默认端口
		switch config.Type {
		case "mysql":
			config.Port = 3306
		case "postgres", "postgresql":
			config.Port = 5432
		case "sqlserver", "mssql":
			config.Port = 1433
		}
	}

	return config
}

var dbIdentifierRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// ValidateDBIdentifier 校验数据库名标识符（建库语句拼接前必须通过，防注入）
func ValidateDBIdentifier(name string) error {
	if !dbIdentifierRe.MatchString(name) {
		return fmt.Errorf("数据库名不合法（仅允许字母/数字/下划线/连字符，1-64 字符）: %q", name)
	}
	return nil
}

var allowedCharsets = map[string]bool{
	"utf8mb4": true, "utf8": true, "utf8mb3": true, "latin1": true,
	"ascii": true, "binary": true, "gbk": true, "gb2312": true,
}

// ValidateCharset MySQL 字符集白名单
func ValidateCharset(charset string) error {
	if charset == "" {
		return nil
	}
	if !allowedCharsets[strings.ToLower(charset)] {
		return fmt.Errorf("不支持的字符集: %q", charset)
	}
	return nil
}

var allowedSSLModes = map[string]bool{
	"disable": true, "require": true, "verify-ca": true,
	"verify-full": true, "prefer": true, "allow": true,
}

// validateDBConfig 连接前统一校验，防 DSN/建库语句注入
func validateDBConfig(config *DBConfig) error {
	if config == nil {
		return fmt.Errorf("数据库配置为空")
	}
	t := strings.ToLower(strings.TrimSpace(config.Type))
	switch t {
	case "", "sqlite", "sqlite3":
		return nil
	case "mysql", "postgres", "postgresql", "sqlserver", "mssql":
	default:
		return fmt.Errorf("不支持的数据库类型: %q", config.Type)
	}
	if err := ValidateDBIdentifier(config.DBName); err != nil {
		return err
	}
	if err := ValidateCharset(config.Charset); err != nil {
		return err
	}
	if config.SSLMode != "" && !allowedSSLModes[strings.ToLower(config.SSLMode)] {
		return fmt.Errorf("不支持的 sslmode: %q", config.SSLMode)
	}
	if config.Port < 0 || config.Port > 65535 {
		return fmt.Errorf("数据库端口不合法: %d", config.Port)
	}
	if h := strings.TrimSpace(config.Host); h != "" {
		if strings.ContainsAny(h, " \t\r\n/@?#") {
			return fmt.Errorf("数据库主机不合法: %q", config.Host)
		}
		_ = net.ParseIP(h) // IP 或主机名均可，仅做字符集拦截
	}
	if strings.ContainsAny(config.User, " \t\r\n@:/?#") {
		return fmt.Errorf("数据库用户名包含非法字符")
	}
	return nil
}

// pgDSN 构造 PostgreSQL DSN（值单引号包裹并转义，防注入）
func pgDSN(config *DBConfig, dbName string) string {
	q := func(v string) string {
		v = strings.ReplaceAll(v, "\\", "\\\\")
		v = strings.ReplaceAll(v, "'", "\\'")
		return "'" + v + "'"
	}
	ssl := config.SSLMode
	if ssl == "" {
		ssl = "disable"
	}
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=%s connect_timeout=5",
		q(config.Host), config.Port, q(config.User), q(config.Password), q(dbName), q(ssl))
}

// sqlServerDSN 构造 SQL Server DSN（URL 编码凭据，防注入）
func sqlServerDSN(config *DBConfig, dbName string) string {
	u := &url.URL{
		Scheme: "sqlserver",
		User:   url.UserPassword(config.User, config.Password),
		Host:   net.JoinHostPort(config.Host, fmt.Sprintf("%d", config.Port)),
	}
	q := url.Values{}
	q.Set("database", dbName)
	q.Set("connection timeout", "5")
	u.RawQuery = q.Encode()
	return u.String()
}

// InitDBWithConfig 使用配置初始化数据库
// 根据配置类型连接相应的数据库并执行初始化SQL
func InitDBWithConfig(config *DBConfig) error {
	if err := validateDBConfig(config); err != nil {
		return err
	}
	var db *gorm.DB
	var err error

	switch strings.ToLower(strings.TrimSpace(config.Type)) {
	case "mysql":
		db, err = InitMySQL(config)
	case "postgres", "postgresql":
		db, err = InitPostgreSQL(config)
	case "sqlserver", "mssql":
		db, err = InitSQLServer(config)
	case "", "sqlite", "sqlite3":
		db, err = InitSQLite(config)
	default:
		return fmt.Errorf("不支持的数据库类型: %q", config.Type)
	}

	if err != nil {
		return fmt.Errorf("数据库初始化失败: %w", err)
	}

	DB = db

	// 自动迁移所有表
	if err := migrateAllTables(db); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	return nil
}

// migrateAllTables 自动迁移所有模型表
func migrateAllTables(db *gorm.DB) error {
	tables := []interface{}{
		&User{},
		&Config{},
		&Groups{},
		&PersonalAccessToken{},
		&GroupStrategy{},
		&UserStrategy{},
		&Strategies{},
		&Images{},
		&Share{},
		&GlobalUploadPolicy{},
		&UploadPolicyGroup{},
		&ImageMetadata{},
		&ImageTag{},
	}
	for _, t := range tables {
		if err := db.AutoMigrate(t); err != nil {
			return err
		}
	}

	// 初始化默认数据
	if err := initAllDefaultData(db); err != nil {
		return err
	}

	return nil
}

// initAllDefaultData 初始化所有默认数据
func initAllDefaultData(db *gorm.DB) error {
	if err := InitDefaultConfigs(db); err != nil {
		return err
	}
	if err := InitDefaultGroups(db); err != nil {
		return err
	}
	if err := InitDefaultStrategies(db); err != nil {
		return err
	}
	if err := InitDefaultUploadPolicyGroup(db); err != nil {
		return err
	}
	if err := MigrateLegacyUploadPolicy(db); err != nil {
		return err
	}
	if err := EnsureUploadPolicySeeded(db); err != nil {
		return err
	}
	// 迁移现有用户（旧 group_id=0 的用户）
	db.Model(&User{}).Where("group_id = ?", 0).Update("group_id", 1)
	// 注意：不再自动创建 admin@slink.org/123456 默认管理员（固定口令属于后门账号），
	// 管理员一律由 /api/init/setup 初始化流程创建。
	return nil
}

// CloseDB 关闭全局连接并将 DB 置空，便于全量恢复后重新 InitDBWithConfig。
func CloseDB() error {
	if DB == nil {
		return nil
	}
	sq, err := DB.DB()
	if err != nil {
		DB = nil
		return err
	}
	err = sq.Close()
	DB = nil
	return err
}

// TestDBConnection 仅测试数据库连通性：打开连接并 Ping 后立即关闭。
// 不创建数据库、不执行迁移、不修改全局 DB（供初始化向导的"测试连接"使用，
// 避免测试动作污染正在运行的系统或目标库）。
func TestDBConnection(config *DBConfig) error {
	if err := validateDBConfig(config); err != nil {
		return err
	}
	var db *gorm.DB
	var err error

	switch strings.ToLower(strings.TrimSpace(config.Type)) {
	case "mysql":
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/?charset=%s&parseTime=True&loc=Local&timeout=5s",
			config.User, config.Password, config.Host, config.Port, config.Charset)
		db, err = gorm.Open(mysqlDriver.Open(dsn), &gorm.Config{})
	case "postgres", "postgresql":
		dsn := pgDSN(config, "postgres")
		db, err = gorm.Open(postgresDriver.Open(dsn), &gorm.Config{})
	case "sqlserver", "mssql":
		dsn := sqlServerDSN(config, "master")
		db, err = gorm.Open(sqlserverDriver.Open(dsn), &gorm.Config{})
	case "", "sqlite", "sqlite3":
		// SQLite 无需网络连接，仅校验能否打开（目录可写性由正式初始化保证）
		db, err = gorm.Open(sqliteDriver.Open(config.DBName), &gorm.Config{})
	}
	if err != nil {
		return fmt.Errorf("连接失败: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("获取连接失败: %w", err)
	}
	defer sqlDB.Close()

	if err := sqlDB.Ping(); err != nil {
		return fmt.Errorf("Ping 失败: %w", err)
	}
	return nil
}

// executeSQLFile 执行SQL文件
// 从sql目录读取并执行对应的SQL初始化脚本
func executeSQLFile(db *gorm.DB, dbType string) error {
	sqlFileName := fmt.Sprintf("sql/%s.sql", dbType)
	if dbType == "sqlite" {
		return nil // SQLite使用GORM AutoMigrate
	}

	data, err := sqlFiles.ReadFile(sqlFileName)
	if err != nil {
		return fmt.Errorf("读取SQL文件失败: %w", err)
	}

	// 执行SQL语句
	sqlContent := string(data)
	if err := db.Exec(sqlContent).Error; err != nil {
		return fmt.Errorf("执行SQL失败: %w", err)
	}

	return nil
}

// initDefaultData 初始化默认数据（SQLite专用）
// 创建系统运行所需的初始配置数据
func initDefaultData(db *gorm.DB) error {
	// 初始化默认配置
	if err := InitDefaultConfigs(db); err != nil {
		return err
	}

	// 初始化默认用户组
	if err := InitDefaultGroups(db); err != nil {
		return err
	}

	// 初始化默认存储策略
	if err := InitDefaultStrategies(db); err != nil {
		return err
	}

	return nil
}
