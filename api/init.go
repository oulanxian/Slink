package api

import (
	"Slink/cache"
	"Slink/model"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// GetInitStatus 获取初始化状态
func GetInitStatus(c *gin.Context) {
	status, err := model.CheckInitStatus()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "获取初始化状态失败: " + err.Error(),
			"msg":     "获取初始化状态失败: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"msg":     "success",
		"data":    status,
	})
}

// rejectIfInitialized 初始化完成后关闭 setup/test 接口，
// 防止未登录者用 test-db/test-redis 做内网探测或重跑向导抢注。
// 返回 true 表示已拦截。
func rejectIfInitialized(c *gin.Context) bool {
	status, err := model.CheckInitStatus()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "初始化状态检查失败", "msg": "初始化状态检查失败"})
		return true
	}
	if status.IsInitialized {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "系统已经初始化，初始化接口已关闭", "msg": "系统已经初始化，初始化接口已关闭"})
		return true
	}
	return false
}

// PerformSetup 执行初始化设置
func PerformSetup(c *gin.Context) {
	if rejectIfInitialized(c) {
		return
	}
	var req model.SetupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "请求参数错误: " + err.Error(),
			"msg":     "请求参数错误: " + err.Error(),
		})
		return
	}

	// 执行初始化
	if err := model.PerformInitialSetup(&req); err != nil {
		if errors.Is(err, model.ErrAlreadyInitialized) {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "系统已经初始化，初始化接口已关闭", "msg": "系统已经初始化，初始化接口已关闭"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"code":    500,
			"message": "初始化失败: " + err.Error(),
			"msg":     "初始化失败: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "初始化成功",
		"msg":     "初始化成功",
		"data": gin.H{
			"admin_account": req.ResolvedAdminAccount(),
		},
	})
}

// TestDatabaseConnection 测试数据库连接
func TestDatabaseConnection(c *gin.Context) {
	if rejectIfInitialized(c) {
		return
	}
	var config model.DBConfig
	if err := c.ShouldBindJSON(&config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "请求参数错误: " + err.Error(),
			"msg":     "请求参数错误: " + err.Error(),
		})
		return
	}

	// 仅测试连通性，不迁移表结构、不切换全局数据库连接
	if err := model.TestDBConnection(&config); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"code":    400,
			"message": "数据库连接失败: " + err.Error(),
			"msg":     "数据库连接失败: " + err.Error(),
			"data": gin.H{
				"success": false,
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "数据库连接成功",
		"msg":     "数据库连接成功",
		"data": gin.H{
			"success": true,
		},
	})
}

// TestRedisConnection 测试Redis连接
func TestRedisConnection(c *gin.Context) {
	if rejectIfInitialized(c) {
		return
	}
	var req struct {
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Password string `json:"password"`
		DB       int    `json:"db"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"code":    400,
			"message": "请求参数错误: " + err.Error(),
			"msg":     "请求参数错误: " + err.Error(),
		})
		return
	}

	config := cache.RedisConfig{
		Host:     req.Host,
		Port:     req.Port,
		Password: req.Password,
		DB:       req.DB,
	}

	if config.Host == "" {
		config.Host = "localhost"
	}
	if config.Port == 0 {
		config.Port = 6379
	}

	if err := cache.TestRedisConnection(config); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"code":    400,
			"message": "Redis连接失败: " + err.Error(),
			"msg":     "Redis连接失败: " + err.Error(),
			"data": gin.H{
				"success": false,
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "Redis连接成功",
		"msg":     "Redis连接成功",
		"data": gin.H{
			"success": true,
		},
	})
}
