package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ImageTag 图片标签（自动标签插件写入，source=auto-tag；预留 manual）。
// 独立表便于标签云聚合与按标签查图；(image_id, tag, source) 唯一，
// 重跑打标时按来源整批替换，不误删其它来源标签。
type ImageTag struct {
	ID        uint      `gorm:"primaryKey;autoIncrement"`
	ImageID   uint      `gorm:"not null;uniqueIndex:idx_image_tags_unique,priority:1;index:idx_image_tags_image;comment:图片ID"`
	UserID    uint      `gorm:"not null;index:idx_image_tags_user_tag,priority:1;comment:属主(冗余,便于按用户聚合标签云)"`
	Tag       string    `gorm:"size:64;not null;uniqueIndex:idx_image_tags_unique,priority:2;index:idx_image_tags_user_tag,priority:2;comment:标签名"`
	Score     float64   `gorm:"comment:置信度0~1,手动标签为1"`
	Source    string    `gorm:"size:32;not null;default:auto-tag;uniqueIndex:idx_image_tags_unique,priority:3;comment:来源 auto-tag/manual"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

func (ImageTag) TableName() string { return "image_tags" }

// TagScore 插件返回的单个标签。
type TagScore struct {
	Tag   string
	Score float64
}

// ReplaceImageTags 整批替换某图某来源的标签（事务：删旧插新）。
// tags 为空表示清掉该来源旧标签（插件判定无标签时也应同步）。
func ReplaceImageTags(db *gorm.DB, imageID, userID uint, source string, tags []TagScore) error {
	if source == "" {
		source = "auto-tag"
	}
	seen := map[string]bool{}
	rows := make([]ImageTag, 0, len(tags))
	for _, t := range tags {
		name := strings.TrimSpace(t.Tag)
		if name == "" || seen[name] {
			continue
		}
		if r := []rune(name); len(r) > 64 {
			name = string(r[:64])
		}
		seen[name] = true
		score := t.Score
		if score < 0 {
			score = 0
		}
		if score > 1 {
			score = 1
		}
		rows = append(rows, ImageTag{
			ImageID: imageID, UserID: userID, Tag: name, Score: score, Source: source,
		})
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("image_id = ? AND source = ?", imageID, source).
			Delete(&ImageTag{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "image_id"}, {Name: "tag"}, {Name: "source"}},
			DoUpdates: clause.AssignmentColumns([]string{"user_id", "score", "updated_at"}),
		}).Create(&rows).Error
	})
}

// DeleteImageTags 删除图片的全部标签（删图时清理）。
func DeleteImageTags(db *gorm.DB, imageIDs []uint) error {
	if len(imageIDs) == 0 {
		return nil
	}
	return db.Where("image_id IN ?", imageIDs).Delete(&ImageTag{}).Error
}
