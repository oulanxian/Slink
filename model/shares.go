package model

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// Share 图片分享记录表
// 存储用户分享图片的记录，支持密码保护、过期时间等功能
type Share struct {
	ID        uint       `gorm:"primaryKey;autoIncrement;comment:分享ID" json:"id"`
	UserID    uint       `gorm:"not null;index;comment:用户ID" json:"user_id"`
	ImageID   uint       `gorm:"not null;index;comment:图片ID" json:"image_id"`
	ShareCode string     `gorm:"type:varchar(32);uniqueIndex;not null;comment:分享码" json:"share_code"`
	Password  string     `gorm:"type:varchar(255);comment:分享密码(加密存储)" json:"-"` // 密码（加密存储）
	ExpiresAt *time.Time `gorm:"comment:过期时间" json:"expires_at"`
	ViewCount int        `gorm:"default:0;comment:查看次数" json:"view_count"`         // 查看次数
	MaxViews  int        `gorm:"default:0;comment:最大查看次数 0表示无限制" json:"max_views"` // 最大查看次数（0表示无限制）
	IsActive  bool       `gorm:"default:true;comment:是否激活" json:"is_active"`       // 是否激活
	CreatedAt time.Time  `gorm:"autoCreateTime;comment:创建时间" json:"created_at"`
	UpdatedAt time.Time  `gorm:"autoUpdateTime;comment:更新时间" json:"updated_at"`
}

// ErrShareViewLimit 分享已达查看上限/已过期/未激活
var ErrShareViewLimit = errors.New("分享已过期或已达查看上限")

const (
	// MaxShareExpiresInHours 分享有效期上限（10 年），防溢出
	MaxShareExpiresInHours = 24 * 365 * 10
	// MaxShareViewsLimit 最大查看次数上限
	MaxShareViewsLimit = 1_000_000
)

// ValidateShareParams 校验分享参数：负数拒绝，超上限拒绝（防 time.Duration 溢出）
func ValidateShareParams(expiresInHours, maxViews int) error {
	if expiresInHours < 0 || expiresInHours > MaxShareExpiresInHours {
		return fmt.Errorf("expires_in 必须在 0~%d 小时之间", MaxShareExpiresInHours)
	}
	if maxViews < 0 || maxViews > MaxShareViewsLimit {
		return fmt.Errorf("max_views 必须在 0~%d 之间", MaxShareViewsLimit)
	}
	return nil
}

// ShareExpiry 由小时数计算过期时间（0 表示永不过期）
func ShareExpiry(expiresInHours int) (*time.Time, error) {
	if err := ValidateShareParams(expiresInHours, 0); err != nil {
		return nil, err
	}
	if expiresInHours == 0 {
		return nil, nil
	}
	t := time.Now().Add(time.Duration(expiresInHours) * time.Hour)
	return &t, nil
}

// CreateShare 创建分享
func CreateShare(db *gorm.DB, share *Share) error {
	if share.MaxViews < 0 || share.MaxViews > MaxShareViewsLimit {
		return fmt.Errorf("max_views 必须在 0~%d 之间", MaxShareViewsLimit)
	}
	if share.ViewCount < 0 {
		return fmt.Errorf("view_count 不能为负数")
	}
	return db.Create(share).Error
}

// GetShareByCode 根据分享码获取分享
func GetShareByCode(db *gorm.DB, code string) (*Share, error) {
	var share Share
	err := db.Where("share_code = ?", code).First(&share).Error
	if err != nil {
		return nil, err
	}
	return &share, nil
}

// GetShareByID 根据ID获取分享
func GetShareByID(db *gorm.DB, id uint) (*Share, error) {
	var share Share
	err := db.First(&share, id).Error
	if err != nil {
		return nil, err
	}
	return &share, nil
}

// GetSharesByUserID 根据用户ID获取所有分享
func GetSharesByUserID(db *gorm.DB, userID uint) ([]Share, error) {
	var shares []Share
	err := db.Where("user_id = ?", userID).Order("created_at DESC").Find(&shares).Error
	return shares, err
}

// GetSharesByImageID 根据图片ID获取所有分享
func GetSharesByImageID(db *gorm.DB, imageID uint) ([]Share, error) {
	var shares []Share
	err := db.Where("image_id = ?", imageID).Order("created_at DESC").Find(&shares).Error
	return shares, err
}

// UpdateShare 更新分享
func UpdateShare(db *gorm.DB, share *Share) error {
	return db.Save(share).Error
}

// DeleteShare 删除分享
func DeleteShare(db *gorm.DB, id uint) error {
	return db.Delete(&Share{}, id).Error
}

// ClaimShareView 原子地占用一次查看名额：仅当分享激活、未过期且
// 未达 MaxViews 时自增并返回 true。并发下不会超次数。
// api/share.go 应改用本函数并在返回 false 时拒绝访问（当前 Increment
// 路径已改为条件自增，计数不会超限，但响应仍可能多放行一次）。
func ClaimShareView(db *gorm.DB, id uint) (bool, error) {
	res := db.Model(&Share{}).
		Where("id = ? AND is_active = ? AND (max_views <= 0 OR view_count < max_views) AND (expires_at IS NULL OR expires_at > ?)",
			id, true, time.Now()).
		UpdateColumn("view_count", gorm.Expr("view_count + ?", 1))
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// IncrementShareViewCount 增加分享查看次数（条件自增，达上限返回 ErrShareViewLimit）
func IncrementShareViewCount(db *gorm.DB, id uint) error {
	ok, err := ClaimShareView(db, id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrShareViewLimit
	}
	return nil
}

// IsShareExpired 检查分享是否过期
func (s *Share) IsExpired() bool {
	if s.ExpiresAt != nil && s.ExpiresAt.Before(time.Now()) {
		return true
	}
	if s.MaxViews > 0 && s.ViewCount >= s.MaxViews {
		return true
	}
	return false
}

// IsShareValid 检查分享是否有效
func (s *Share) IsValid() bool {
	return s.IsActive && !s.IsExpired()
}
