package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"
)

// PersonalAccessToken 个人访问令牌表
// 存储用户的API访问令牌，用于程序化访问。
//
// 安全设计：
//   - 明文 token 只在创建时返回一次，库里只存 SHA-256 哈希（TokenHash）；
//     DB/备份泄露后哈希不可逆推（token 本身是 32 字节随机串，熵足够）。
//   - 归属以 UserID 为准，Username 仅作展示与旧数据兼容；
//     改账号名不会让旧 token 被同名新账号继承。
//   - ExpiresAt 为空表示永不过期。
//   - Token 列为历史遗留：旧版明文存储，校验/列表时自动升级为哈希并清空。
type PersonalAccessToken struct {
	ID          uint       `gorm:"primaryKey;autoIncrement;comment:令牌ID"`
	ApiName     string     `gorm:"not null;comment:API名称"`
	UserID      uint       `gorm:"not null;default:0;index;comment:所属用户ID"`
	Username    string     `gorm:"not null;comment:所属用户名(展示/旧数据兼容)"`
	Token       string     `gorm:"type:varchar(255);not null;default:'';comment:历史明文令牌(已弃用,升级后清空)"`
	TokenHash   string     `gorm:"type:varchar(64);not null;default:'';index;comment:令牌SHA-256哈希"`
	TokenPrefix string     `gorm:"type:varchar(16);not null;default:'';comment:令牌前缀(列表展示用)"`
	ExpiresAt   *time.Time `gorm:"comment:过期时间(空=永不过期)"`
	LastUsedAt  *time.Time `gorm:"comment:最近使用时间"`
	CreatedAt   time.Time  `gorm:"autoCreateTime;comment:创建时间"`
	UpdatedAt   time.Time  `gorm:"autoUpdateTime;comment:更新时间"`
}

// HashPersonalAccessToken 计算 PAT 的存储哈希。
func HashPersonalAccessToken(tokenStr string) string {
	sum := sha256.Sum256([]byte(tokenStr))
	return hex.EncodeToString(sum[:])
}

// IsExpired 判断令牌是否已过期。
func (t *PersonalAccessToken) IsExpired() bool {
	return t.ExpiresAt != nil && time.Now().After(*t.ExpiresAt)
}

var ErrTokenExpired = errors.New("token 已过期")

// CreatePersonalAccessToken 创建个人访问令牌。
// 调用方把明文放在 token.Token 传入，本函数落库前转为哈希并清空明文；
// 明文需由调用方在调用前自行留存以便一次性返回给用户。
func CreatePersonalAccessToken(db *gorm.DB, token *PersonalAccessToken) error {
	if token.Token != "" {
		token.TokenHash = HashPersonalAccessToken(token.Token)
		if len(token.Token) > 8 {
			token.TokenPrefix = token.Token[:8]
		} else {
			token.TokenPrefix = token.Token
		}
		token.Token = ""
	}
	return db.Create(token).Error
}

// upgradeLegacyToken 把旧版明文 token 记录升级为哈希存储，并绑定 UserID。
// plaintext 为库中现存明文（列表场景）或用户本次提交的明文（校验场景）。
func upgradeLegacyToken(db *gorm.DB, token *PersonalAccessToken, plaintext string) {
	updates := map[string]interface{}{
		"token":        "",
		"token_hash":   HashPersonalAccessToken(plaintext),
		"token_prefix": tokenPrefixOf(plaintext),
	}
	if token.UserID == 0 && token.Username != "" {
		if user, err := GetUserByEmail(db, token.Username); err == nil {
			updates["user_id"] = user.ID
			token.UserID = user.ID
		}
	}
	_ = db.Model(&PersonalAccessToken{}).Where("id = ?", token.ID).Updates(updates).Error
	token.Token = ""
	token.TokenHash = updates["token_hash"].(string)
	token.TokenPrefix = updates["token_prefix"].(string)
}

func tokenPrefixOf(tokenStr string) string {
	if len(tokenStr) > 8 {
		return tokenStr[:8]
	}
	return tokenStr
}

// GetPersonalAccessTokenByID 根据ID获取个人访问令牌
func GetPersonalAccessTokenByID(db *gorm.DB, id uint) (*PersonalAccessToken, error) {
	var token PersonalAccessToken
	err := db.First(&token, id).Error
	if err != nil {
		return nil, err
	}
	return &token, nil
}

// GetPersonalAccessTokenByToken 根据明文令牌校验并获取记录。
// 先按哈希查；未命中再兼容旧版明文记录，命中后自动升级为哈希。
// 过期令牌返回 ErrTokenExpired。
func GetPersonalAccessTokenByToken(db *gorm.DB, tokenStr string) (*PersonalAccessToken, error) {
	if tokenStr == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var token PersonalAccessToken
	err := db.Where("token_hash = ?", HashPersonalAccessToken(tokenStr)).First(&token).Error
	if err != nil {
		// 兼容旧版明文存储
		if err2 := db.Where("token = ?", tokenStr).First(&token).Error; err2 != nil {
			return nil, err2
		}
		upgradeLegacyToken(db, &token, tokenStr)
	}
	if token.IsExpired() {
		return nil, ErrTokenExpired
	}
	// 旧记录可能还没绑 UserID（哈希命中但 user_id=0）：按 Username 补绑
	if token.UserID == 0 && token.Username != "" {
		if user, err := GetUserByEmail(db, token.Username); err == nil {
			token.UserID = user.ID
			_ = db.Model(&PersonalAccessToken{}).Where("id = ?", token.ID).Update("user_id", user.ID).Error
		}
	}
	// 最近使用时间每小时最多写一次，避免上传热路径每请求写库
	if token.LastUsedAt == nil || time.Since(*token.LastUsedAt) > time.Hour {
		now := time.Now()
		token.LastUsedAt = &now
		_ = db.Model(&PersonalAccessToken{}).Where("id = ?", token.ID).Update("last_used_at", now).Error
	}
	return &token, nil
}

// GetPersonalAccessTokensByUserID 获取用户的所有令牌（含尚未绑定的旧记录，顺带升级）。
func GetPersonalAccessTokensByUserID(db *gorm.DB, userID uint, username string) ([]PersonalAccessToken, error) {
	var tokens []PersonalAccessToken
	err := db.Where("user_id = ? OR (user_id = 0 AND username = ?)", userID, username).Find(&tokens).Error
	if err != nil {
		return nil, err
	}
	for i := range tokens {
		if tokens[i].Token != "" {
			// 库里还有明文：直接哈希升级，令牌本身继续可用
			upgradeLegacyToken(db, &tokens[i], tokens[i].Token)
		} else if tokens[i].UserID == 0 {
			tokens[i].UserID = userID
			_ = db.Model(&PersonalAccessToken{}).Where("id = ?", tokens[i].ID).Update("user_id", userID).Error
		}
	}
	return tokens, nil
}

// GetPersonalAccessTokensByUsername 兼容旧调用；新代码请用 ByUserID。
func GetPersonalAccessTokensByUsername(db *gorm.DB, username string) ([]PersonalAccessToken, error) {
	var tokens []PersonalAccessToken
	err := db.Where("username = ?", username).Find(&tokens).Error
	return tokens, err
}

// GetAllPersonalAccessTokens 获取所有个人访问令牌
func GetAllPersonalAccessTokens(db *gorm.DB) ([]PersonalAccessToken, error) {
	var tokens []PersonalAccessToken
	err := db.Find(&tokens).Error
	return tokens, err
}

// UpdatePersonalAccessToken 更新个人访问令牌
func UpdatePersonalAccessToken(db *gorm.DB, token *PersonalAccessToken) error {
	return db.Save(token).Error
}

// DeletePersonalAccessToken 删除个人访问令牌
func DeletePersonalAccessToken(db *gorm.DB, id uint) error {
	return db.Delete(&PersonalAccessToken{}, id).Error
}

// DeletePersonalAccessTokensByUser 删除用户的所有个人访问令牌（按 ID，兼容旧记录）。
func DeletePersonalAccessTokensByUser(db *gorm.DB, userID uint, username string) error {
	return db.Where("user_id = ? OR (user_id = 0 AND username = ?)", userID, username).Delete(&PersonalAccessToken{}).Error
}

// DeletePersonalAccessTokensByUsername 兼容旧调用。
func DeletePersonalAccessTokensByUsername(db *gorm.DB, username string) error {
	return db.Where("username = ?", username).Delete(&PersonalAccessToken{}).Error
}
