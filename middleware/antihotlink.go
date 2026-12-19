package middleware

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// AntiHotlinkMiddleware 防盗链中间件。
// allowedDomains 为空表示"启用了防盗链但没配白名单"——此时拒绝带 Referer
// 的请求（fail-closed），而不是旧版的放行所有。
// allowEmpty 是否允许空 Referer（直接访问/浏览器隐私策略不发 Referer）。
func AntiHotlinkMiddleware(allowedDomains []string, allowEmpty bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !CheckReferer(c, allowedDomains, allowEmpty) {
			c.JSON(http.StatusForbidden, gin.H{
				"status":  false,
				"message": "禁止盗链访问",
			})
			c.Abort()
			return
		}
		c.Next()
	}
}

// CheckReferer 检查 Referer 是否合法：解析 URL 后精确比对 host，
// 允许配置域名本身及其子域名（host == domain 或 host 以 ".domain" 结尾）。
// 旧版 strings.Contains 可被 example.com.evil.com / evil.com/?example.com 绕过。
func CheckReferer(c *gin.Context, allowedDomains []string, allowEmpty bool) bool {
	referer := strings.TrimSpace(c.GetHeader("Referer"))
	if referer == "" {
		return allowEmpty
	}
	return RefererHostAllowed(referer, allowedDomains)
}

// RefererHostAllowed 纯函数版 host 匹配，便于测试。
func RefererHostAllowed(referer string, allowedDomains []string) bool {
	host := refererHost(referer)
	if host == "" {
		return false
	}
	for _, domain := range allowedDomains {
		d := normalizeAllowedDomain(domain)
		if d == "" {
			continue
		}
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// refererHost 从 Referer 中提取小写 host（去端口）。
func refererHost(referer string) string {
	u, err := url.Parse(referer)
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// normalizeAllowedDomain 把配置项归一化为纯域名：
// 支持 "example.com"、"*.example.com"、"https://example.com:8080/path"、"example.com:8080"。
func normalizeAllowedDomain(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" {
		return ""
	}
	if strings.Contains(d, "://") {
		if u, err := url.Parse(d); err == nil && u.Host != "" {
			d = u.Hostname()
		}
	} else {
		// 去掉可能带的路径
		if i := strings.Index(d, "/"); i >= 0 {
			d = d[:i]
		}
		// 去掉端口（IPv6 字面量原样保留交给 net.SplitHostPort 处理失败即保留）
		if host, _, err := net.SplitHostPort(d); err == nil {
			d = host
		}
	}
	d = strings.TrimPrefix(d, "*.")
	d = strings.TrimPrefix(d, ".")
	return strings.TrimSuffix(d, ".")
}
