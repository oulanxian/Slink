package main

import (
	"Slink/model"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// initStatusCache 用于缓存系统初始化状态的线程安全结构
// 避免频繁查询数据库，提高性能
var initStatusCache struct {
	status   *model.InitStatus
	updateAt time.Time
	mu       sync.RWMutex
}

// InitGuard 初始化守卫中间件
// 用于保护API接口，确保系统在初始化前不可用
// 排除 /api/init 路径，允许系统在未初始化时完成设置
func InitGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		// 非API请求直接通过
		if !strings.HasPrefix(path, "/api") {
			c.Next()
			return
		}

		// 初始化接口：status 始终可查；setup/test-* 仅未初始化时开放，
		// 初始化完成后一律 403（防内网探测与抢注），与 api 层双重拦截。
		if strings.HasPrefix(path, "/api/init") {
			if path == "/api/init/status" {
				c.Next()
				return
			}
			if status := getCachedInitStatus(); status != nil && status.IsInitialized {
				c.JSON(403, gin.H{"code": 403, "message": "系统已经初始化，初始化接口已关闭", "msg": "系统已经初始化，初始化接口已关闭"})
				c.Abort()
				return
			}
			c.Next()
			return
		}

		// 获取缓存的初始化状态
		status := getCachedInitStatus()

		// 状态检查失败
		if status == nil {
			c.JSON(500, gin.H{"message": "初始化状态检查失败", "msg": "初始化状态检查失败"})
			c.Abort()
			return
		}

		// 系统未初始化，拒绝访问
		if !status.IsInitialized {
			c.JSON(403, gin.H{
				"code":    403,
				"message": "系统尚未初始化",
				"msg":     "系统尚未初始化",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// getCachedInitStatus 获取缓存的初始化状态
// 实现5秒缓存机制，减少数据库查询频率
// 使用读写锁确保线程安全
func getCachedInitStatus() *model.InitStatus {
	// 尝试从缓存读取（读锁）
	initStatusCache.mu.RLock()
	if time.Since(initStatusCache.updateAt) < 5*time.Second && initStatusCache.status != nil {
		defer initStatusCache.mu.RUnlock()
		return initStatusCache.status
	}
	initStatusCache.mu.RUnlock()

	// 获取写锁，尝试从缓存读取（双重检查）
	initStatusCache.mu.Lock()
	defer initStatusCache.mu.Unlock()

	// 再次检查缓存（避免并发更新）
	if time.Since(initStatusCache.updateAt) < 5*time.Second && initStatusCache.status != nil {
		return initStatusCache.status
	}

	// 查询数据库获取最新状态
	status, err := model.CheckInitStatus()
	if err != nil {
		return nil
	}

	// 只缓存「已初始化」：未初始化状态若缓存，setup 成功后 5 秒内
	// 登录等接口仍会被误判为未初始化而 403。
	if status.IsInitialized {
		initStatusCache.status = status
		initStatusCache.updateAt = time.Now()
	}
	return status
}
