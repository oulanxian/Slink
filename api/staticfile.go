package api

import (
	"Slink/middleware"
	"Slink/model"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

func IndexHtml(c *gin.Context) {
	c.HTML(http.StatusOK, "index.html", gin.H{
		"title": "index",
	})
}

var (
	errStaticNotFound  = errors.New("文件不存在")
	errStaticForbidden = errors.New("禁止访问该文件")
)

// resolveStaticPath 把请求路径解析为 static 目录内的真实文件路径。
// 防御：路径穿越（../、绝对路径）、目录列表、符号链接穿透到 static 之外。
func resolveStaticPath(staticRoot, reqPath string) (string, error) {
	// URL 路径统一用正斜杠清理；拒绝空路径与目录本身
	clean := path.Clean("/" + strings.ReplaceAll(reqPath, "\\", "/"))
	if clean == "/" || clean == "." {
		return "", errStaticNotFound
	}
	rel := strings.TrimPrefix(clean, "/")

	rootAbs, err := filepath.Abs(staticRoot)
	if err != nil {
		return "", err
	}
	// static 根目录本身可能是符号链接，先解析真实路径作为基准
	if realRoot, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = realRoot
	}

	fullPath := filepath.Join(rootAbs, filepath.FromSlash(rel))

	// filepath.Rel 校验：结果以 .. 开头即越界（比 HasPrefix 严格，防 static-evil 兄弟目录）
	relCheck, err := filepath.Rel(rootAbs, fullPath)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errStaticForbidden
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errStaticNotFound
		}
		return "", err
	}
	if info.IsDir() {
		// 拒绝目录请求，杜绝 http.ServeFile 的目录列表泄露全部图片路径
		return "", errStaticNotFound
	}

	// 符号链接穿透校验：真实路径仍须在 static 内
	realPath, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		return "", errStaticNotFound
	}
	relReal, err := filepath.Rel(rootAbs, realPath)
	if err != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
		return "", errStaticForbidden
	}
	return realPath, nil
}

// privateImageOwners 查询该路径对应的图片记录权限。
// 返回 (是否私有, 私有记录的属主ID集合)。
// 同一文件若存在公开记录（去重引用），则视为公开。
func privateImageOwners(relPath string) (bool, map[uint]bool) {
	if model.DB == nil {
		return false, nil
	}
	// images.path 历史上有带 static/ 前缀与不带两种存法，两种都查
	variants := []string{relPath, "static/" + relPath}
	var images []model.Images
	if err := model.DB.Where("path IN ?", variants).Find(&images).Error; err != nil || len(images) == 0 {
		// 查不到记录（如 nginx 兼容层旧文件、手动放入）按公开处理，不阻断存量外链
		return false, nil
	}
	owners := map[uint]bool{}
	hasPrivate := false
	for _, img := range images {
		if img.Permissions == 1 {
			hasPrivate = true
			owners[img.UserID] = true
		} else {
			return false, nil // 有公开记录，文件本身已公开
		}
	}
	return hasPrivate, owners
}

// ServeProtectedImage 提供受防盗链/私有权限保护的图片
func ServeProtectedImage(c *gin.Context) {
	// 防盗链（启用但未配域名时 CheckReferer fail-closed 拒绝）
	if enableAntihotlink, _ := model.GetConfigValue(model.DB, "enable_antihotlink"); enableAntihotlink == "true" {
		domainsStr, _ := model.GetConfigValue(model.DB, "antihotlink_domains")
		var allowedDomains []string
		for _, d := range strings.Split(domainsStr, ",") {
			if d = strings.TrimSpace(d); d != "" {
				allowedDomains = append(allowedDomains, d)
			}
		}
		allowEmptyStr, _ := model.GetConfigValue(model.DB, "antihotlink_allow_empty")
		if !middleware.CheckReferer(c, allowedDomains, allowEmptyStr == "true") {
			c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "禁止盗链访问"})
			return
		}
	}

	reqPath := c.Param("filepath")
	fullPath, err := resolveStaticPath("static", reqPath)
	if err != nil {
		if errors.Is(err, errStaticForbidden) {
			c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "禁止访问该文件"})
		} else {
			c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "文件不存在"})
		}
		return
	}

	relPath := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(reqPath, "\\", "/")), "/")
	isPrivate, owners := privateImageOwners(relPath)
	if isPrivate {
		// 私有图授权方式（任一即可）：
		//  1. 签名 URL ?exp=&sig=（分享接口生成，<img> 可直接用）
		//  2. Authorization: Bearer <JWT/PAT> 且为属主或管理员
		authorized := middleware.VerifyStaticSignature(relPath, c.Query("exp"), c.Query("sig"))
		if !authorized {
			if user := middleware.OptionalAuthUser(c); user != nil && (user.IsAdmin == 1 || owners[user.ID]) {
				authorized = true
			}
		}
		if !authorized {
			c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "该图片为私有图片，需要授权访问"})
			return
		}
		c.Header("Cache-Control", "private, no-store")
	} else {
		// 图片内容按 UUID 命名、永不变更，可安全长缓存
		c.Header("Cache-Control", "public, max-age=604800, immutable")
	}

	// 防内容嗅探型 XSS：改名上传的 HTML/SVG 不得被浏览器当页面执行
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox")
	c.File(fullPath)
}
