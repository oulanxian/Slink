package middleware

import (
	"Slink/model"
	"Slink/utils"
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// RequireOldPasswordForChange 拦截 PUT /api/user/info 的改密请求：
// 只要请求体带非空 password，就必须同时带 old_password 且校验通过，
// 新密码还须满足长度要求。校验后把请求体原样放回，供原 handler 继续处理。
// （原 handler 在 api/image.go，此中间件在路由层补齐旧密码校验。）
func RequireOldPasswordForChange() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil {
			c.Next()
			return
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请求参数错误", "error": "请求参数错误"})
			c.Abort()
			return
		}
		// 无论是否改密，都把 body 放回
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		c.Request.ContentLength = int64(len(body))

		var payload struct {
			Password    *string `json:"password"`
			OldPassword *string `json:"old_password"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			c.Next() // 格式错误交给原 handler 报错
			return
		}
		if payload.Password == nil || *payload.Password == "" {
			c.Next() // 不是改密请求
			return
		}

		if err := utils.ValidatePassword(*payload.Password); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
			c.Abort()
			return
		}
		if payload.OldPassword == nil || *payload.OldPassword == "" {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "修改密码需提供旧密码"})
			c.Abort()
			return
		}
		rawID, exists := c.Get("userID")
		userID, ok := rawID.(uint)
		if !exists || !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
			c.Abort()
			return
		}
		user, err := model.GetUserByID(model.DB, userID)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户不存在或已失效", "error": "用户不存在或已失效"})
			c.Abort()
			return
		}
		if !utils.CheckPassword(user.Password, *payload.OldPassword) {
			// 旧密码错误也计入失败限流，防借已登录会话爆破
			utils.RecordAuthFailure(c.ClientIP(), "change-password:"+user.Email)
			if locked, _ := utils.CheckAuthRateLimit(c.ClientIP(), "change-password:"+user.Email); locked {
				c.JSON(http.StatusTooManyRequests, gin.H{"status": false, "message": "尝试次数过多，请稍后再试"})
				c.Abort()
				return
			}
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "旧密码错误"})
			c.Abort()
			return
		}
		c.Next()
	}
}
