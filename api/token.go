package api

import (
	"Slink/model"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// generateRandomToken 生成随机 token（32 字节随机数，hex 编码）
func generateRandomToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func currentUserID(c *gin.Context) (uint, bool) {
	raw, exists := c.Get("userID")
	id, ok := raw.(uint)
	return id, exists && ok
}

// CreateToken 创建个人访问令牌。
// 明文只在本次响应返回一次，库里只存哈希。
// 可选 expires_in_days（>0 时设置过期时间，上限 3650 天；缺省永不过期）。
func CreateToken(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证"})
		return
	}
	user, err := model.GetUserByID(model.DB, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户信息失败"})
		return
	}

	var requestData struct {
		ApiName       string `json:"api_name" binding:"required"`
		ExpiresInDays int    `json:"expires_in_days"`
	}
	if err := c.ShouldBindJSON(&requestData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请求参数格式错误"})
		return
	}
	if requestData.ExpiresInDays < 0 || requestData.ExpiresInDays > 3650 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "expires_in_days 须在 0-3650 之间"})
		return
	}

	plainToken, err := generateRandomToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "生成token失败"})
		return
	}

	accessToken := &model.PersonalAccessToken{
		ApiName:  requestData.ApiName,
		UserID:   user.ID,
		Username: user.Email,
		Token:    plainToken, // model 层落库前转哈希并清空
	}
	if requestData.ExpiresInDays > 0 {
		expiresAt := time.Now().Add(time.Duration(requestData.ExpiresInDays) * 24 * time.Hour)
		accessToken.ExpiresAt = &expiresAt
	}

	if err := model.CreatePersonalAccessToken(model.DB, accessToken); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建token失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "创建token成功",
		"data": gin.H{
			"id":         accessToken.ID,
			"api_name":   accessToken.ApiName,
			"token":      plainToken,
			"expires_at": accessToken.ExpiresAt,
			"created_at": accessToken.CreatedAt,
		},
	})
}

// GetTokens 获取当前用户的所有 token（只显示前缀，不回明文/哈希）
func GetTokens(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证"})
		return
	}
	user, err := model.GetUserByID(model.DB, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户信息失败"})
		return
	}

	tokens, err := model.GetPersonalAccessTokensByUserID(model.DB, user.ID, user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取token列表失败"})
		return
	}

	tokenList := make([]gin.H, 0, len(tokens))
	for _, token := range tokens {
		masked := token.TokenPrefix
		if masked != "" {
			masked += "..."
		}
		tokenList = append(tokenList, gin.H{
			"id":           token.ID,
			"api_name":     token.ApiName,
			"token":        masked,
			"expires_at":   token.ExpiresAt,
			"last_used_at": token.LastUsedAt,
			"created_at":   token.CreatedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取token列表成功",
		"data":    tokenList,
	})
}

// DeleteToken 删除 token（只能删自己的，按 user_id 校验）
func DeleteToken(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证"})
		return
	}
	user, err := model.GetUserByID(model.DB, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户信息失败"})
		return
	}

	tokenID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的token ID"})
		return
	}

	token, err := model.GetPersonalAccessTokenByID(model.DB, uint(tokenID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "token不存在"})
		return
	}

	owned := token.UserID == user.ID || (token.UserID == 0 && token.Username == user.Email)
	if !owned {
		c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "无权限删除此token"})
		return
	}

	if err := model.DeletePersonalAccessToken(model.DB, uint(tokenID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "删除token失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": true, "message": "删除token成功"})
}
