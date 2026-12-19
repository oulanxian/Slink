package main

import (
	"Slink/api"
	"Slink/middleware"
	"Slink/model"
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/thinkerou/favicon"
)

func SetupRouter() *gin.Engine {
	r := gin.New()
	// 只信任本机反代（nginx）的 X-Forwarded-For，防止伪造 ClientIP 绕限流/污染日志；
	// 特殊部署可用 SLINK_TRUSTED_PROXIES 覆盖（逗号分隔，"none" 表示不信任任何代理）。
	if raw := strings.TrimSpace(os.Getenv("SLINK_TRUSTED_PROXIES")); raw == "none" {
		_ = r.SetTrustedProxies(nil)
	} else if raw != "" {
		var proxies []string
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				proxies = append(proxies, p)
			}
		}
		_ = r.SetTrustedProxies(proxies)
	} else {
		_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	}
	r.Use(gin.Recovery())
	r.Use(middleware.RequestLogger())
	// 以下中间件必须在注册任何路由之前 Use，否则对已注册路由不生效
	//（gin 的中间件链在路由注册时固化，事后 Use 不会回溯）
	r.Use(favicon.New("SlinkWeb/dist/favicon.ico"))
	configureCORSMiddleware(r)
	r.Use(InitGuard())
	configureStaticFiles(r)
	r.GET("/health", healthCheck)

	apiGroup := r.Group("/api")
	{
		initGroup := apiGroup.Group("/init")
		{
			initGroup.GET("/status", api.GetInitStatus)
			initGroup.POST("/setup", api.PerformSetup)
			initGroup.POST("/test-db", api.TestDatabaseConnection)
			initGroup.POST("/test-redis", api.TestRedisConnection)
		}
		apiGroup.GET("/base_config", getBaseConfig)
		apiGroup.POST("/register", api.Register)
		apiGroup.POST("/login", api.Login)

		configureImageRoutes(apiGroup)
		configureUserRoutes(apiGroup)
		configureTokenRoutes(apiGroup)
		configureShareRoutes(apiGroup)
		configurePhotoRoutes(apiGroup)
		api.RegisterPluginRoutes(apiGroup)
		apiGroup.POST("/share/:code", api.GetShare)
		configureAdminRoutes(apiGroup)
		configureStorageRoutes(apiGroup)
	}
	configureFrontendRoutes(r)
	return r
}

func configureStaticFiles(r *gin.Engine) {
	r.GET("/static/*filepath", api.ServeProtectedImage)
}

func configureImageRoutes(apiGroup *gin.RouterGroup) {
	imgGroup := apiGroup.Group("/image")
	imgGroup.Use(middleware.JWTOrBearerAuthMiddleware())
	{
		imgGroup.POST("/upload", api.UploadImage)
		imgGroup.POST("/upload-v2", api.UploadImageV2)
		imgGroup.POST("/upload-url", api.UploadImageFromURL)
		imgGroup.POST("/upload-url-v2", api.UploadImageFromURLV2)
		imgGroup.GET("/list", api.GetImages)
		imgGroup.DELETE("/:id", api.DeleteImage)
		imgGroup.POST("/batch-delete", api.BatchDeleteImages)
		imgGroup.PUT("/:id/rename", api.RenameImage)
		imgGroup.GET("/:id/qrcode", api.GenerateQRCode)
		imgGroup.GET("/:id/qrcode-base64", api.GenerateQRCodeBase64)
		imgGroup.GET("/config", api.GetUserGroupConfig)
		imgGroup.GET("/rate-limit", api.GetRateLimitInfo)
	}
}

func configureUserRoutes(apiGroup *gin.RouterGroup) {
	userGroup := apiGroup.Group("/user")
	userGroup.Use(middleware.JWTAuthMiddleware())
	{
		userGroup.GET("/info", api.GetCurrentUser)
		userGroup.GET("/config", api.GetUserConfig)
		userGroup.PUT("/info", middleware.RequireOldPasswordForChange(), api.UpdateUserConfig)
		userGroup.GET("/dashboard", api.Dashboard)
	}
}

func configureTokenRoutes(apiGroup *gin.RouterGroup) {
	tokenGroup := apiGroup.Group("/tokens")
	tokenGroup.Use(middleware.JWTAuthMiddleware())
	{
		tokenGroup.POST("/", api.CreateToken)
		tokenGroup.GET("/", api.GetTokens)
		tokenGroup.DELETE("/:id", api.DeleteToken)
	}
}

func configureShareRoutes(apiGroup *gin.RouterGroup) {
	shareGroup := apiGroup.Group("/shares")
	shareGroup.Use(middleware.JWTAuthMiddleware())
	{
		shareGroup.POST("/", api.CreateShare)
		shareGroup.GET("/my", api.GetMyShares)
		shareGroup.DELETE("/:id", api.DeleteShareByID)
		shareGroup.PUT("/:id/status", api.UpdateShareStatus)
	}
}

func configurePhotoRoutes(apiGroup *gin.RouterGroup) {
	// 缩略图自带私有签名/登录态校验，<img> 直用，不挂 JWT 中间件
	apiGroup.GET("/photos/thumbnail/:id", api.ServePhotoThumbnail)
	photoGroup := apiGroup.Group("/photos")
	photoGroup.Use(middleware.JWTAuthMiddleware())
	{
		photoGroup.GET("/timeline", api.GetPhotoTimeline)
		photoGroup.GET("/memories", api.GetPhotoMemories)
		photoGroup.GET("/albums/smart", api.GetSmartAlbums)
		photoGroup.GET("/albums/smart/:key/images", api.GetSmartAlbumImages)
		photoGroup.GET("/duplicates", api.GetPhotoDuplicates)
		photoGroup.GET("/search", api.SearchPhotos)
		photoGroup.GET("/search_text", api.SearchPhotoText)
		photoGroup.GET("/persons", api.GetPhotoPersons)
		photoGroup.POST("/persons/merge", api.MergePersons)
		photoGroup.GET("/persons/:id/images", api.GetPersonImages)
		photoGroup.POST("/persons/:id/rename", api.RenamePerson)
		photoGroup.GET("/tags", api.GetPhotoTags)
		photoGroup.GET("/tags/:tag/images", api.GetTagImages)
		photoGroup.POST("/:id/inpaint", api.InpaintPhoto)
		photoGroup.POST("/:id/upscale", api.UpscalePhoto)
		photoGroup.GET("/:id/similar", api.SimilarPhotos)
		photoGroup.POST("/:id/favorite", api.TogglePhotoFavorite)
	}
}

func configureAdminRoutes(apiGroup *gin.RouterGroup) {
	adminGroup := apiGroup.Group("/admin")
	adminGroup.Use(middleware.JWTAuthMiddleware())
	adminGroup.Use(middleware.AdminAuthMiddleware())
	{
		adminGroup.GET("/configs", api.GetConfigs)
		adminGroup.PUT("/configs", api.UpdateConfigs)
		adminGroup.GET("/upload-policy", api.GetUploadPolicy)
		adminGroup.PUT("/upload-policy", api.UpdateUploadPolicy)

		adminGroup.GET("/policy-groups", api.GetUploadPolicyGroups)
		adminGroup.POST("/policy-groups", api.CreateUploadPolicyGroup)
		adminGroup.GET("/policy-groups/:id", api.GetUploadPolicyGroup)
		adminGroup.PUT("/policy-groups/:id", api.UpdateUploadPolicyGroup)
		adminGroup.DELETE("/policy-groups/:id", api.DeleteUploadPolicyGroup)
		adminGroup.PUT("/policy-groups/:id/set-default", api.SetDefaultPolicyGroup)

		adminGroup.GET("/backup/export", api.ExportFullBackup)
		adminGroup.POST("/backup/import", api.ImportFullBackup)
		adminGroup.GET("/stats", api.GetSystemStats)
		adminGroup.GET("/images", api.AdminGetImages)
		adminGroup.POST("/photos/backfill", api.BackfillPhotos)
		adminGroup.POST("/photos/embed-backfill", api.EmbedBackfillPhotos)
		adminGroup.POST("/photos/plugin-backfill", api.PluginBackfillPhotos)

		adminGroup.GET("/users", api.GetUsers)
		adminGroup.POST("/users", api.CreateUser)
		adminGroup.GET("/users/:id", api.GetUser)
		adminGroup.PUT("/users/:id", api.UpdateUser)
		adminGroup.DELETE("/users/:id", api.DeleteUser)
		adminGroup.GET("/users/:id/images", api.GetUserImages)
		adminGroup.PUT("/users/:id/policy-group", api.SetUserPolicyGroup)
		adminGroup.GET("/users/:id/strategies", api.GetUserStrategies)
		adminGroup.POST("/users/:id/strategies", api.AssignStrategiesToUser)
		adminGroup.DELETE("/users/:id/strategies/:strategyId", api.RemoveUserStrategy)
	}
}

func configureStorageRoutes(apiGroup *gin.RouterGroup) {
	storage := apiGroup.Group("/storages")
	storage.Use(middleware.JWTAuthMiddleware())
	storage.Use(middleware.AdminAuthMiddleware())
	{
		storage.GET("/", api.Storage)
		storage.GET("/strategies", api.GetStrategies)
		storage.POST("/strategies", api.CreateStrategy)
		storage.PUT("/strategies/:id", api.UpdateStrategy)
		storage.GET("/strategies/:id", api.GetStrategyByID)
		storage.DELETE("/strategies/:id", api.DeleteStrategy)
	}
}

func configureFrontendRoutes(r *gin.Engine) {
	r.Static("/assets", "SlinkWeb/dist/assets")
	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api") {
			c.JSON(404, gin.H{"code": 404, "message": "接口不存在", "data": nil})
			return
		}
		c.File("SlinkWeb/dist/index.html")
	})
}

// healthCheck 真健康检查：DB 连通才返回 200（供 Docker/systemd 探活）。
func healthCheck(c *gin.Context) {
	if model.DB == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy", "error": "database not initialized"})
		return
	}
	sqlDB, err := model.DB.DB()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy", "error": "database unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy", "error": "database ping failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// getBaseConfig 未登录公开配置：只返回白名单键（前端开关），
// mail/SMTP 密码、防盗链域名等敏感配置绝不外泄。
func getBaseConfig(c *gin.Context) {
	res, err := model.GetPublicConfigs(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取配置失败", "msg": "读取配置失败", "data": nil})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "msg": "success", "data": res})
}
