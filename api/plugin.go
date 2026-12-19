package api

import (
	"Slink/middleware"
	"Slink/plugin"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// 插件管理器单例：首次使用时按环境变量初始化。
//
//	SLINK_DATA_DIR  数据目录（插件装在 <dir>/plugins/），默认 data
//	SLINK_CORE_URL  注入插件的核心回调地址，默认按 SLINK_ADDR 推导
var (
	pluginManagerOnce sync.Once
	pluginManager     *plugin.Manager
)

// PluginManager 返回全局插件管理器（懒初始化）。
func PluginManager() *plugin.Manager {
	pluginManagerOnce.Do(func() {
		coreURL := strings.TrimSpace(os.Getenv("SLINK_CORE_URL"))
		if coreURL == "" {
			addr := strings.TrimSpace(os.Getenv("SLINK_ADDR"))
			if addr == "" {
				addr = ":8080"
			}
			if strings.HasPrefix(addr, ":") {
				addr = "127.0.0.1" + addr
			}
			coreURL = "http://" + addr
		}
		pluginManager = plugin.NewManager("", coreURL)
	})
	return pluginManager
}

// ShutdownPlugins 停掉全部插件进程，核心退出时调用（main 集成点）。
func ShutdownPlugins() {
	if pluginManager != nil {
		pluginManager.Shutdown()
	}
}

// RegisterPluginRoutes 注册插件相关路由。集成方式（router.go 的 /api 组内一行）：
//
//	api.RegisterPluginRoutes(apiGroup)
//
// 路由清单：
//
//	GET  /api/admin/plugins                     目录+安装/运行/健康状态（管理员）
//	POST /api/admin/plugins/:id/install         安装 {source_url}|{local_path}（管理员）
//	POST /api/admin/plugins/:id/start           启动（管理员）
//	POST /api/admin/plugins/:id/stop            停止（管理员）
//	POST /api/admin/plugins/:id/uninstall       卸载（管理员）
//	GET  /api/plugins/capabilities              可用能力列表（登录）
//	POST /api/plugins/:id/:capability           能力转发（登录）
func RegisterPluginRoutes(apiGroup *gin.RouterGroup) {
	admin := apiGroup.Group("/admin/plugins")
	admin.Use(middleware.JWTAuthMiddleware())
	admin.Use(middleware.AdminAuthMiddleware())
	{
		admin.GET("", ListPlugins)
		admin.POST("/:id/install", InstallPlugin)
		admin.POST("/:id/start", StartPlugin)
		admin.POST("/:id/stop", StopPlugin)
		admin.POST("/:id/uninstall", UninstallPlugin)
	}

	user := apiGroup.Group("/plugins")
	user.Use(middleware.JWTAuthMiddleware())
	{
		user.GET("/capabilities", ListPluginCapabilities)
		user.POST("/:id/:capability", ForwardPluginCapability)
	}
}

func pluginError(c *gin.Context, err error) {
	var perr *plugin.Error
	if errors.As(err, &perr) {
		c.JSON(perr.HTTPStatus(), gin.H{"status": false, "code": perr.Code, "message": perr.Message, "error": perr.Message})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"status": false, "code": "internal_error", "message": err.Error(), "error": err.Error()})
}

func pluginOK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": data})
}

// ListPlugins GET /api/admin/plugins
func ListPlugins(c *gin.Context) {
	pluginOK(c, gin.H{"plugins": PluginManager().List()})
}

// InstallPlugin POST /api/admin/plugins/:id/install
func InstallPlugin(c *gin.Context) {
	var req plugin.InstallRequest
	// 请求体可空（走 catalog download_url），空 body 不算参数错误。
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "code": "bad_request", "message": "请求参数格式错误"})
			return
		}
	}
	st, err := PluginManager().Install(c.Request.Context(), c.Param("id"), req)
	if err != nil {
		pluginError(c, err)
		return
	}
	pluginOK(c, st)
}

// StartPlugin POST /api/admin/plugins/:id/start
func StartPlugin(c *gin.Context) {
	st, err := PluginManager().Start(c.Param("id"))
	if err != nil {
		pluginError(c, err)
		return
	}
	pluginOK(c, st)
}

// StopPlugin POST /api/admin/plugins/:id/stop
func StopPlugin(c *gin.Context) {
	if err := PluginManager().Stop(c.Param("id")); err != nil {
		pluginError(c, err)
		return
	}
	pluginOK(c, gin.H{"id": c.Param("id"), "state": "installed"})
}

// UninstallPlugin POST /api/admin/plugins/:id/uninstall
func UninstallPlugin(c *gin.Context) {
	if err := PluginManager().Uninstall(c.Param("id")); err != nil {
		pluginError(c, err)
		return
	}
	pluginOK(c, gin.H{"id": c.Param("id"), "state": "not_installed"})
}

// ListPluginCapabilities GET /api/plugins/capabilities
func ListPluginCapabilities(c *gin.Context) {
	pluginOK(c, gin.H{"capabilities": PluginManager().Capabilities()})
}

// ForwardPluginCapability POST /api/plugins/:id/:capability
// JSON 请求体透传给插件进程同名路径，响应状态/类型/体原样透传。
func ForwardPluginCapability(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 64<<20+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "code": "bad_request", "message": "读取请求体失败"})
		return
	}
	if len(body) == 0 {
		body = []byte("{}")
	}
	res, err := PluginManager().Forward(c.Request.Context(), c.Param("id"), c.Param("capability"), body)
	if err != nil {
		pluginError(c, err)
		return
	}
	c.Data(res.StatusCode, res.ContentType, res.Body)
}
