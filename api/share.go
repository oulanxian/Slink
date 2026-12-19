package api

import (
	"Slink/model"
	"Slink/utils"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// generateShareCode 生成分享码
func generateShareCode() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// CreateShare 创建图片分享
func CreateShare(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  false,
			"message": "用户未认证",
		})
		return
	}

	// 解析请求体
	var requestData struct {
		ImageID   uint   `json:"image_id" binding:"required"`
		Password  string `json:"password"`
		ExpiresIn int    `json:"expires_in"` // 过期时间（小时）
		MaxViews  int    `json:"max_views"`  // 最大查看次数
	}

	if err := c.ShouldBindJSON(&requestData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "请求参数格式错误",
		})
		return
	}

	// 参数校验：防负数/溢出（ExpiresIn 极大值乘法溢出、负 MaxViews 等于不限）
	if err := model.ValidateShareParams(requestData.ExpiresIn, requestData.MaxViews); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}
	if len(requestData.Password) > utils.MaxPasswordBytes {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "分享密码过长"})
		return
	}

	// 获取图片信息
	image, err := model.GetImageByID(model.DB, requestData.ImageID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  false,
			"message": "图片不存在",
		})
		return
	}

	// 检查权限（只能分享自己的图片）
	if image.UserID != userID.(uint) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  false,
			"message": "无权限分享此图片",
		})
		return
	}

	// 生成分享码
	shareCode, err := generateShareCode()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "生成分享码失败",
		})
		return
	}

	// 处理密码
	var hashedPassword string
	if requestData.Password != "" {
		hash, err := utils.HashPassword(requestData.Password)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"status":  false,
				"message": "密码加密失败",
			})
			return
		}
		hashedPassword = hash
	}

	// 处理过期时间（0 表示永不过期）
	expiresAt, err := model.ShareExpiry(requestData.ExpiresIn)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}

	// 创建分享记录
	share := &model.Share{
		UserID:    userID.(uint),
		ImageID:   requestData.ImageID,
		ShareCode: shareCode,
		Password:  hashedPassword,
		ExpiresAt: expiresAt,
		MaxViews:  requestData.MaxViews,
		IsActive:  true,
	}

	if err := model.CreateShare(model.DB, share); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "创建分享失败",
		})
		return
	}

	// 构建分享链接
	shareURL := c.Request.Host + "/share/" + shareCode

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "创建分享成功",
		"data": gin.H{
			"id":         share.ID,
			"share_code": share.ShareCode,
			"share_url":  shareURL,
			"expires_at": share.ExpiresAt,
			"max_views":  share.MaxViews,
		},
	})
}

// shareInvalidMessage 区分分享不可用的原因文案
func shareInvalidMessage(share *model.Share) string {
	if share.ExpiresAt != nil && !share.ExpiresAt.After(time.Now()) {
		return "分享已过期"
	}
	if !share.IsActive {
		return "分享已失效"
	}
	if share.MaxViews > 0 && share.ViewCount >= share.MaxViews {
		return "分享已达查看上限"
	}
	return "分享已过期或已失效"
}

// GetShare 获取分享信息（需要密码验证）
func GetShare(c *gin.Context) {
	// 获取分享码
	shareCode := c.Param("code")

	// 获取分享信息
	share, err := model.GetShareByCode(model.DB, shareCode)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  false,
			"message": "分享不存在",
		})
		return
	}

	// 检查分享是否有效（预检；最终以密码校验后的原子 Claim 为准）
	if !share.IsValid() {
		c.JSON(http.StatusGone, gin.H{
			"status":  false,
			"message": shareInvalidMessage(share),
		})
		return
	}

	// 如果有密码保护，需要验证密码
	if share.Password != "" {
		var requestData struct {
			Password string `json:"password"`
		}

		// 无密码访问（空 body / {} / 未带 password）：返回明确的
		// password_required 标识让前端弹密码框。不用 401（前端拦截器会
		// 误判会话过期踢回首页），且不消耗密码失败次数、不触发限流。
		_ = c.ShouldBindJSON(&requestData)
		if requestData.Password == "" {
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  false,
				"code":    "password_required",
				"message": "需要密码",
				"data": gin.H{
					"password_required": true,
				},
			})
			return
		}

		// 失败限流：同 IP+分享码 5 分钟失败 5 次锁定，防在线爆破
		if locked, retry := utils.CheckAuthRateLimit(c.ClientIP(), "share:"+shareCode); locked {
			c.Header("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
			c.JSON(http.StatusTooManyRequests, gin.H{"status": false, "message": "密码尝试次数过多，请稍后再试"})
			return
		}
		if !utils.CheckPassword(share.Password, requestData.Password) {
			utils.RecordAuthFailure(c.ClientIP(), "share:"+shareCode)
			// 密码错误用 403 + 明确 code，不用 401，避免前端拦截器
			// 把分享密码错误误判为登录会话过期。
			c.JSON(http.StatusForbidden, gin.H{
				"status":  false,
				"code":    "password_incorrect",
				"message": "密码错误",
				"data": gin.H{
					"password_required": true,
				},
			})
			return
		}
		utils.RecordAuthSuccess(c.ClientIP(), "share:"+shareCode)
	}

	// 获取图片信息
	image, err := model.GetImageByID(model.DB, share.ImageID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  false,
			"message": "图片不存在",
		})
		return
	}

	strategy, err := model.GetStrategyForStoredImage(model.DB, image.StrategyID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "获取存储策略失败",
		})
		return
	}

	utilsConfig, err := strategyUtilsConfigFromModel(c, strategy)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "解析策略配置失败",
		})
		return
	}

	// 原子占用一次查看名额：放在密码校验与图片/策略解析全部成功之后，
	// 密码错误、图片不存在等失败路径不消耗次数；并发下不会超 MaxViews。
	claimed, err := model.ClaimShareView(model.DB, share.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "获取分享失败",
		})
		return
	}
	if !claimed {
		// 重读最新状态区分拒绝原因（已过期/已失效/已达上限）
		msg := "分享已过期或已达查看上限"
		if latest, err := model.GetShareByID(model.DB, share.ID); err == nil {
			msg = shareInvalidMessage(latest)
		}
		c.JSON(http.StatusGone, gin.H{
			"status":  false,
			"message": msg,
		})
		return
	}

	pathname := normalizePathnameForLinks(image.Path)
	links := utils.GenerateImageLinksWithConfig(pathname, image.OriginName, utilsConfig)
	// 私有图本地直链需签名（有效期取分享剩余与 24h 的较小者），
	// 否则分享页 <img> 无 Authorization 头会被静态接口拒绝；远程存储不变。
	ttl := 24 * time.Hour
	if share.ExpiresAt != nil {
		if remain := time.Until(*share.ExpiresAt); remain < ttl {
			ttl = remain
		}
	}
	links = signPrivateLinks(links, pathname, image.OriginName, utilsConfig, strategyIsLocal(strategy), image.Permissions, ttl)

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取分享成功",
		"data": gin.H{
			"image": gin.H{
				"id":          image.ID,
				"origin_name": image.OriginName,
				"size":        float64(image.Size) / (1024 * 1024),
				"mimetype":    image.Mimetype,
				"width":       image.Width,
				"height":      image.Height,
				"links":       links,
			},
			"share": gin.H{
				"view_count": share.ViewCount + 1,
				"max_views":  share.MaxViews,
				"expires_at": share.ExpiresAt,
			},
		},
	})
}

// GetMyShares 获取当前用户的所有分享
func GetMyShares(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  false,
			"message": "用户未认证",
		})
		return
	}

	// 获取用户的所有分享
	shares, err := model.GetSharesByUserID(model.DB, userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "获取分享列表失败",
		})
		return
	}

	// 批量查图片，避免逐分享查询（N+1）
	imageIDs := make([]uint, 0, len(shares))
	for _, share := range shares {
		imageIDs = append(imageIDs, share.ImageID)
	}
	var images []model.Images
	if len(imageIDs) > 0 {
		model.DB.Where("id IN ?", imageIDs).Find(&images)
	}
	imageByID := make(map[uint]*model.Images, len(images))
	for i := range images {
		imageByID[images[i].ID] = &images[i]
	}

	shareList := make([]gin.H, 0, len(shares))
	for _, share := range shares {
		image, ok := imageByID[share.ImageID]
		if !ok {
			continue
		}

		shareURL := c.Request.Host + "/share/" + share.ShareCode

		shareList = append(shareList, gin.H{
			"id":               share.ID,
			"share_code":       share.ShareCode,
			"share_url":        shareURL,
			"image_id":         share.ImageID,
			"image_name":       image.OriginName,
			"password_enabled": share.Password != "",
			"expires_at":       share.ExpiresAt,
			"view_count":       share.ViewCount,
			"max_views":        share.MaxViews,
			"is_active":        share.IsActive,
			"is_expired":       share.IsExpired(),
			"created_at":       share.CreatedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取分享列表成功",
		"data":    shareList,
	})
}

// DeleteShare 删除分享
func DeleteShareByID(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  false,
			"message": "用户未认证",
		})
		return
	}

	// 获取分享ID
	shareIDStr := c.Param("id")
	shareID, err := strconv.ParseUint(shareIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "无效的分享ID",
		})
		return
	}

	// 获取分享信息
	share, err := model.GetShareByID(model.DB, uint(shareID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  false,
			"message": "分享不存在",
		})
		return
	}

	// 检查权限（只能删除自己的分享）
	if share.UserID != userID.(uint) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  false,
			"message": "无权限删除此分享",
		})
		return
	}

	// 删除分享
	if err := model.DeleteShare(model.DB, uint(shareID)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "删除分享失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "删除分享成功",
	})
}

// UpdateShareStatus 更新分享状态
func UpdateShareStatus(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  false,
			"message": "用户未认证",
		})
		return
	}

	// 获取分享ID
	shareIDStr := c.Param("id")
	shareID, err := strconv.ParseUint(shareIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "无效的分享ID",
		})
		return
	}

	// 解析请求体
	var requestData struct {
		IsActive bool `json:"is_active"`
	}

	if err := c.ShouldBindJSON(&requestData); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "请求参数格式错误",
		})
		return
	}

	// 获取分享信息
	share, err := model.GetShareByID(model.DB, uint(shareID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  false,
			"message": "分享不存在",
		})
		return
	}

	// 检查权限
	if share.UserID != userID.(uint) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  false,
			"message": "无权限修改此分享",
		})
		return
	}

	// 更新状态
	share.IsActive = requestData.IsActive
	if err := model.UpdateShare(model.DB, share); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "更新分享状态失败",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "更新分享状态成功",
		"data": gin.H{
			"id":        share.ID,
			"is_active": share.IsActive,
		},
	})
}
