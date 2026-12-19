package api

import (
	"Slink/model"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// ---- 上传策略组管理 ----

// GetUploadPolicyGroups 获取所有上传策略组列表
func GetUploadPolicyGroups(c *gin.Context) {
	groups, err := model.GetAllUploadPolicyGroups(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取策略组失败"})
		return
	}
	// 统计每个策略组下的用户数
	type GroupWithStats struct {
		model.UploadPolicyGroup
		UserCount int64 `json:"user_count"`
	}
	result := make([]GroupWithStats, 0, len(groups))
	for _, g := range groups {
		var count int64
		if g.IsDefault == 1 {
			// 未分配策略组的用户（policy_group_id=0）实际生效的是默认组，
			// 统计时并入默认组，否则保存/分配后用户数看起来忽多忽少。
			model.DB.Model(&model.User{}).Where("policy_group_id = ? OR policy_group_id = 0", g.ID).Count(&count)
		} else {
			model.DB.Model(&model.User{}).Where("policy_group_id = ?", g.ID).Count(&count)
		}
		result = append(result, GroupWithStats{UploadPolicyGroup: g, UserCount: count})
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "data": result})
}

// GetUploadPolicyGroup 获取单个上传策略组详情
func GetUploadPolicyGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的ID"})
		return
	}
	g, err := model.GetUploadPolicyGroupByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "策略组不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "data": g.ToGroupConfig()})
}

// CreateUploadPolicyGroup 创建上传策略组
func CreateUploadPolicyGroup(c *gin.Context) {
	var body struct {
		Name        string            `json:"name" binding:"required"`
		Description string            `json:"description"`
		Config      model.GroupConfig `json:"config"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误"})
		return
	}
	if err := model.ValidateGroupConfig(&body.Config); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}
	model.NormalizeWatermarkConfig(body.Config.WatermarkConfigs)
	g := &model.UploadPolicyGroup{
		Name:        body.Name,
		Description: body.Description,
	}
	g.SetGroupConfig(&body.Config)
	if err := model.CreateUploadPolicyGroup(model.DB, g); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "创建成功", "data": g})
}

// UpdateUploadPolicyGroup 更新上传策略组
func UpdateUploadPolicyGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的ID"})
		return
	}
	existing, err := model.GetUploadPolicyGroupByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "策略组不存在"})
		return
	}
	var body struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Config      json.RawMessage `json:"config"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误"})
		return
	}
	if body.Name != "" {
		existing.Name = body.Name
	}
	existing.Description = body.Description
	if len(body.Config) > 0 && string(body.Config) != "null" {
		cfg, err := mergeGroupConfig(existing.ToGroupConfig(), body.Config)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误"})
			return
		}
		if err := model.ValidateGroupConfig(cfg); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
			return
		}
		model.NormalizeWatermarkConfig(cfg.WatermarkConfigs)
		existing.SetGroupConfig(cfg)
	}
	if err := model.UpdateUploadPolicyGroup(model.DB, existing); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存失败"})
		return
	}
	syncLegacyGlobalPolicy(existing)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "保存成功"})
}

// DeleteUploadPolicyGroup 删除上传策略组
func DeleteUploadPolicyGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的ID"})
		return
	}
	g, err := model.GetUploadPolicyGroupByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "策略组不存在"})
		return
	}
	if g.IsDefault == 1 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "不能删除默认策略组"})
		return
	}
	// 将该策略组下的用户移回默认策略组
	defaultGroup, _ := model.GetDefaultUploadPolicyGroup(model.DB)
	if defaultGroup != nil {
		model.DB.Model(&model.User{}).Where("policy_group_id = ?", g.ID).Update("policy_group_id", defaultGroup.ID)
	}
	if err := model.DeleteUploadPolicyGroup(model.DB, uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "删除失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "删除成功"})
}

// ---- 用户上传策略组分配 ----

// SetDefaultPolicyGroup 设置默认上传策略组
func SetDefaultPolicyGroup(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的ID"})
		return
	}
	g, err := model.GetUploadPolicyGroupByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "策略组不存在"})
		return
	}
	// 先将所有策略组设为非默认
	model.DB.Model(&model.UploadPolicyGroup{}).Where("is_default = ?", 1).Update("is_default", 0)
	// 设置当前策略组为默认
	g.IsDefault = 1
	model.DB.Save(g)
	syncLegacyGlobalPolicy(g)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "已设为默认策略组"})
}

// SetUserPolicyGroup 设置用户的上传策略组
func SetUserPolicyGroup(c *gin.Context) {
	userID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "无效的用户ID"})
		return
	}
	var body struct {
		PolicyGroupID uint `json:"policy_group_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误"})
		return
	}
	// 验证策略组存在
	if _, err := model.GetUploadPolicyGroupByID(model.DB, body.PolicyGroupID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "策略组不存在"})
		return
	}
	model.DB.Model(&model.User{}).Where("id = ?", userID).Update("policy_group_id", body.PolicyGroupID)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "设置成功"})
}

// ---- 兼容旧接口 ----

// GetUploadPolicy 获取当前用户的上传策略（兼容）
func GetUploadPolicy(c *gin.Context) {
	userID, _ := c.Get("userID")
	if userID != nil {
		pg, err := model.GetUserUploadPolicyGroup(model.DB, userID.(uint))
		if err == nil && pg != nil {
			c.JSON(http.StatusOK, gin.H{"status": true, "message": "获取成功", "data": pg.ToGroupConfig()})
			return
		}
	}
	pol, err := model.GetGlobalUploadPolicy(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取上传策略失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "获取成功", "data": pol})
}

// UpdateUploadPolicy 更新默认策略组的上传策略（兼容）
func UpdateUploadPolicy(c *gin.Context) {
	var raw json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请求参数错误"})
		return
	}
	defaultGroup, err := model.GetDefaultUploadPolicyGroup(model.DB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "默认策略组不存在"})
		return
	}
	cfg, err := mergeGroupConfig(defaultGroup.ToGroupConfig(), raw)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请求参数错误"})
		return
	}
	if err := model.ValidateGroupConfig(cfg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
		return
	}
	model.NormalizeWatermarkConfig(cfg.WatermarkConfigs)
	defaultGroup.SetGroupConfig(cfg)
	if err := model.UpdateUploadPolicyGroup(model.DB, defaultGroup); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存失败"})
		return
	}
	syncLegacyGlobalPolicy(defaultGroup)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "保存成功"})
}

// mergeGroupConfig 把请求 JSON 合并到现有策略上：请求未携带的字段
// （如前端表单不发送的 image_save_format/quality、原图保护、缓存 TTL、
// 限流窗口）保留原值，不被零值清掉；显式携带的字段（含 0/null）尊重原值。
func mergeGroupConfig(existing *model.GroupConfig, raw json.RawMessage) (*model.GroupConfig, error) {
	base, err := json.Marshal(existing)
	if err != nil {
		return nil, err
	}
	merged := map[string]json.RawMessage{}
	if err := json.Unmarshal(base, &merged); err != nil {
		return nil, err
	}
	incoming := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return nil, err
	}
	for k, v := range incoming {
		merged[k] = v
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	var cfg model.GroupConfig
	if err := json.Unmarshal(out, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// syncLegacyGlobalPolicy 默认策略组保存后同步旧单例表（兼容镜像），
// 避免任何仍读旧表的路径拿到过期值。策略组始终是唯一数据源。
func syncLegacyGlobalPolicy(g *model.UploadPolicyGroup) {
	if g == nil || g.IsDefault != 1 {
		return
	}
	_ = model.SaveGlobalUploadPolicyFromGroupConfig(model.DB, g.ToGroupConfig())
}
