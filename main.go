package main

import (
	"Slink/api"
	"Slink/applog"
	"Slink/cache"
	"Slink/middleware"
	"Slink/model"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// main 程序入口点
// 负责初始化数据库、配置中间件并启动HTTP服务
func main() {
	applog.Init()

	// JWT 密钥：环境变量优先；未设置时自动生成并持久化到数据目录，
	// 单文件直接运行零配置。显式设置但过短仍拒绝启动。
	if err := ensureJWTSecret(); err != nil {
		applog.Logger.Error("拒绝启动", "error", err)
		os.Exit(1)
	}
	if err := middleware.ValidateJWTSecret(); err != nil {
		applog.Logger.Error("拒绝启动", "error", err)
		os.Exit(1)
	}

	// 初始化数据库连接
	initializeDatabase()

	// 初始化缓存
	initializeCache()

	// 创建Gin引擎并配置路由（favicon/CORS/InitGuard 在 SetupRouter 内、路由注册前挂载）
	r := SetupRouter()

	defer api.ShutdownPlugins()

	// 启动HTTP服务器
	startServer(r)
}

// initializeCache 初始化缓存实例
func initializeCache() {
	config, err := model.LoadCacheConfig()
	if err != nil {
		applog.Logger.Warn("加载缓存配置失败，使用默认内存缓存", "error", err)
		cache.GlobalCache = cache.NewMemoryCache()
		return
	}

	cacheType := cache.CacheType(config["type"])
	if cacheType == "" {
		cacheType = cache.CacheTypeMemory
	}

	if _, err := cache.InitCache(cacheType, config); err != nil {
		applog.Logger.Warn("初始化缓存失败，降级为内存缓存", "type", cacheType, "error", err)
		cache.GlobalCache = cache.NewMemoryCache()
	}
	applog.Logger.Info("缓存初始化成功", "type", cacheType)
}

// initializeDatabase 初始化数据库连接
// 加载数据库配置并建立连接
func initializeDatabase() {
	dbConfig, err := model.LoadDatabaseConfig()
	if err != nil {
		panic(fmt.Sprintf("加载数据库配置失败: %v", err))
	}

	if err := model.InitDBWithConfig(dbConfig); err != nil {
		panic(fmt.Sprintf("数据库初始化失败: %v", err))
	}
}

// configureCORSMiddleware 配置 CORS。
// 默认不启用跨域（前端同源部署不需要）；确需跨域时用
// SLINK_CORS_ORIGINS=https://a.example,https://b.example 显式配置白名单。
// 不再默认 AllowOrigins: *。
func configureCORSMiddleware(r *gin.Engine) {
	raw := strings.TrimSpace(os.Getenv("SLINK_CORS_ORIGINS"))
	if raw == "" {
		return
	}
	var origins []string
	for _, o := range strings.Split(raw, ",") {
		if o = strings.TrimSpace(o); o != "" {
			origins = append(origins, o)
		}
	}
	if len(origins) == 0 {
		return
	}
	config := cors.Config{
		AllowOrigins:     origins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "HEAD"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Requested-With"},
		ExposeHeaders:    []string{"Content-Length", "Content-Type"},
		AllowCredentials: false, // 认证走 Authorization 头，不用 Cookie
		MaxAge:           12 * time.Hour,
	}
	r.Use(cors.New(config))
}

// startServer 启动HTTP服务器
// 在指定端口监听并处理请求（环境变量 SLINK_ADDR，默认 :8080）
func startServer(r *gin.Engine) {
	addr := strings.TrimSpace(os.Getenv("SLINK_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr:    addr,
		Handler: r,
		// 防 Slowloris：请求头必须在 10s 内发完
		ReadHeaderTimeout: 10 * time.Second,
		// 读/写超时给大文件上传与备份导出留足时间（慢网 600MB 备份），
		// 同时避免连接被无限占用
		ReadTimeout:    15 * time.Minute,
		WriteTimeout:   15 * time.Minute,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 1 << 20,
	}
	applog.Logger.Info("HTTP 服务监听中", "addr", addr)
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case sig := <-sigCh:
		applog.Logger.Info("收到退出信号，正在关闭 HTTP 服务", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			applog.Logger.Warn("HTTP 服务优雅关闭超时，强制关闭", "error", err)
			_ = srv.Close()
		}
		if err := <-errCh; err != nil && err != http.ErrServerClosed {
			applog.Logger.Error("HTTP 服务退出", "error", err)
			panic(err)
		}
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			applog.Logger.Error("HTTP 服务退出", "error", err)
			panic(err)
		}
	}
}

// ensureJWTSecret 未设置 SLINK_JWT_SECRET 时从数据目录读取或生成密钥。
func ensureJWTSecret() error {
	if os.Getenv("SLINK_JWT_SECRET") != "" {
		return nil
	}
	dir := strings.TrimSpace(os.Getenv("SLINK_DATA_DIR"))
	if dir == "" {
		dir = "data"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := dir + "/.jwt_secret"
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) >= 32 {
		return os.Setenv("SLINK_JWT_SECRET", strings.TrimSpace(string(b)))
	}
	buf := make([]byte, 48)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	secret := hex.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return err
	}
	return os.Setenv("SLINK_JWT_SECRET", secret)
}
