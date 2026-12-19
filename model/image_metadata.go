package model

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ImageMetadata 图片智能元数据（EXIF + 规则分类 + 感知哈希）。
// 独立表不污染图床主表；image_id 唯一，一张图一条。
// 由上传后异步任务或管理员回填写入，处理失败只记 status，不影响图片本身。
type ImageMetadata struct {
	ID            uint       `gorm:"primaryKey;autoIncrement"`
	ImageID       uint       `gorm:"not null;uniqueIndex:idx_image_metadata_image;comment:图片ID"`
	UserID        uint       `gorm:"not null;index:idx_image_metadata_user_taken,priority:1;comment:属主(冗余,便于按用户查时间线)"`
	TakenAt       *time.Time `gorm:"index:idx_image_metadata_user_taken,priority:2;comment:拍摄时间(EXIF,兜底上传时间)"`
	TakenAtSrc    string     `gorm:"size:16;comment:taken_at来源 exif/file/upload"`
	CameraMake    string     `gorm:"size:128"`
	CameraModel   string     `gorm:"size:128;index:idx_image_metadata_model"`
	LensModel     string     `gorm:"size:191"`
	ISO           int        `gorm:"comment:感光度,0未知"`
	FNumber       float64    `gorm:"comment:光圈值,0未知"`
	ExposureTime  string     `gorm:"size:32;comment:快门,如 1/640"`
	FocalLength   float64    `gorm:"comment:焦距mm,0未知"`
	GPSLat        *float64   `gorm:"comment:纬度"`
	GPSLng        *float64   `gorm:"comment:经度"`
	Width         int64      `gorm:"comment:像素宽(已按orientation校正)"`
	Height        int64      `gorm:"comment:像素高(已按orientation校正)"`
	Orientation   int        `gorm:"comment:EXIF方向1-8,0未知"`
	Software      string     `gorm:"size:128"`
	DHash         int64      `gorm:"comment:64位感知哈希位模式(int64存储兼容SQLite),0未计算"`
	DominantColor string     `gorm:"size:7;comment:主色 #rrggbb"`
	IsScreenshot  bool       `gorm:"comment:规则判定截图"`
	IsSelfie      bool       `gorm:"comment:规则判定自拍(前置镜头)"`
	IsPanorama    bool       `gorm:"comment:规则判定全景(宽高比>2.5)"`
	IsFavorite    bool       `gorm:"index:idx_image_metadata_favorite;comment:用户收藏"`
	IsNSFW        bool       `gorm:"index:idx_image_metadata_nsfw;comment:敏感图标记(auto-tag插件判定,照片页默认隐藏)"`
	NSFWScore     float64    `gorm:"comment:敏感置信度0~1,0未判定"`
	ThumbPath     string     `gorm:"size:255;comment:本地缩略图相对路径,空=未生成"`
	Status        string     `gorm:"size:16;not null;default:pending;comment:pending/done/failed"`
	Error         string     `gorm:"size:255;comment:最近一次处理错误"`
	CreatedAt     time.Time  `gorm:"autoCreateTime"`
	UpdatedAt     time.Time  `gorm:"autoUpdateTime"`
}

func (ImageMetadata) TableName() string { return "image_metadata" }

// UpsertImageMetadata 按 image_id 插入或更新（保留 IsFavorite/IsNSFW/NSFWScore 不被处理任务覆盖）。
func UpsertImageMetadata(db *gorm.DB, m *ImageMetadata) error {
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "image_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"user_id", "taken_at", "taken_at_src", "camera_make", "camera_model",
			"lens_model", "iso", "f_number", "exposure_time", "focal_length",
			"gps_lat", "gps_lng", "width", "height", "orientation", "software",
			"d_hash", "dominant_color", "is_screenshot", "is_selfie", "is_panorama",
			"thumb_path", "status", "error", "updated_at",
		}),
	}).Create(m).Error
}

func GetImageMetadata(db *gorm.DB, imageID uint) (*ImageMetadata, error) {
	var m ImageMetadata
	err := db.Where("image_id = ?", imageID).First(&m).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// GetImageMetadataMap 批量取元数据（列表接口避免 N+1）。
func GetImageMetadataMap(db *gorm.DB, imageIDs []uint) map[uint]*ImageMetadata {
	out := make(map[uint]*ImageMetadata, len(imageIDs))
	if len(imageIDs) == 0 {
		return out
	}
	var rows []ImageMetadata
	if err := db.Where("image_id IN ?", imageIDs).Find(&rows).Error; err != nil {
		return out
	}
	for i := range rows {
		out[rows[i].ImageID] = &rows[i]
	}
	return out
}
