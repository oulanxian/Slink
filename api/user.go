package api

import (
	"Slink/applog"
	"Slink/middleware"
	"Slink/model"
	"Slink/utils"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// LoginRequest 登录：优先 username，兼容旧字段 email（均表示登录账号，非必须为邮箱）
type LoginRequest struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password" binding:"required,max=128"`
}

// dummyPasswordHash 用户不存在时也跑一次 bcrypt，抹平响应时序防账号枚举。
var dummyPasswordHash, _ = utils.HashPassword("dummy-password-for-timing-equalization")

func (r *LoginRequest) loginAccount() string {
	s := strings.TrimSpace(r.Username)
	if s != "" {
		return s
	}
	return strings.TrimSpace(r.Email)
}

// UserListResponse 用户列表响应结构（不包含敏感信息）
type UserListResponse struct {
	ID            uint    `json:"id"`
	Account       string  `json:"account"`
	Name          string  `json:"name"`
	IsAdmin       bool    `json:"is_admin"`
	ImageNums     uint    `json:"image_nums"`
	Capacity      uint    `json:"capacity"`
	UsedSize      float64 `json:"used_size"`
	PolicyGroupID uint    `json:"policy_group_id"`
	RegisteredIP  string  `json:"registered_ip"`
	CreatedAt     string  `json:"created_at"`
}

// StrategyInfo 存储策略信息结构
type StrategyInfo struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	Introduction string `json:"introduction"`
	Key          string `json:"key"`
}

// Register 用户注册（需要系统开启注册开关）
func Register(c *gin.Context) {
	// 检查是否开启注册
	enableRegister, _ := model.GetConfigValue(model.DB, "enable_register")
	if enableRegister != "true" {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  false,
			"message": "系统未开启公开注册",
		})
		return
	}

	var req struct {
		Account  string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required,min=6"`
		Name     string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "参数错误: " + err.Error(),
		})
		return
	}

	// 检查账号是否已存在
	existing, _ := model.GetUserByEmail(model.DB, req.Account)
	if existing != nil {
		c.JSON(http.StatusConflict, gin.H{
			"status":  false,
			"message": "该账号已被注册",
		})
		return
	}

	if err := utils.ValidatePassword(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}
	hash, err := utils.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "密码处理失败"})
		return
	}
	defaultConfig := model.GetDefaultUserConfig()
	configJSON, err := defaultConfig.ToJSON()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "注册失败"})
		return
	}

	name := req.Name
	if name == "" {
		name = req.Account
	}

	// 获取默认上传策略组ID
	var defaultPolicyGroupID uint
	if pg, err := model.GetDefaultUploadPolicyGroup(model.DB); err == nil {
		defaultPolicyGroupID = pg.ID
	}

	user := model.User{
		Email:         req.Account,
		Name:          name,
		Password:      hash,
		GroupID:       1,
		PolicyGroupID: defaultPolicyGroupID,
		IsAdmin:       0,
		// 应用系统设置中的"新注册用户默认存储空间"(字节,0 表示无限制)
		Capacity:     uint(model.GetDefaultUserCapacityBytes(model.DB)),
		Configs:      configJSON,
		RegisteredIP: c.ClientIP(),
	}

	if err := model.CreateUser(model.DB, &user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "注册失败",
		})
		return
	}

	// 生成 token 并自动登录
	token, err := middleware.GenerateToken(user.ID, user.Email)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "注册成功但登录失败，请手动登录",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "注册成功",
		"data": gin.H{
			"token":    token,
			"user_id":  user.ID,
			"account":  user.Email,
			"name":     user.Name,
			"is_admin": false,
		},
	})
}

func Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		applog.Logger.Warn("login bind failed", "request_id", middleware.RequestID(c), "client_ip", c.ClientIP(), "error", err.Error())
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "请求参数错误",
			"error":   err.Error(),
		})
		return
	}
	acc := req.loginAccount()
	if acc == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "请填写登录账号",
			"error":   "缺少 username",
		})
		return
	}
	// 失败限流：同 IP+账号 5 分钟内失败 5 次锁定（另有 IP 维度防喷洒）
	if locked, retry := utils.CheckAuthRateLimit(c.ClientIP(), acc); locked {
		c.Header("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		c.JSON(http.StatusTooManyRequests, gin.H{
			"status":  false,
			"message": "登录失败次数过多，请稍后再试",
		})
		return
	}
	applog.Logger.Info("login attempt", "request_id", middleware.RequestID(c), "account", acc, "client_ip", c.ClientIP())
	var user model.User
	userErr := model.DB.Where("email = ?", acc).First(&user).Error
	// 用户不存在与密码错误统一文案 + 统一 bcrypt 时序，防账号枚举
	passwordOK := false
	if userErr != nil {
		utils.CheckPassword(dummyPasswordHash, req.Password)
	} else {
		passwordOK = utils.CheckPassword(user.Password, req.Password)
	}
	if userErr != nil || !passwordOK {
		utils.RecordAuthFailure(c.ClientIP(), acc)
		applog.Logger.Warn("login failed", "request_id", middleware.RequestID(c), "account", acc)
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  false,
			"message": "账号或密码错误",
			"error":   "账号或密码错误",
		})
		return
	}
	utils.RecordAuthSuccess(c.ClientIP(), acc)
	token, err := middleware.GenerateToken(user.ID, user.Email)
	if err != nil {
		applog.Logger.Error("login token error", "request_id", middleware.RequestID(c), "user_id", user.ID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  false,
			"message": "Token生成失败",
			"error":   "Token生成失败",
		})
		return
	}

	applog.Logger.Info("login ok", "request_id", middleware.RequestID(c), "user_id", user.ID, "account", user.Email, "is_admin", user.IsAdmin == 1)

	// 返回登录成功信息，包含token和用户信息
	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "登录成功",
		"data": gin.H{
			"token":    token,
			"user_id":  user.ID,
			"account":  user.Email,
			"name":     user.Name,
			"is_admin": user.IsAdmin == 1,
		},
	})
}

// capacityOrDefault 管理员建用户未填容量时用系统默认容量
// （与自助注册同一口径 user_initial_capacity），显式传值（含 0=无限制）尊重原值。
func capacityOrDefault(capacity *uint) uint {
	if capacity != nil {
		return *capacity
	}
	return uint(model.GetDefaultUserCapacityBytes(model.DB))
}

// CreateUser 创建用户（管理员功能）
func CreateUser(c *gin.Context) {
	var req struct {
		Account  string `json:"account" binding:"required"`
		Name     string `json:"name" binding:"required"`
		Password string `json:"password" binding:"required,min=6"`
		Capacity *uint  `json:"capacity"` // 缺省用系统默认容量；显式 0 表示无限制
		IsAdmin  int    `json:"is_admin"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误: " + err.Error()})
		return
	}

	// 检查账号是否已存在
	existing, _ := model.GetUserByEmail(model.DB, req.Account)
	if existing != nil {
		c.JSON(http.StatusConflict, gin.H{"status": false, "message": "该账号已存在"})
		return
	}

	if err := utils.ValidatePassword(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}
	hash, err := utils.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "密码处理失败"})
		return
	}

	defaultConfig := model.GetDefaultUserConfig()
	configJSON, _ := defaultConfig.ToJSON()

	// 获取默认上传策略组
	var defaultPolicyGroupID uint
	if pg, err := model.GetDefaultUploadPolicyGroup(model.DB); err == nil {
		defaultPolicyGroupID = pg.ID
	}

	user := model.User{
		Email:         req.Account,
		Name:          req.Name,
		Password:      hash,
		GroupID:       1,
		PolicyGroupID: defaultPolicyGroupID,
		IsAdmin:       uint(req.IsAdmin),
		Capacity:      capacityOrDefault(req.Capacity),
		Configs:       configJSON,
		RegisteredIP:  c.ClientIP(),
	}

	if err := model.CreateUser(model.DB, &user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建用户失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "创建用户成功",
		"data": gin.H{
			"id":       user.ID,
			"account":  user.Email,
			"name":     user.Name,
			"is_admin": user.IsAdmin == 1,
		},
	})
}

// GetUsers 获取所有用户（管理员功能）
func GetUsers(c *gin.Context) {
	// 管理员权限已由中间件验证

	users, err := model.GetAllUsers(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户列表失败", "error": "获取用户列表失败"})
		return
	}

	// 一次 GROUP BY 拿全部用户用量，避免逐用户查询（N+1）
	type usageRow struct {
		UserID    uint
		TotalSize int64
	}
	var usageRows []usageRow
	model.DB.Model(&model.Images{}).
		Select("user_id, COALESCE(SUM(size), 0) AS total_size").
		Group("user_id").Scan(&usageRows)
	usageByUser := make(map[uint]int64, len(usageRows))
	for _, r := range usageRows {
		usageByUser[r.UserID] = r.TotalSize
	}

	userResponses := make([]UserListResponse, 0, len(users))
	for _, user := range users {
		userResponses = append(userResponses, UserListResponse{
			ID:            user.ID,
			Account:       user.Email,
			Name:          user.Name,
			IsAdmin:       user.IsAdmin == 1,
			ImageNums:     user.ImageNums,
			Capacity:      user.Capacity,
			UsedSize:      float64(usageByUser[user.ID]) / (1024 * 1024),
			PolicyGroupID: user.PolicyGroupID,
			RegisteredIP:  user.RegisteredIP,
			CreatedAt:     user.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取成功",
		"data":    userResponses,
	})
}

// GetUser 获取指定用户（管理员功能）
func GetUser(c *gin.Context) {
	// 管理员权限已由中间件验证

	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的用户ID", "error": "无效的用户ID"})
		return
	}

	user, err := model.GetUserByID(model.DB, uint(userID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "用户不存在", "error": "用户不存在"})
		return
	}

	// 构建不包含敏感信息的用户信息
	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取成功",
		"data": gin.H{
			"id":              user.ID,
			"account":         user.Email,
			"name":            user.Name,
			"is_admin":        user.IsAdmin == 1,
			"image_nums":      user.ImageNums,
			"capacity":        user.Capacity,
			"policy_group_id": user.PolicyGroupID,
			"registered_ip":   user.RegisteredIP,
			"created_at":      user.CreatedAt.Format("2006-01-02 15:04:05"),
		},
	})
}

// UpdateUser 更新用户信息（管理员功能）
func UpdateUser(c *gin.Context) {
	// 管理员权限已由中间件验证

	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的用户ID", "error": "无效的用户ID"})
		return
	}

	existing, err := model.GetUserByID(model.DB, uint(userID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "用户不存在", "error": "用户不存在"})
		return
	}

	var req struct {
		Name     string `json:"name"`
		Account  string `json:"account"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Capacity *uint  `json:"capacity"`
		IsAdmin  *int   `json:"is_admin"`
		GroupID  *uint  `json:"group_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误: " + err.Error(), "error": "参数错误: " + err.Error()})
		return
	}

	if req.Name != "" {
		existing.Name = req.Name
	}
	if a := strings.TrimSpace(req.Account); a != "" {
		existing.Email = a
	} else if e := strings.TrimSpace(req.Email); e != "" {
		existing.Email = e
	}
	// 仅当请求显式携带 capacity 时才更新，避免缺省值 0 清空容量限制
	if req.Capacity != nil {
		existing.Capacity = *req.Capacity
	}
	// 仅当请求显式携带 is_admin 时才更新，避免缺省值 0 把管理员降级
	if req.IsAdmin != nil {
		// 不允许管理员取消自己的管理员权限（防止系统失去管理员）
		if currentID, ok := c.Get("userID"); ok && currentID.(uint) == existing.ID && *req.IsAdmin == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "不能取消自己的管理员权限"})
			return
		}
		if *req.IsAdmin == 0 || *req.IsAdmin == 1 {
			existing.IsAdmin = uint(*req.IsAdmin)
		}
	}
	if req.GroupID != nil {
		existing.GroupID = *req.GroupID
	}
	if req.Password != "" {
		if err := utils.ValidatePassword(req.Password); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
			return
		}
		hash, err := utils.HashPassword(req.Password)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "密码处理失败", "error": "密码处理失败"})
			return
		}
		existing.Password = hash
	}

	if err := model.UpdateUser(model.DB, existing); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "更新用户失败", "error": "更新用户失败"})
		return
	}

	// 权限可能已变化，立即使鉴权中间件的用户缓存失效
	middleware.InvalidateUserCache(existing.ID)

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "更新成功",
		// 不回传完整 User 结构，避免泄露密码哈希
		"data": gin.H{
			"id":              existing.ID,
			"account":         existing.Email,
			"name":            existing.Name,
			"is_admin":        existing.IsAdmin == 1,
			"capacity":        existing.Capacity,
			"policy_group_id": existing.PolicyGroupID,
		},
	})
}

// DeleteUser 删除用户（管理员功能）
func DeleteUser(c *gin.Context) {
	// 管理员权限已由中间件验证

	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的用户ID", "error": "无效的用户ID"})
		return
	}

	// 检查是否为管理员用户
	user, err := model.GetUserByID(model.DB, uint(userID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "用户不存在", "error": "用户不存在"})
		return
	}

	if user.IsAdmin == 1 {
		c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "不能删除管理员用户", "error": "不能删除管理员用户"})
		return
	}

	var warnings []string

	// 先取该用户全部图片：删记录后按 (strategy_id,path) 引用计数清理物理文件，
	// 与单图删除共用 deleteImageAndMaybeFile（去重共享文件有其他引用时不删）。
	var images []model.Images
	if err := model.DB.Where("user_id = ?", user.ID).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询用户图片失败，未删除用户", "error": "查询用户图片失败，未删除用户"})
		return
	}
	imageIDs := make([]uint, 0, len(images))
	for i := range images {
		imageIDs = append(imageIDs, images[i].ID)
	}

	// 清理分享（本人创建的 + 指向其图片的）与访问令牌、策略分配
	shareQuery := model.DB.Where("user_id = ?", user.ID)
	if len(imageIDs) > 0 {
		shareQuery = model.DB.Where("user_id = ? OR image_id IN ?", user.ID, imageIDs)
	}
	if err := shareQuery.Delete(&model.Share{}).Error; err != nil {
		warnings = append(warnings, "分享记录清理失败: "+err.Error())
	}
	if err := model.DeletePersonalAccessTokensByUser(model.DB, user.ID, user.Email); err != nil {
		warnings = append(warnings, "访问令牌清理失败: "+err.Error())
	}
	if err := model.DeleteUserStrategiesByUserID(model.DB, user.ID); err != nil {
		warnings = append(warnings, "策略分配清理失败: "+err.Error())
	}

	deletedImages := 0
	for i := range images {
		img := &images[i]
		if _, err := deleteImageAndMaybeFile(img); err != nil {
			applog.Logger.Warn("delete user: image cleanup failed", "user_id", user.ID, "image_id", img.ID, "error", err)
			// 区分记录未删与仅物理文件清理失败，如实告知
			if _, gerr := model.GetImageByID(model.DB, img.ID); gerr == nil {
				warnings = append(warnings, fmt.Sprintf("图片 %d 记录删除失败: %s", img.ID, err.Error()))
				continue
			}
			warnings = append(warnings, fmt.Sprintf("图片 %d 记录已删除，但物理文件清理失败: %s", img.ID, err.Error()))
		}
		deletedImages++
	}

	if err := model.DeleteUser(model.DB, uint(userID)); err != nil {
		resp := gin.H{"status": false, "error": "删除用户失败"}
		if len(warnings) > 0 {
			resp["warning"] = strings.Join(warnings, "；")
			resp["warnings"] = warnings
		}
		c.JSON(http.StatusInternalServerError, resp)
		return
	}

	middleware.InvalidateUserCache(uint(userID))

	resp := gin.H{
		"status":         true,
		"message":        "删除成功",
		"deleted_images": deletedImages,
	}
	if len(warnings) > 0 {
		resp["warning"] = strings.Join(warnings, "；")
		resp["warnings"] = warnings
	}
	c.JSON(http.StatusOK, resp)
}

// GetUserImages 获取指定用户的图片列表（管理员功能）
func GetUserImages(c *gin.Context) {
	// 管理员权限已由中间件验证

	userIDStr := c.Param("id")
	userID, err := strconv.ParseUint(userIDStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的用户ID", "error": "无效的用户ID"})
		return
	}

	// 获取分页参数
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))

	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	// 分页获取用户的图片列表（此前忽略 page/limit 全量返回）
	images, total, err := model.GetImagesByUserIDPaginated(model.DB, uint(userID), page, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取图片列表失败", "error": "获取图片列表失败"})
		return
	}

	// 构建响应数据（策略配置按 strategy_id 缓存，避免逐图查库）
	imageDataList := make([]map[string]interface{}, 0, len(images))
	type strategyEntry struct {
		config  *utils.StrategyConfig
		isLocal bool
	}
	strategyCache := map[uint]*strategyEntry{}
	for _, img := range images {
		entry, cached := strategyCache[img.StrategyID]
		if !cached {
			st, err := model.GetStrategyForStoredImage(model.DB, img.StrategyID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取存储策略失败", "error": "获取存储策略失败"})
				return
			}
			cfg, err := strategyUtilsConfigFromModel(c, st)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取存储策略失败", "error": "获取存储策略失败"})
				return
			}
			entry = &strategyEntry{config: cfg, isLocal: strategyIsLocal(st)}
			strategyCache[img.StrategyID] = entry
		}
		pathname := normalizePathnameForLinks(img.Path)
		links := utils.GenerateImageLinksWithConfig(pathname, img.OriginName, entry.config)
		links = signPrivateLinks(links, pathname, img.OriginName, entry.config, entry.isLocal, img.Permissions, privateLinkTTL)

		imageData := map[string]interface{}{
			"id":          img.ID,
			"pathname":    pathname,
			"origin_name": img.OriginName,
			"size":        img.Size,
			"mimetype":    img.Mimetype,
			"md5":         img.Md5,
			"sha1":        img.SHA1,
			"permission":  img.Permissions,
			"created_at":  img.CreatedAt,
			"links":       links,
		}
		imageDataList = append(imageDataList, imageData)
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取成功",
		"data":    imageDataList,
		"total":   total,
		"page":    page,
		"limit":   limit,
	})
}

// GetUserStats 获取用户统计信息（管理员功能）
func GetUserStats(c *gin.Context) {
	// 管理员权限已由中间件验证

	// 获取用户总数
	totalUsers, err := model.GetUserCount(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户总数失败", "error": "获取用户总数失败"})
		return
	}

	var adminCount int64
	if err := model.DB.Model(&model.User{}).Where("is_admin = ?", 1).Count(&adminCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取管理员用户数失败", "error": "获取管理员用户数失败"})
		return
	}

	stats := gin.H{
		"total_users":   totalUsers,
		"admin_users":   adminCount,
		"regular_users": totalUsers - adminCount,
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取统计信息成功",
		"data":    stats,
	})
}

// GetCurrentUser 获取当前用户信息
func GetCurrentUser(c *gin.Context) {
	// 获取当前用户ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
		return
	}

	// 获取用户信息
	user, err := model.GetUserByID(model.DB, userID.(uint))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取用户信息失败", "error": "获取用户信息失败"})
		return
	}

	// 获取用户配置
	userConfig, err := user.GetUserConfig()
	if err != nil {
		// 如果获取配置失败，使用默认配置
		userConfig = model.GetDefaultUserConfig()
	}

	// 获取用户可用的存储策略：与上传校验同一口径（availableStrategyIDs）——
	// 管理员全部；普通用户仅已分配的；未分配任何策略时仅默认策略。
	// 此前未分配时回退全部策略，前端能选到上传必失败的策略。
	allStrategies, err := model.GetAllStrategies(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取存储策略失败", "error": "获取存储策略失败"})
		return
	}
	availableIDs, err := availableStrategyIDs(model.DB, user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取存储策略失败", "error": "获取存储策略失败"})
		return
	}
	visibleStrategies := make([]model.Strategies, 0, len(allStrategies))
	for _, st := range allStrategies {
		if availableIDs[st.ID] {
			visibleStrategies = append(visibleStrategies, st)
		}
	}
	strategies := make([]StrategyInfo, 0, len(visibleStrategies))
	for _, strategy := range visibleStrategies {
		strategies = append(strategies, StrategyInfo{
			ID:           strategy.ID,
			Name:         strategy.Name,
			Introduction: strategy.Introduction,
			Key:          strategy.StrategyKey,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "获取成功",
		"data": gin.H{
			"user": gin.H{
				"id":              user.ID,
				"account":         user.Email,
				"name":            user.Name,
				"is_admin":        user.IsAdmin == 1,
				"image_nums":      user.ImageNums,
				"capacity":        user.Capacity,
				"policy_group_id": user.PolicyGroupID,
				"created_at":      user.CreatedAt,
				"registered_ip":   user.RegisteredIP,
			},
			"strategies": strategies,
			"config": gin.H{
				"default_strategy":      userConfig.DefaultStrategy,
				"default_permission":    userConfig.DefaultPermission,
				"pasted_action":         userConfig.PastedAction,
				"is_auto_clear_preview": userConfig.IsAutoClearPreview,
			},
		},
	})
}
