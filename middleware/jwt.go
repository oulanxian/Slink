package middleware

import (
	"Slink/model"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
)

// MinJWTSecretBytes JWT 密钥最小长度。未设置或过短时拒绝签发/校验，
// main 启动时也会 fail-closed 拒绝启动，杜绝内置弱密钥伪造管理员。
const MinJWTSecretBytes = 32

var ErrJWTSecretTooShort = errors.New("SLINK_JWT_SECRET 未设置或长度不足 32 字节")

// ValidateJWTSecret 供 main 在启动时调用：不满足直接拒绝启动。
func ValidateJWTSecret() error {
	if len(os.Getenv("SLINK_JWT_SECRET")) < MinJWTSecretBytes {
		return fmt.Errorf("%w（请设置长随机串，如 openssl rand -base64 48）", ErrJWTSecretTooShort)
	}
	return nil
}

func jwtSecret() ([]byte, error) {
	s := os.Getenv("SLINK_JWT_SECRET")
	if len(s) < MinJWTSecretBytes {
		return nil, ErrJWTSecretTooShort
	}
	return []byte(s), nil
}

type Claims struct {
	UserID uint
	Email  string
	// TokenVersion 与 users.token_version 比对，改密后旧 token 失效。
	TokenVersion uint `json:"tv"`
	jwt.RegisteredClaims
}

// GenerateToken 为用户签发 JWT（自动带上当前 TokenVersion）。
func GenerateToken(userID uint, email string) (string, error) {
	version := uint(0)
	if model.DB != nil {
		if user, err := model.GetUserByID(model.DB, userID); err == nil {
			version = user.TokenVersion
		}
	}
	return GenerateTokenWithVersion(userID, email, version)
}

func GenerateTokenWithVersion(userID uint, email string, tokenVersion uint) (string, error) {
	key, err := jwtSecret()
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := Claims{
		UserID:       userID,
		Email:        email,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(key)
}

func ParseToken(tokenStr string) (*Claims, error) {
	key, err := jwtSecret()
	if err != nil {
		return nil, err
	}
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		// 限定 HS256，防算法混淆（none/RS256 等）
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return key, nil
	})
	if err != nil {
		return nil, err
	}
	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		return claims, nil
	}
	return nil, errors.New("token 无效")
}

// ValidateClaimsUser 校验 token 对应用户仍存在且 TokenVersion 未被吊销。
// 用户被删/改密后旧 token 在此被拒。缓存与 DB 不一致时回源 DB 复核，
// 避免改密后新 token 被 5 秒用户缓存误拒。
func ValidateClaimsUser(claims *Claims) (*model.User, error) {
	user, err := GetCachedUser(claims.UserID)
	if err == nil && user.TokenVersion == claims.TokenVersion {
		return user, nil
	}
	// 缓存未命中/版本不一致：回源 DB
	fresh, ferr := model.GetUserByID(model.DB, claims.UserID)
	if ferr != nil {
		return nil, ferr
	}
	if fresh.TokenVersion != claims.TokenVersion {
		return nil, errors.New("token 已失效（密码已变更）")
	}
	InvalidateUserCache(claims.UserID)
	return fresh, nil
}

// extractBearerToken 从 Authorization 头提取 Bearer token。
func extractBearerToken(c *gin.Context) (string, bool) {
	authHeader := c.GetHeader("Authorization")
	const bearerPrefix = "Bearer "
	if len(authHeader) <= len(bearerPrefix) || !strings.EqualFold(authHeader[:len(bearerPrefix)], bearerPrefix) {
		return "", false
	}
	token := strings.TrimSpace(authHeader[len(bearerPrefix):])
	return token, token != ""
}

func JWTAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := extractBearerToken(c)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "未提供Token或格式错误，应为 Bearer token", "error": "未提供Token或格式错误，应为 Bearer token"})
			c.Abort()
			return
		}
		claims, err := ParseToken(token)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "Token无效", "error": "Token无效"})
			c.Abort()
			return
		}
		user, err := ValidateClaimsUser(claims)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "Token无效或已失效", "error": "Token无效或已失效"})
			c.Abort()
			return
		}
		c.Set("userID", user.ID)
		c.Set("email", user.Email) // 兼容：存的是登录账号
		c.Set("account", user.Email)
		c.Set("isAdmin", user.IsAdmin)
		c.Next()
	}
}

// ---------------------------------------------------------------------------
// 私有图片签名 URL
//
// 私有图直链需要授权，但 <img> 标签带不了 Authorization 头，
// 因此提供 HMAC 签名查询参数方案：?exp=<unix>&sig=<hmac-sha256(path|exp)>
// 分享接口与（后续）图片列表接口可用 SignStaticPath 生成带签名的 URL。
// ---------------------------------------------------------------------------

// SignStaticPath 返回带签名与过期时间的查询串（不含 ?）。
func SignStaticPath(path string, ttl time.Duration) (string, error) {
	key, err := jwtSecret()
	if err != nil {
		return "", err
	}
	exp := time.Now().Add(ttl).Unix()
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "static|%s|%d", normalizeStaticPath(path), exp)
	return fmt.Sprintf("exp=%d&sig=%s", exp, hex.EncodeToString(mac.Sum(nil))), nil
}

// VerifyStaticSignature 校验签名查询参数。
func VerifyStaticSignature(path, expStr, sig string) bool {
	key, err := jwtSecret()
	if err != nil || expStr == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "static|%s|%d", normalizeStaticPath(path), exp)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(strings.ToLower(sig)))
}

func normalizeStaticPath(path string) string {
	p := strings.TrimSpace(strings.ReplaceAll(path, "\\", "/"))
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimPrefix(p, "static/")
	return p
}
