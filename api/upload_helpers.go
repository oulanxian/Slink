package api

import (
	"Slink/applog"
	"Slink/middleware"
	"Slink/model"
	"Slink/utils"
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ---------- 上传并发与请求体上限 ----------

// uploadSemaphore 全局上传并发上限（保护 1GB 小机器内存：每路上传全量进内存）
var uploadSemaphore = make(chan struct{}, 5)

// acquireUploadSlot 占用一个上传名额，等待超时或客户端断开时返回 false
func acquireUploadSlot(c *gin.Context) (release func(), ok bool) {
	select {
	case uploadSemaphore <- struct{}{}:
		return func() { <-uploadSemaphore }, true
	case <-c.Request.Context().Done():
		return nil, false
	case <-time.After(30 * time.Second):
		c.JSON(http.StatusTooManyRequests, gin.H{"status": false, "message": "上传并发已满，请稍后重试", "error": "上传并发已满，请稍后重试"})
		return nil, false
	}
}

// guardUploadRequest 在解析请求体之前设置大小上限并占用并发名额。
// 上限 = min(策略最大值, 64MB 硬上限) + 1MB multipart 开销。
// 必须在 c.FormFile / ShouldBindJSON 之前调用。返回 release 需 defer。
func guardUploadRequest(c *gin.Context, policy *model.GroupConfig) (func(), bool) {
	maxBytes := int64(policy.EffectiveMaximumFileSizeKB())*1024 + 1<<20
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	return acquireUploadSlot(c)
}

// guardJSONRequest URL 上传等 JSON 接口：请求体很小，64KB 足够
func guardJSONRequest(c *gin.Context) (func(), bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	return acquireUploadSlot(c)
}

// isBodyTooLarge 判断 FormFile/Bind 错误是否源于 MaxBytesReader 超限
func isBodyTooLarge(err error) bool {
	return err != nil && strings.Contains(err.Error(), "request body too large")
}

// validatePolicySuffix 扩展名是否在策略允许列表内（大小写/点号容忍）
func validatePolicySuffix(policy *model.GroupConfig, ext string) bool {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	for _, suffix := range policy.AcceptedFileSuffixes {
		if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(suffix), ".")) == ext {
			return true
		}
	}
	return false
}

// validateUploadContent 策略后缀 + 内容魔数/解码双重校验，失败已写响应
func validateUploadContent(c *gin.Context, policy *model.GroupConfig, data []byte, filename string) bool {
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(filename, "\\", "/")))
	if !validatePolicySuffix(policy, ext) {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "不支持的文件类型", "error": "不支持的文件类型"})
		return false
	}
	if _, _, _, err := utils.ValidateImageContent(data, ext); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error(), "error": err.Error()})
		return false
	}
	return true
}

// ---------- per-user / per-MD5 锁（配额与去重竞态） ----------

type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedLockEntry
}
type keyedLockEntry struct {
	mu   sync.Mutex
	refs int
}

var uploadLocks = &keyedMutex{locks: make(map[string]*keyedLockEntry)}

func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	e, ok := k.locks[key]
	if !ok {
		e = &keyedLockEntry{}
		k.locks[key] = e
	}
	e.refs++
	k.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// lockUploadCritical 串行化同一用户（配额检查->落盘->建记录）与
// 同一 MD5（去重检查->落盘->建记录）的临界区，防并发超配额/重复落盘孤儿。
// 固定加锁顺序 user -> md5，避免死锁。
func lockUploadCritical(userID uint, md5Str string) func() {
	unlockUser := uploadLocks.lock(fmt.Sprintf("user:%d", userID))
	unlockMD5 := uploadLocks.lock("md5:" + md5Str)
	return func() {
		unlockMD5()
		unlockUser()
	}
}

// ---------- URL 拉取（SSRF 防护） ----------

// blockedPrefixes 额外拦截的网段（CGNAT、文档、基准测试、保留段等）
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64，可能映射到内网 IPv4
}

// isBlockedIP 判断 IP 是否属于禁止访问的内网/保留地址
func isBlockedIP(ip net.IP) bool {
	addr, ok := netipxFromIP(ip)
	if !ok {
		return true
	}
	return isBlockedAddr(addr)
}

func netipxFromIP(ip net.IP) (netip.Addr, bool) {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func isBlockedAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() ||
		addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsInterfaceLocalMulticast() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// resolvePublicIPs 解析主机名并校验全部结果均为公网 IP（任一为内网即拒绝，防 DNS rebinding 混答）
func resolvePublicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip := net.ParseIP(host); ip != nil {
		addr, ok := netipxFromIP(ip)
		if !ok || isBlockedAddr(addr) {
			return nil, fmt.Errorf("不允许访问内网地址")
		}
		return []netip.Addr{addr}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("域名解析失败: %w", err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("域名无解析结果")
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		addr, ok := netipxFromIP(a.IP)
		if !ok || isBlockedAddr(addr) {
			return nil, fmt.Errorf("不允许访问内网地址")
		}
		out = append(out, addr)
	}
	return out, nil
}

// ssrfSafeDialContext 解析后校验 IP 再直连该 IP 拨号：
// 校验与拨号用同一批 IP，DNS rebinding 无法在两次解析间切换到内网。
// TLS 证书校验仍按原始域名进行（Transport 以 URL host 为 ServerName）。
func ssrfSafeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := resolvePublicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// remoteImageHTTPClient URL 抓取专用客户端：SSRF 安全拨号、超时、重定向校验
var remoteImageHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		DialContext:           ssrfSafeDialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          5,
		IdleConnTimeout:       30 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("重定向次数过多")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("不允许的协议: %s", req.URL.Scheme)
		}
		// 重定向目标同样校验（拨号层还会再校验并直连已校验 IP）
		_, err := resolvePublicIPs(req.Context(), req.URL.Hostname())
		return err
	},
}

// fetchRemoteImage 从 URL 下载图片数据。
// 仅允许 http/https 公网地址；读取大小限制在 maxSizeKB 内（硬上限 64MB）。
// 内容真实性由调用方 validateUploadContent 按魔数校验，不再只信 Content-Type。
func fetchRemoteImage(rawURL string, maxSizeKB uint) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", fmt.Errorf("无效的URL，仅支持 http/https")
	}
	dnsCtx, dnsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, dnsErr := resolvePublicIPs(dnsCtx, u.Hostname())
	dnsCancel()
	if dnsErr != nil {
		return nil, "", dnsErr
	}

	if maxSizeKB == 0 || maxSizeKB > model.MaxUploadFileSizeKB {
		maxSizeKB = model.MaxUploadFileSizeKB
	}
	maxBytes := int64(maxSizeKB) * 1024

	resp, err := remoteImageHTTPClient.Get(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("下载图片失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("下载图片失败，状态码: %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, "", fmt.Errorf("文件大小超过限制（%dKB）", maxSizeKB)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取图片数据失败")
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("文件大小超过限制（%dKB）", maxSizeKB)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// filenameFromRemoteURL 从 URL 提取文件名与扩展名，正确处理 query string
// （CDN 签名链接如 https://cdn/x.jpg?sign=...）；无扩展名时按内容嗅探补齐。
func filenameFromRemoteURL(rawURL, contentType string, data []byte) string {
	ext := ""
	base := "image"
	if u, err := url.Parse(rawURL); err == nil {
		p := u.Path
		if b := path.Base(p); b != "" && b != "." && b != "/" {
			if unesc, err := url.PathUnescape(b); err == nil {
				base = unesc
			} else {
				base = b
			}
		}
		ext = strings.ToLower(path.Ext(p))
	}
	if ext == "" || !utils.IsSupportedImageExt(ext) {
		// 按真实内容嗅探，其次 Content-Type
		switch utils.SniffImageFormat(data) {
		case "jpeg":
			ext = ".jpg"
		case "png", "gif", "bmp", "webp":
			ext = "." + utils.SniffImageFormat(data)
		default:
			switch strings.Split(contentType, ";")[0] {
			case "image/png":
				ext = ".png"
			case "image/gif":
				ext = ".gif"
			case "image/webp":
				ext = ".webp"
			case "image/bmp":
				ext = ".bmp"
			default:
				ext = ".jpg"
			}
		}
		base = strings.TrimSuffix(base, path.Ext(base)) + ext
	}
	// 文件名只保留最后一段，防路径穿越
	base = path.Base(strings.ReplaceAll(base, "\\", "/"))
	if base == "" || base == "." || base == "/" {
		base = "image" + ext
	}
	return base
}

// ---------- 配额 / 去重 ----------

// formatBytesShort 容量提示用的紧凑格式化
func formatBytesShort(n int64) string {
	if n < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.2fMB", float64(n)/(1024*1024))
	}
	return fmt.Sprintf("%.2fGB", float64(n)/(1024*1024*1024))
}

// checkUserCapacity 校验用户剩余存储空间是否容得下本次上传;Capacity 为 0 表示无限制。
// 调用方须持有 lockUploadCritical 的 user 锁，保证检查与建记录原子性（单进程内）。
func checkUserCapacity(c *gin.Context, user *model.User, incomingBytes int64) bool {
	if user.Capacity == 0 {
		return true
	}
	var used int64
	model.DB.Model(&model.Images{}).Where("user_id = ?", user.ID).Select("COALESCE(SUM(size), 0)").Scan(&used)
	if used+incomingBytes > int64(user.Capacity) {
		msg := fmt.Sprintf("存储空间不足（已用 %s / 上限 %s）",
			formatBytesShort(used), formatBytesShort(int64(user.Capacity)))
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": msg, "error": msg})
		return false
	}
	return true
}

// hashBytesMD5 计算字节数据的 MD5（URL 上传的内存数据去重用）
func hashBytesMD5(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// readUploadedFile 读取上传文件的全部字节（请求体已被 MaxBytesReader 限制）
func readUploadedFile(file *multipart.FileHeader) ([]byte, error) {
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()
	return io.ReadAll(src)
}

// writeUploadSuccess 统一的上传成功响应
func writeUploadSuccess(c *gin.Context, rec *model.Images, originName string, sizeMB float64, links map[string]string) {
	c.JSON(http.StatusOK, &UploadImageResponse{
		Status:  true,
		Message: "上传成功",
		Data: &ImageData{
			ID:         rec.ID,
			Pathname:   normalizePathnameForLinks(rec.Path),
			OriginName: originName,
			Size:       sizeMB,
			SizeBytes:  rec.Size,
			Mimetype:   rec.Mimetype,
			MD5:        rec.Md5,
			SHA1:       rec.SHA1,
			Links:      links,
		},
	})
}

// attemptDedupUpload 落盘前按内容 MD5 去重。
// 命中且当前用户有权使用原图所在策略（自己的图/管理员/已分配策略/默认策略）时
// 只建引用记录并返回 true；跨用户且无权时不去重、不泄露他人路径信息，
// 返回 false 让其上传自己的副本。响应中 origin_name 始终是上传者自己的文件名。
// 调用方须持有 lockUploadCritical 的 md5 锁。
func attemptDedupUpload(c *gin.Context, md5Str string, user *model.User, originName string, userConfig model.UserConfig) bool {
	if md5Str == "" {
		return false
	}
	existing, err := checkMD5Duplicate(model.DB, md5Str)
	if err != nil || existing == nil {
		return false
	}
	if existing.UserID != user.ID && user.IsAdmin != 1 {
		available, err := availableStrategyIDs(model.DB, user)
		if err != nil || !available[existing.StrategyID] {
			return false
		}
	}

	refID := existing.ID
	rec := &model.Images{
		UserID:      user.ID,
		GroupID:     model.EffectiveImageGroupID(model.DB),
		StrategyID:  existing.StrategyID,
		ImageKey:    existing.ImageKey,
		Path:        existing.Path,
		Name:        existing.Name,
		OriginName:  originName,
		Size:        existing.Size,
		Mimetype:    existing.Mimetype,
		Extension:   existing.Extension,
		Md5:         existing.Md5,
		SHA1:        existing.SHA1,
		Width:       existing.Width,
		Height:      existing.Height,
		Permissions: uint(userConfig.DefaultPermission),
		IsUnhealthy: 0,
		UploadIp:    c.ClientIP(),
		RefImageID:  &refID,
	}
	model.SetImagePermissionFromUserConfig(rec, userConfig)

	if err := model.CreateImage(model.DB, rec); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存图片记录失败", "error": "保存图片记录失败"})
		return true
	}
	enqueuePhotoProcessing(rec.ID) // 异步 EXIF/缩略图，不阻塞上传
	if err := model.IncrementUserImageCount(model.DB, user.ID); err != nil {
		// 计数失败不影响上传结果
	}

	utilsConfig, err := strategyUtilsConfigForStoredImage(c, model.DB, existing)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "获取存储策略失败", "error": "获取存储策略失败"})
		return true
	}
	pathname := normalizePathnameForLinks(existing.Path)
	links := utils.GenerateImageLinksWithConfig(pathname, originName, utilsConfig)
	if st, err := model.GetStrategyForStoredImage(model.DB, existing.StrategyID); err == nil {
		links = signPrivateLinks(links, pathname, originName, utilsConfig, strategyIsLocal(st), rec.Permissions, privateLinkTTL)
	}
	writeUploadSuccess(c, rec, originName, float64(existing.Size)/(1024*1024), links)
	return true
}

// defaultStrategyID 默认策略：strategy_key=1 的策略，否则第一个
func defaultStrategyID(all []model.Strategies) uint {
	for i := range all {
		if all[i].StrategyKey == "1" {
			return all[i].ID
		}
	}
	if len(all) > 0 {
		return all[0].ID
	}
	return 0
}

// availableStrategyIDs 用户可用策略集合：
// 管理员全部可用；普通用户仅已分配的策略；未分配任何策略时仅默认策略
// （不再默认可用全部，避免新注册用户用到管理员的云存储）。
func availableStrategyIDs(db *gorm.DB, user *model.User) (map[uint]bool, error) {
	all, err := model.GetAllStrategies(db)
	if err != nil {
		return nil, err
	}
	available := make(map[uint]bool)
	if user.IsAdmin == 1 {
		for i := range all {
			available[all[i].ID] = true
		}
		return available, nil
	}
	ids, err := model.GetStrategyIDsByUserID(db, user.ID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		if id := defaultStrategyID(all); id != 0 {
			available[id] = true
		}
		return available, nil
	}
	for _, id := range ids {
		available[id] = true
	}
	return available, nil
}

// resolveUploadStrategy 解析本次上传使用的存储策略。
// 请求显式指定 strategy_id 时必须可用，否则报错（不再静默回退）；
// 未指定时用用户偏好（若可用），否则第一个可用策略。
func resolveUploadStrategy(db *gorm.DB, user *model.User, userConfig model.UserConfig, strategyIDRaw string) (*model.Strategies, *model.StrategyConfigData, error) {
	all, err := model.GetAllStrategies(db)
	if err != nil {
		return nil, nil, err
	}
	if len(all) == 0 {
		return nil, nil, fmt.Errorf("未配置存储策略")
	}
	availableIDs, err := availableStrategyIDs(db, user)
	if err != nil {
		return nil, nil, err
	}
	if len(availableIDs) == 0 {
		return nil, nil, fmt.Errorf("没有可用的存储策略，请联系管理员分配")
	}
	byID := make(map[uint]*model.Strategies, len(all))
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	pick := func(id uint) (*model.Strategies, *model.StrategyConfigData, error) {
		st := byID[id]
		scd, err := model.GetStrategyConfigData(st)
		return st, scd, err
	}

	if strings.TrimSpace(strategyIDRaw) != "" {
		v, err := strconv.ParseUint(strings.TrimSpace(strategyIDRaw), 10, 32)
		if err != nil || v == 0 {
			return nil, nil, fmt.Errorf("strategy_id 不合法")
		}
		if !availableIDs[uint(v)] {
			return nil, nil, fmt.Errorf("无权使用该存储策略")
		}
		return pick(uint(v))
	}

	if sid := uint(userConfig.DefaultStrategy); sid > 0 && availableIDs[sid] {
		return pick(sid)
	}
	// 第一个可用策略（优先默认策略，保持单管理员自用行为不变）
	if id := defaultStrategyID(all); id != 0 && availableIDs[id] {
		return pick(id)
	}
	for i := range all {
		if availableIDs[all[i].ID] {
			return pick(all[i].ID)
		}
	}
	return nil, nil, fmt.Errorf("没有可用的存储策略，请联系管理员分配")
}

// checkMD5Duplicate 检查MD5是否已存在，返回已存在的原始图片记录
func checkMD5Duplicate(db *gorm.DB, md5 string) (*model.Images, error) {
	img, err := model.GetImageByMD5(db, md5)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return img, nil
}

func strategyUtilsConfigFromModel(c *gin.Context, strategy *model.Strategies) (*utils.StrategyConfig, error) {
	sc, err := model.GetStrategyConfig(strategy)
	if err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(sc.URL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(sc.Domain)
	}
	baseURL = rewriteLoopbackStrategyURL(c, baseURL, strategyIsLocal(strategy))
	return &utils.StrategyConfig{
		URL:      baseURL,
		Root:     sc.Root,
		Queries:  sc.Queries,
		AuthType: sc.AuthType,
	}, nil
}

func strategyUtilsConfigForStoredImage(c *gin.Context, db *gorm.DB, img *model.Images) (*utils.StrategyConfig, error) {
	st, err := model.GetStrategyForStoredImage(db, img.StrategyID)
	if err != nil {
		return nil, err
	}
	return strategyUtilsConfigFromModel(c, st)
}

// rewriteLoopbackStrategyURL 本地策略的访问地址若还是默认的
// http://127.0.0.1:8080/static（或 localhost/空），部署到公网域名/IP 后
// 生成的链接会全部裂图。此时按当前请求的 scheme+Host 动态拼，
// 管理员在后台填了真实域名则原样尊重。
// 取舍：Host 头可被伪造，但这里只影响返回给请求者本人的链接展示，
// 不参与鉴权/签名（签名只签路径），伪造只会让自己拿到错链接。
// Host 不合法时退回相对路径 /static，浏览器内仍可访问。
func rewriteLoopbackStrategyURL(c *gin.Context, rawURL string, isLocal bool) string {
	if !isLocal || c == nil || c.Request == nil {
		return rawURL
	}
	rawURL = strings.TrimSpace(rawURL)
	path := "/static"
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" {
			return rawURL
		}
		if !isLoopbackHost(u.Hostname()) {
			return rawURL
		}
		if u.Path != "" && u.Path != "/" {
			path = strings.TrimSuffix(u.Path, "/")
		}
	}
	host := strings.TrimSpace(c.Request.Host)
	if !isValidLinkHost(host) {
		return path
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + host + path
}

func isLoopbackHost(hostname string) bool {
	h := strings.ToLower(strings.TrimSpace(hostname))
	if h == "localhost" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// isValidLinkHost 只允许 hostname[:port] / [ipv6][:port] 形态，
// 拒绝含空格、斜杠、@、控制字符的 Host，防链接注入。
func isValidLinkHost(host string) bool {
	if host == "" || len(host) > 255 {
		return false
	}
	if strings.ContainsAny(host, " \t\r\n/@\\?#") {
		return false
	}
	u := &url.URL{Scheme: "http", Host: host}
	return u.Hostname() != ""
}

// privateLinkTTL 私有图签名链接有效期（列表/上传响应；分享接口按分享剩余时长另算）
const privateLinkTTL = 2 * time.Hour

// isLocalStorageType 本地存储判定：空值按历史默认（本地）处理
func isLocalStorageType(storageType string) bool {
	t := strings.ToLower(strings.TrimSpace(storageType))
	return t == "" || t == "local"
}

// strategyIsLocal 判断策略是否为本地存储（远程存储链接不拼本地签名）
func strategyIsLocal(strategy *model.Strategies) bool {
	if strategy == nil {
		return false
	}
	scd, err := model.GetStrategyConfigData(strategy)
	if err != nil {
		return strategy.StrategyKey == "1"
	}
	return isLocalStorageType(scd.StorageType)
}

// signPrivateLinks 私有图（Permissions=1）且本地存储时，给 links 全部字段
// 拼上签名查询参数（exp/sig），否则 <img> 无 Authorization 头会被静态接口拒绝。
// 公开图与远程存储原样返回。签名失败时返回原 links（不阻断列表/上传响应，
// 静态接口仍会按私有权限拒绝无签名访问，不会因此泄露）。
func signPrivateLinks(links map[string]string, pathname, originName string, utilsConfig *utils.StrategyConfig, isLocal bool, permissions uint, ttl time.Duration) map[string]string {
	if permissions != 1 || !isLocal || ttl <= 0 {
		return links
	}
	query, err := middleware.SignStaticPath(pathname, ttl)
	if err != nil {
		applog.Logger.Warn("sign private link failed", "pathname", pathname, "error", err)
		return links
	}
	vals, err := url.ParseQuery(query)
	if err != nil {
		return links
	}
	// 把 exp/sig 并入策略 queries 后重新生成，html/bbcode/markdown 等
	// 字段随 url 一起带签名，且转义逻辑与原生成一致
	cfg := &utils.StrategyConfig{}
	if utilsConfig != nil {
		*cfg = *utilsConfig
	}
	queries := make(map[string]string, len(cfg.Queries)+len(vals))
	for k, v := range cfg.Queries {
		queries[k] = v
	}
	for k, v := range vals {
		if len(v) > 0 {
			queries[k] = v[0]
		}
	}
	cfg.Queries = queries
	return utils.GenerateImageLinksWithConfig(pathname, originName, cfg)
}

// imageSearchKeyword 读取服务端搜索参数（前端同时传 keyword 与 search）
func imageSearchKeyword(c *gin.Context) string {
	kw := strings.TrimSpace(c.Query("keyword"))
	if kw == "" {
		kw = strings.TrimSpace(c.Query("search"))
	}
	if r := []rune(kw); len(r) > 200 {
		kw = string(r[:200])
	}
	return kw
}

func normalizePathnameForLinks(path string) string {
	pathname := path
	if len(pathname) > 7 && pathname[:7] == "static/" {
		pathname = pathname[7:]
	} else if len(pathname) > 8 && pathname[:8] == `static\` {
		pathname = pathname[8:]
	}
	return pathname
}

// readUserUploadPolicy 读取用户所属上传策略组的配置（优先用户策略组，否则默认策略组，否则全局策略）
func readUserUploadPolicy(c *gin.Context, user *model.User) (*model.GroupConfig, bool) {
	pg, err := model.GetUploadPolicyGroupOfUser(model.DB, user)
	if err == nil && pg != nil {
		return pg.ToGroupConfig(), true
	}
	defaultPg, err := model.GetDefaultUploadPolicyGroup(model.DB)
	if err == nil && defaultPg != nil {
		return defaultPg.ToGroupConfig(), true
	}
	pol, err := model.GetGlobalUploadPolicy(model.DB)
	if err == nil {
		return pol, true
	}
	c.JSON(500, gin.H{"status": false, "message": "未找到上传策略配置", "error": "未找到上传策略配置"})
	return nil, false
}

// enforceUploadRateLimit 按用户生效策略组的限流窗口（limit_per_*）
// 检查并记录一次上传；超限返回 429。窗口为 0 表示不限。
// 此前限流字段从未被上传路径调用，管理页改了不生效。
func enforceUploadRateLimit(c *gin.Context, user *model.User, policy *model.GroupConfig) bool {
	cfg := &utils.GroupConfig{
		LimitPerMinute: policy.LimitPerMinute,
		LimitPerHour:   policy.LimitPerHour,
		LimitPerDay:    policy.LimitPerDay,
		LimitPerWeek:   policy.LimitPerWeek,
		LimitPerMonth:  policy.LimitPerMonth,
	}
	if err := utils.CheckRateLimit(user.ID, cfg); err != nil {
		c.JSON(http.StatusTooManyRequests, gin.H{"status": false, "message": err.Error(), "error": err.Error()})
		return false
	}
	return true
}

// createImageRecordWithDedup 创建图片记录（含MD5去重逻辑，事务内检查+插入）。
// 返回 imageRecord, isDuplicate, error。isDuplicate 时调用方应删除刚落盘的副本文件。
// 注：md5 列不能加唯一索引（引用记录与原始记录共享 md5）；并发防重靠
// lockUploadCritical 的 md5 锁（单进程）+ 本事务，跨进程部署仍有小概率重复，
// 届时 isDuplicate 分支会清理副本文件、只留引用记录。
func createImageRecordWithDedup(imageRecord *model.Images) (*model.Images, bool, error) {
	db := model.DB
	isDup := false
	err := db.Transaction(func(tx *gorm.DB) error {
		existing, err := checkMD5Duplicate(tx, imageRecord.Md5)
		if err != nil {
			return fmt.Errorf("MD5去重检查失败: %w", err)
		}
		if existing != nil && existing.Path != imageRecord.Path {
			refID := existing.ID
			imageRecord.RefImageID = &refID
			imageRecord.Path = existing.Path
			imageRecord.Name = existing.Name
			imageRecord.Size = existing.Size
			imageRecord.Mimetype = existing.Mimetype
			imageRecord.Extension = existing.Extension
			imageRecord.Width = existing.Width
			imageRecord.Height = existing.Height
			imageRecord.StrategyID = existing.StrategyID
			isDup = true
		}
		if err := model.CreateImage(tx, imageRecord); err != nil {
			return fmt.Errorf("创建图片记录失败: %w", err)
		}
		return nil
	})
	if err == nil {
		enqueuePhotoProcessing(imageRecord.ID) // 异步 EXIF/缩略图，不阻塞上传
	}
	if err != nil {
		return nil, false, err
	}
	return imageRecord, isDup, nil
}

// cleanupOrphanFile DB 建记录失败/去重命中时删除刚落盘的物理文件，避免孤儿
func cleanupOrphanFile(strategy *model.Strategies, strategyConfigData *model.StrategyConfigData, storedPath string) {
	if storedPath == "" {
		return
	}
	storageConfig := convertStrategyToStorageConfig(strategyConfigData)
	if err := utils.DeleteImageFromStorage(storedPath, storageConfig); err != nil {
		applog.Logger.Warn("upload: cleanup orphan file failed", "path", storedPath, "error", err)
	}
}

// deleteImageAndMaybeFile 删除图片记录；若该物理路径再无其它记录引用，
// 同步删除物理文件。返回 fileDeleted 与删文件错误（记录已删时不回滚）。
func deleteImageAndMaybeFile(image *model.Images) (bool, error) {
	if err := model.DeleteImage(model.DB, image.ID); err != nil {
		return false, err
	}
	notifySemanticDelete([]uint{image.ID})
	notifyPhotoPluginsDelete([]uint{image.ID})
	remaining, err := model.CountImagesByPathAndStrategy(model.DB, image.StrategyID, image.Path)
	if err != nil {
		return false, fmt.Errorf("统计引用失败: %w", err)
	}
	if remaining > 0 {
		return false, nil // 仍有去重引用记录共享该文件
	}
	st, err := model.GetStrategyByID(model.DB, image.StrategyID)
	if err != nil {
		return false, fmt.Errorf("存储策略不存在，物理文件未删除: %w", err)
	}
	scd, err := model.GetStrategyConfigData(st)
	if err != nil {
		return false, err
	}
	storageConfig := convertStrategyToStorageConfig(scd)
	if err := utils.DeleteImageFromStorage(image.Path, storageConfig); err != nil {
		return false, err
	}
	return true, nil
}
