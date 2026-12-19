package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// AdminAuthMiddleware 校验当前登录用户是否为管理员（IsAdmin == 1）。
// 注意：开放注册后普通注册用户也能拿到合法 JWT，必须在这里拦截，
// 否则任意用户都能调用 /api/admin/*（改配置、删用户、导出备份等）。
func AdminAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawID, exists := c.Get("userID")
		userID, isUint := rawID.(uint)
		if !exists || !isUint {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
			c.Abort()
			return
		}

		user, err := GetCachedUser(userID)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户不存在或已失效", "error": "用户不存在或已失效"})
			c.Abort()
			return
		}

		if user.IsAdmin != 1 {
			c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "无管理员权限", "error": "无管理员权限"})
			c.Abort()
			return
		}

		c.Set("adminUser", user)
		c.Next()
	}
}
