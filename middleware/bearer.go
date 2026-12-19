package middleware

import (
	"Slink/model"
	"net/http"

	"github.com/gin-gonic/gin"
)

func abortUnauthorized(c *gin.Context, message string) {
	c.JSON(http.StatusUnauthorized, gin.H{
		"status":  false,
		"message": message,
	})
	c.Abort()
}

// authenticatePAT 校验 Personal Access Token 并返回所属用户。
// 归属以 user_id 为准（旧记录在 model 层自动补绑/升级哈希）。
func authenticatePAT(token string) (*model.User, error) {
	accessToken, err := model.GetPersonalAccessTokenByToken(model.DB, token)
	if err != nil {
		return nil, err
	}
	if accessToken.UserID != 0 {
		return model.GetUserByID(model.DB, accessToken.UserID)
	}
	// 理论上 model 层已补绑；兜底按旧 Username 查
	return model.GetUserByEmail(model.DB, accessToken.Username)
}

func setAuthContext(c *gin.Context, user *model.User) {
	c.Set("userID", user.ID)
	c.Set("username", user.Email)
	c.Set("email", user.Email)
	c.Set("account", user.Email)
	c.Set("isAdmin", user.IsAdmin)
}

// BearerAuthMiddleware Bearer Token 认证中间件（PAT）
func BearerAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := extractBearerToken(c)
		if !ok {
			abortUnauthorized(c, "缺少Authorization头或格式错误，应为: Bearer <token>")
			return
		}
		user, err := authenticatePAT(token)
		if err != nil {
			abortUnauthorized(c, "无效的token")
			return
		}
		setAuthContext(c, user)
		c.Next()
	}
}

// JWTOrBearerAuthMiddleware JWT 或 Bearer Token 认证中间件。
// JWT 校验含用户存在性与 TokenVersion 吊销检查；
// JWT 验签通过但用户已删/已改密时直接拒绝，不再降级尝试 PAT。
func JWTOrBearerAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := extractBearerToken(c)
		if !ok {
			abortUnauthorized(c, "缺少Authorization头或格式错误，应为: Bearer <token>")
			return
		}

		if claims, err := ParseToken(token); err == nil {
			user, err := ValidateClaimsUser(claims)
			if err != nil {
				abortUnauthorized(c, "Token无效或已失效")
				return
			}
			setAuthContext(c, user)
			c.Next()
			return
		}

		user, err := authenticatePAT(token)
		if err != nil {
			abortUnauthorized(c, "无效的token")
			return
		}
		setAuthContext(c, user)
		c.Next()
	}
}

// OptionalAuthUser 尝试从 Authorization 头解析用户（JWT 或 PAT），
// 无头/无效时返回 nil 不报错。供私有图片直链等可选鉴权场景使用。
func OptionalAuthUser(c *gin.Context) *model.User {
	token, ok := extractBearerToken(c)
	if !ok {
		return nil
	}
	if claims, err := ParseToken(token); err == nil {
		if user, err := ValidateClaimsUser(claims); err == nil {
			return user
		}
		return nil
	}
	if user, err := authenticatePAT(token); err == nil {
		return user
	}
	return nil
}
