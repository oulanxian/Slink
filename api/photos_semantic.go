package api

// 向量语义搜索核心集成：插件 semantic-search 可用时，上传管线把图片喂给
// 插件 embed 建索引，搜索/以图搜图转发插件再水合图片对象。
// 插件未装/未运行时全部静默降级（上传、删除不受影响），
// 搜索类接口返回明确错误码 semantic_search_unavailable 供前端隐藏入口。
//
// 喂图取舍：用 400px JPEG 缩略图而非原图。CLIP 类模型输入通常 224px，
// 400px 缩略图识别信息足够，体积只有几十 KB，base64 传输与插件解码都便宜，
// 也避免原图（可达几十 MB）在核心与插件间搬运。无缩略图时现场降采样生成，
// 仍失败才跳过（等回填重试）。

import (
	"Slink/applog"
	"Slink/model"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/draw"
)

const semanticPluginID = "semantic-search"

// 可用性缓存：Capabilities() 会对运行中插件做健康探测，上传管线逐图调用太重，
// 缓存 10 秒足够（插件启停后最多延迟 10 秒感知）。
var (
	semanticAvailMu    sync.Mutex
	semanticAvailValue bool
	semanticAvailAt    time.Time
)

func semanticSearchAvailable() bool {
	semanticAvailMu.Lock()
	defer semanticAvailMu.Unlock()
	if time.Since(semanticAvailAt) < 10*time.Second {
		return semanticAvailValue
	}
	avail := false
	for _, cap := range PluginManager().Capabilities() {
		if cap.PluginID == semanticPluginID && cap.Capability == "search" {
			avail = true
			break
		}
	}
	semanticAvailValue = avail
	semanticAvailAt = time.Now()
	return avail
}

// callSemantic 转发一次能力调用并解析 JSON 响应。插件侧错误原样上抛。
func callSemantic(ctx context.Context, capability string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	res, err := PluginManager().Forward(ctx, semanticPluginID, capability, body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, &semanticPluginError{status: res.StatusCode, body: truncateStr(string(res.Body), 300)}
	}
	return json.RawMessage(res.Body), nil
}

type semanticPluginError struct {
	status int
	body   string
}

func (e *semanticPluginError) Error() string {
	return "语义搜索插件返回错误（" + strconv.Itoa(e.status) + "）: " + e.body
}

// embedImageBase64 取喂给插件的图片字节（base64）：优先现成缩略图文件，
// 没有就读原图现场降采样到 400px JPEG。
func embedImageBase64(img *model.Images) (string, error) {
	thumb := filepath.Join(thumbDir(), img.Md5+".jpg")
	if data, err := os.ReadFile(thumb); err == nil && len(data) > 0 {
		return base64.StdEncoding.EncodeToString(data), nil
	}
	data, err := readStoredImageBytes(img)
	if err != nil {
		return "", err
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	b := decoded.Bounds()
	cur := decoded
	if b.Dx() > thumbWidth {
		nh := b.Dy() * thumbWidth / b.Dx()
		if nh < 1 {
			nh = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, thumbWidth, nh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), decoded, b, draw.Src, nil)
		cur = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, cur, &jpeg.Options{Quality: 82}); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// embedPhotoAsync 上传管线钩子：插件可用时喂 embed，不可用静默跳过。
// 在处理 worker 内同步调用（已是异步队列，不阻塞上传响应）。
func embedPhotoIfAvailable(img *model.Images) {
	if !semanticSearchAvailable() {
		return
	}
	b64, err := embedImageBase64(img)
	if err != nil {
		applog.Logger.Warn("semantic embed: read image failed", "image_id", img.ID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := callSemantic(ctx, "embed", gin.H{
		"image_id": img.ID, "user_id": img.UserID, "image_base64": b64,
	}); err != nil {
		applog.Logger.Warn("semantic embed failed", "image_id", img.ID, "error", err)
	}
}

// notifySemanticDelete 删除图片后通知插件删向量，不可用静默跳过。
func notifySemanticDelete(imageIDs []uint) {
	if len(imageIDs) == 0 || !semanticSearchAvailable() {
		return
	}
	go func(ids []uint) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := callSemantic(ctx, "delete", gin.H{"image_ids": ids}); err != nil {
			applog.Logger.Warn("semantic delete notify failed", "image_ids", ids, "error", err)
		}
	}(imageIDs)
}

func semanticUnavailable(c *gin.Context) {
	msg := "语义搜索插件未安装或未运行"
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status": false, "code": "semantic_search_unavailable",
		"message": msg, "error": msg,
	})
}

type semanticHit struct {
	ImageID uint    `json:"image_id"`
	Score   float64 `json:"score"`
}

// hydrateSemanticHits 按插件返回顺序水合图片对象并附 score；
// photoScope 已做权限过滤（普通用户只看自己的、管理员全部），
// 插件返回的他人图/已删图在此被滤掉。
func hydrateSemanticHits(c *gin.Context, hits []semanticHit) ([]gin.H, error) {
	if len(hits) == 0 {
		return []gin.H{}, nil
	}
	ids := make([]uint, 0, len(hits))
	for _, h := range hits {
		ids = append(ids, h.ImageID)
	}
	q, ok := photoScope(c)
	if !ok {
		return nil, errPhotoScopeHandled
	}
	var rows []photoRow
	if err := q.Where("images.id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	byID := make(map[uint]photoRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	ordered := make([]photoRow, 0, len(hits))
	scores := make([]float64, 0, len(hits))
	for _, h := range hits {
		if r, ok := byID[h.ImageID]; ok {
			ordered = append(ordered, r)
			scores = append(scores, h.Score)
		}
	}
	objects := buildPhotoObjects(c, ordered)
	for i := range objects {
		objects[i]["score"] = scores[i]
	}
	return objects, nil
}

var errPhotoScopeHandled = &semanticPluginError{status: 401, body: "photo scope handled"}

func parseSemanticLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "60"))
	if limit < 1 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}
	return limit
}

// semanticUserID 普通用户传自己 id 做插件侧隔离；管理员传 0 表示全部。
func semanticUserID(c *gin.Context) uint {
	if isAdminRequest(c) {
		return 0
	}
	if v, ok := c.Get("userID"); ok {
		if uid, ok := v.(uint); ok {
			return uid
		}
	}
	return 0
}

func runSemanticQuery(c *gin.Context, capability string, payload gin.H) {
	if !semanticSearchAvailable() {
		semanticUnavailable(c)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	raw, err := callSemantic(ctx, capability, payload)
	if err != nil {
		// 调用瞬间插件挂掉也归 unavailable，前端统一隐藏/提示，不抛 500
		applog.Logger.Warn("semantic query failed", "capability", capability, "error", err)
		semanticUnavailable(c)
		return
	}
	var resp struct {
		Results []semanticHit `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": "semantic_search_bad_response", "message": "语义搜索插件响应格式错误", "error": err.Error()})
		return
	}
	objects, err := hydrateSemanticHits(c, resp.Results)
	if err != nil {
		if err == errPhotoScopeHandled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"images": objects}})
}

// SearchPhotos GET /api/photos/search?q=&limit= 文本语义搜索
func SearchPhotos(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请输入搜索内容", "error": "请输入搜索内容"})
		return
	}
	runSemanticQuery(c, "search", gin.H{
		"query": q, "user_id": semanticUserID(c), "limit": parseSemanticLimit(c),
	})
}

// SimilarPhotos GET /api/photos/:id/similar 以图搜图
func SimilarPhotos(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return
	}
	if !semanticSearchAvailable() {
		semanticUnavailable(c)
		return
	}
	img, err := model.GetImageByID(model.DB, uint(id))
	uidVal, _ := c.Get("userID")
	if err != nil || (img.UserID != uidVal.(uint) && !isAdminRequest(c)) {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "图片不存在", "error": "图片不存在"})
		return
	}
	// 插件可能把自己也返回，limit 多要一张，水合后滤掉自身再截断
	limit := parseSemanticLimit(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	raw, err := callSemantic(ctx, "similar", gin.H{
		"image_id": img.ID, "user_id": semanticUserID(c), "limit": limit + 1,
	})
	if err != nil {
		applog.Logger.Warn("semantic similar failed", "image_id", img.ID, "error", err)
		semanticUnavailable(c)
		return
	}
	var resp struct {
		Results []semanticHit `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": "semantic_search_bad_response", "message": "语义搜索插件响应格式错误", "error": err.Error()})
		return
	}
	hits := resp.Results[:0]
	for _, h := range resp.Results {
		if h.ImageID != img.ID {
			hits = append(hits, h)
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	objects, err := hydrateSemanticHits(c, hits)
	if err != nil {
		if err == errPhotoScopeHandled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"images": objects}})
}

// EmbedBackfillPhotos POST /api/admin/photos/embed-backfill
// 存量图片批量建语义索引，后台分批喂 embed_batch，立即返回 queued。
func EmbedBackfillPhotos(c *gin.Context) {
	if !semanticSearchAvailable() {
		semanticUnavailable(c)
		return
	}
	var images []model.Images
	if err := model.DB.Select("id", "user_id", "md5", "path", "strategy_id").
		Order("id ASC").Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询图片失败", "error": err.Error()})
		return
	}
	go embedBackfillRun(images)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"queued": len(images)}})
}

func embedBackfillRun(images []model.Images) {
	const batchSize = 16
	done, failed := 0, 0
	for start := 0; start < len(images); start += batchSize {
		end := start + batchSize
		if end > len(images) {
			end = len(images)
		}
		items := make([]gin.H, 0, end-start)
		for i := start; i < end; i++ {
			img := &images[i]
			b64, err := embedImageBase64(img)
			if err != nil {
				failed++
				applog.Logger.Warn("semantic backfill: read image failed", "image_id", img.ID, "error", err)
				continue
			}
			items = append(items, gin.H{
				"image_id": img.ID, "user_id": img.UserID, "image_base64": b64,
			})
		}
		if len(items) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		_, err := callSemantic(ctx, "embed_batch", gin.H{"items": items})
		cancel()
		if err != nil {
			failed += len(items)
			applog.Logger.Warn("semantic backfill batch failed", "from", start, "error", err)
			// 插件中途挂掉就停，避免整库空转刷日志
			if !semanticSearchAvailable() {
				break
			}
			continue
		}
		done += len(items)
	}
	applog.Logger.Info("semantic backfill finished", "done", done, "failed", failed, "total", len(images))
}
