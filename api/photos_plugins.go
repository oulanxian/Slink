package api

// 五个 AI 插件（人脸聚类/自动标签/OCR/去水印/超分）的核心集成。
// 与语义搜索同一套路：插件可用时上传管线异步喂图、删除时通知清理，
// 不可用时静默降级；查询类接口返回 503 + <plugin>_unavailable 错误码，
// 前端据 capabilities 隐藏入口。标签与 NSFW 标记落核心库（image_tags /
// image_metadata），插件停了也能浏览标签、敏感图仍默认隐藏。
//
// 喂图取舍：人脸检测用最长边 1024px（400px 缩略图小脸易漏检）、
// 自动标签用 400px 缩略图（CLIP 类输入 224px 足够）、
// OCR 用最长边 2000px JPEG（文字清晰度优先，原图可达几十 MB 不整包搬运；
// 2000px 对截图/票据小字基本够用，超大原图降采样是体积与识别率的折中）。
// 去水印/超分是用户主动操作，喂原图、结果存为新图入库（不覆盖原图）。

import (
	"Slink/applog"
	"Slink/model"
	"Slink/utils"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/draw"
)

const (
	facePluginID        = "face-cluster"
	faceInsightPluginID = "face-cluster-insightface"
	autoTagPluginID     = "auto-tag"
	ocrPluginID         = "ocr"
	dewatermarkPluginID = "dewatermark"
	upscalePluginID     = "upscale"
)

// ---------- 通用可用性 / 转发 ----------

var (
	pluginAvailMu  sync.Mutex
	pluginAvailSet map[string]bool // "plugin/capability" -> 可用
	pluginAvailAt  time.Time
)

// pluginCapabilityAvailable 带 10 秒缓存的能力可用性（同 semantic 的理由）。
func pluginCapabilityAvailable(pluginID, capability string) bool {
	pluginAvailMu.Lock()
	defer pluginAvailMu.Unlock()
	if pluginAvailSet == nil || time.Since(pluginAvailAt) >= 10*time.Second {
		set := map[string]bool{}
		for _, cap := range PluginManager().Capabilities() {
			set[cap.PluginID+"/"+cap.Capability] = true
		}
		pluginAvailSet = set
		pluginAvailAt = time.Now()
	}
	return pluginAvailSet[pluginID+"/"+capability]
}

// activeFacePluginID 人脸插件二选一：默认版（YuNet+SFace，许可干净）与
// InsightFace 版（SCRFD+ArcFace，精度更高但权重非商业许可）任一可用即可。
// 两个都运行时优先 InsightFace 版——用户特意装它就是要用它的精度，
// 默认版此时只作它停掉后的兜底。返回 "" 表示都不可用。
func activeFacePluginID(capability string) string {
	if pluginCapabilityAvailable(faceInsightPluginID, capability) {
		return faceInsightPluginID
	}
	if pluginCapabilityAvailable(facePluginID, capability) {
		return facePluginID
	}
	return ""
}

type pluginCallError struct {
	status int
	body   string
}

func (e *pluginCallError) Error() string {
	return fmt.Sprintf("插件返回错误（%d）: %s", e.status, e.body)
}

// callPhotoPlugin 转发一次能力调用并返回原始 JSON。
func callPhotoPlugin(ctx context.Context, pluginID, capability string, payload any) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	res, err := PluginManager().Forward(ctx, pluginID, capability, body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, &pluginCallError{status: res.StatusCode, body: truncateStr(string(res.Body), 300)}
	}
	return json.RawMessage(res.Body), nil
}

var pluginDisplayNames = map[string]string{
	facePluginID: "人脸聚类", faceInsightPluginID: "人脸聚类（InsightFace 版）", autoTagPluginID: "自动标签", ocrPluginID: "OCR 文字识别",
	dewatermarkPluginID: "智能去水印", upscalePluginID: "AI 超分辨率",
}

func photoPluginUnavailable(c *gin.Context, pluginID string) {
	msg := pluginDisplayNames[pluginID] + "插件未安装或未运行"
	c.JSON(http.StatusServiceUnavailable, gin.H{
		"status": false, "code": strings.ReplaceAll(pluginID, "-", "_") + "_unavailable",
		"message": msg, "error": msg,
	})
}

// pluginHit 插件返回的图片命中（search_text/person_images 通用，字段宽容解析）。
type pluginHit struct {
	ImageID uint
	Score   float64
	Snippet string
}

// parsePluginHits 宽容解析插件结果：results/images/items 数组，
// 元素含 image_id 或 id，可带 score 与 text/snippet；也兼容 image_ids 纯数组。
func parsePluginHits(raw json.RawMessage) ([]pluginHit, int, error) {
	var resp struct {
		Results  []map[string]any `json:"results"`
		Images   []map[string]any `json:"images"`
		Items    []map[string]any `json:"items"`
		ImageIDs []uint           `json:"image_ids"`
		Total    *int             `json:"total"`
		Count    *int             `json:"count"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, 0, err
	}
	rows := resp.Results
	if len(rows) == 0 {
		rows = resp.Images
	}
	if len(rows) == 0 {
		rows = resp.Items
	}
	hits := make([]pluginHit, 0, len(rows)+len(resp.ImageIDs))
	for _, r := range rows {
		id := uintFromAny(r["image_id"])
		if id == 0 {
			id = uintFromAny(r["id"])
		}
		if id == 0 {
			continue
		}
		h := pluginHit{ImageID: id, Score: floatFromAny(r["score"])}
		if s, ok := r["snippet"].(string); ok {
			h.Snippet = s
		} else if s, ok := r["text"].(string); ok {
			h.Snippet = truncateRunes(s, 120)
		}
		hits = append(hits, h)
	}
	for _, id := range resp.ImageIDs {
		if id != 0 {
			hits = append(hits, pluginHit{ImageID: id})
		}
	}
	total := len(hits)
	if resp.Total != nil {
		total = *resp.Total
	} else if resp.Count != nil {
		total = *resp.Count
	}
	return hits, total, nil
}

func uintFromAny(v any) uint {
	switch t := v.(type) {
	case float64:
		if t > 0 {
			return uint(t)
		}
	case string:
		n, _ := strconv.ParseUint(strings.TrimSpace(t), 10, 32)
		return uint(n)
	}
	return 0
}

func floatFromAny(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f
	}
	return 0
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// hydratePluginHits 按插件顺序水合图片对象（权限/NSFW 过滤走 photoScope）。
func hydratePluginHits(c *gin.Context, hits []pluginHit) ([]gin.H, error) {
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
	kept := make([]pluginHit, 0, len(hits))
	for _, h := range hits {
		if r, ok := byID[h.ImageID]; ok {
			ordered = append(ordered, r)
			kept = append(kept, h)
		}
	}
	objects := buildPhotoObjects(c, ordered)
	for i := range objects {
		if kept[i].Score != 0 {
			objects[i]["score"] = kept[i].Score
		}
		if kept[i].Snippet != "" {
			objects[i]["snippet"] = kept[i].Snippet
		}
	}
	return objects, nil
}

// ownPhotoImage 取图并校验属主（管理员可操作全部），失败已写响应。
func ownPhotoImage(c *gin.Context, id uint) (*model.Images, bool) {
	img, err := model.GetImageByID(model.DB, id)
	uidVal, _ := c.Get("userID")
	uid, _ := uidVal.(uint)
	if err != nil || (img.UserID != uid && !isAdminRequest(c)) {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "图片不存在", "error": "图片不存在"})
		return nil, false
	}
	return img, true
}

func parsePhotoIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return 0, false
	}
	return uint(id), true
}

// ---------- 上传管线钩子 ----------

// resizedImageBase64 读原图降采样到最长边 maxDim 的 JPEG base64。
// maxDim<=400 时优先现成缩略图（与 embed 同路径）。
func resizedImageBase64(img *model.Images, maxDim int, quality int) (string, error) {
	if maxDim <= thumbWidth {
		return embedImageBase64(img)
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
	if b.Dx() > maxDim || b.Dy() > maxDim {
		scale := float64(maxDim) / float64(max(b.Dx(), b.Dy()))
		nw, nh := int(float64(b.Dx())*scale), int(float64(b.Dy())*scale)
		if nw < 1 {
			nw = 1
		}
		if nh < 1 {
			nh = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), decoded, b, draw.Src, nil)
		cur = dst
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, cur, &jpeg.Options{Quality: quality}); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// processPhotoPluginsIfAvailable 上传处理完成后喂各插件（在异步 worker 内，
// 不阻塞上传响应；每个插件独立失败静默，不影响其它插件与图床）。
func processPhotoPluginsIfAvailable(img *model.Images) {
	if pluginID := activeFacePluginID("detect"); pluginID != "" {
		feedFaceDetect(img, pluginID)
	}
	if pluginCapabilityAvailable(autoTagPluginID, "tag") {
		feedAutoTag(img)
	}
	if pluginCapabilityAvailable(ocrPluginID, "ocr") {
		feedOCR(img)
	}
}

func feedFaceDetect(img *model.Images, pluginID string) {
	b64, err := resizedImageBase64(img, 1024, 85)
	if err != nil {
		applog.Logger.Warn("face detect: read image failed", "image_id", img.ID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := callPhotoPlugin(ctx, pluginID, "detect", gin.H{
		"image_id": img.ID, "user_id": img.UserID, "image_base64": b64,
	}); err != nil {
		applog.Logger.Warn("face detect failed", "image_id", img.ID, "error", err)
	}
}

func feedAutoTag(img *model.Images) {
	b64, err := embedImageBase64(img)
	if err != nil {
		applog.Logger.Warn("auto-tag: read image failed", "image_id", img.ID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	raw, err := callPhotoPlugin(ctx, autoTagPluginID, "tag", gin.H{
		"image_id": img.ID, "user_id": img.UserID, "image_base64": b64,
	})
	if err != nil {
		applog.Logger.Warn("auto-tag failed", "image_id", img.ID, "error", err)
		return
	}
	applyAutoTagResult(img, raw)
}

// applyAutoTagResult 解析 tag 结果并落核心库：标签整批替换 + NSFW 标记。
// 宽容解析：tags:[{name|tag,score}]，nsfw 可为 bool/分数/{score,is_nsfw}，
// 或顶层 nsfw_score。阈值：插件给了 is_nsfw 以它为准，否则 score>=0.7 判定。
func applyAutoTagResult(img *model.Images, raw json.RawMessage) {
	var resp struct {
		Tags []struct {
			Name  string  `json:"name"`
			Tag   string  `json:"tag"`
			Score float64 `json:"score"`
		} `json:"tags"`
		NSFW      json.RawMessage `json:"nsfw"`
		NSFWScore *float64        `json:"nsfw_score"`
		IsNSFW    *bool           `json:"is_nsfw"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		applog.Logger.Warn("auto-tag: bad response", "image_id", img.ID, "error", err)
		return
	}
	tags := make([]model.TagScore, 0, len(resp.Tags))
	for _, t := range resp.Tags {
		name := t.Name
		if name == "" {
			name = t.Tag
		}
		tags = append(tags, model.TagScore{Tag: name, Score: t.Score})
	}
	if err := model.ReplaceImageTags(model.DB, img.ID, img.UserID, "auto-tag", tags); err != nil {
		applog.Logger.Warn("auto-tag: save tags failed", "image_id", img.ID, "error", err)
	}
	score, isNSFW, hasNSFW := parseNSFW(resp.NSFW, resp.NSFWScore, resp.IsNSFW)
	if !hasNSFW {
		return
	}
	// 元数据行可能还没建（插件先于 EXIF 处理完），建占位行再更新标记
	if _, err := model.GetImageMetadata(model.DB, img.ID); err != nil {
		meta := &model.ImageMetadata{ImageID: img.ID, UserID: img.UserID, Status: "pending"}
		applyTakenAtFallback(meta, img, nil)
		_ = model.UpsertImageMetadata(model.DB, meta)
	}
	if err := model.DB.Model(&model.ImageMetadata{}).Where("image_id = ?", img.ID).
		Updates(map[string]any{"is_nsfw": isNSFW, "nsfw_score": score}).Error; err != nil {
		applog.Logger.Warn("auto-tag: save nsfw failed", "image_id", img.ID, "error", err)
	}
}

func parseNSFW(raw json.RawMessage, scorePtr *float64, boolPtr *bool) (float64, bool, bool) {
	score, hasScore := 0.0, false
	if scorePtr != nil {
		score, hasScore = *scorePtr, true
	}
	if len(raw) > 0 {
		var asBool bool
		var asFloat float64
		var asObj struct {
			Score  *float64 `json:"score"`
			IsNSFW *bool    `json:"is_nsfw"`
		}
		switch {
		case json.Unmarshal(raw, &asBool) == nil:
			if boolPtr == nil {
				boolPtr = &asBool
			}
		case json.Unmarshal(raw, &asFloat) == nil:
			score, hasScore = asFloat, true
		case json.Unmarshal(raw, &asObj) == nil:
			if asObj.Score != nil {
				score, hasScore = *asObj.Score, true
			}
			if asObj.IsNSFW != nil && boolPtr == nil {
				boolPtr = asObj.IsNSFW
			}
		}
	}
	if boolPtr != nil {
		if !hasScore && *boolPtr {
			score = 1
		}
		return score, *boolPtr, true
	}
	if hasScore {
		return score, score >= 0.7, true
	}
	return 0, false, false
}

func feedOCR(img *model.Images) {
	b64, err := resizedImageBase64(img, 2000, 88)
	if err != nil {
		applog.Logger.Warn("ocr: read image failed", "image_id", img.ID, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := callPhotoPlugin(ctx, ocrPluginID, "ocr", gin.H{
		"image_id": img.ID, "user_id": img.UserID, "image_base64": b64,
	}); err != nil {
		applog.Logger.Warn("ocr failed", "image_id", img.ID, "error", err)
	}
}

// notifyPhotoPluginsDelete 删图后通知人脸/标签/OCR 插件清理，并删核心标签行。
func notifyPhotoPluginsDelete(imageIDs []uint) {
	if len(imageIDs) == 0 {
		return
	}
	if model.DB != nil {
		_ = model.DeleteImageTags(model.DB, imageIDs)
	}
	targets := []struct{ id, cap string }{
		{facePluginID, "delete"}, {faceInsightPluginID, "delete"}, {autoTagPluginID, "delete"}, {ocrPluginID, "delete"},
	}
	for _, t := range targets {
		if !pluginCapabilityAvailable(t.id, t.cap) {
			continue
		}
		go func(pluginID string, ids []uint) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := callPhotoPlugin(ctx, pluginID, "delete", gin.H{"image_ids": ids}); err != nil {
				applog.Logger.Warn("plugin delete notify failed", "plugin", pluginID, "image_ids", ids, "error", err)
			}
		}(t.id, imageIDs)
	}
}

// ---------- 人物 ----------

// personIDValue 路由参数转插件 person_id：纯数字传数字，否则原样字符串。
func personIDValue(s string) any {
	if n, err := strconv.ParseUint(s, 10, 64); err == nil {
		return n
	}
	return s
}

// GetPhotoPersons GET /api/photos/persons 人物列表（头像墙）
func GetPhotoPersons(c *gin.Context) {
	faceID := activeFacePluginID("persons")
	if faceID == "" {
		photoPluginUnavailable(c, facePluginID)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	raw, err := callPhotoPlugin(ctx, faceID, "persons", gin.H{
		"user_id": semanticUserID(c),
	})
	if err != nil {
		applog.Logger.Warn("face persons failed", "error", err)
		photoPluginUnavailable(c, facePluginID)
		return
	}
	var resp struct {
		Persons []map[string]any `json:"persons"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": "face_cluster_bad_response", "message": "人脸插件响应格式错误", "error": err.Error()})
		return
	}
	persons := make([]gin.H, 0, len(resp.Persons))
	coverHits := []pluginHit{}
	coverIdx := []int{}
	for _, p := range resp.Persons {
		id := p["id"]
		if id == nil {
			id = p["person_id"]
		}
		if id == nil {
			continue
		}
		name, _ := p["name"].(string)
		count := int(floatFromAny(p["count"]))
		if count == 0 {
			count = int(floatFromAny(p["image_count"]))
		}
		entry := gin.H{"id": fmt.Sprint(id), "name": name, "count": count}
		if coverURL, ok := p["cover_url"].(string); ok && coverURL != "" {
			entry["cover_url"] = coverURL
		} else {
			coverID := uintFromAny(p["cover_image_id"])
			if coverID == 0 {
				coverID = uintFromAny(p["sample_image_id"])
			}
			if coverID != 0 {
				entry["cover_image_id"] = coverID
				coverHits = append(coverHits, pluginHit{ImageID: coverID})
				coverIdx = append(coverIdx, len(persons))
			}
		}
		persons = append(persons, entry)
	}
	// 封面图 id -> 缩略图地址（权限过滤后拿不到的留空，前端占位）
	if len(coverHits) > 0 {
		if objects, herr := hydratePluginHits(c, coverHits); herr == nil {
			byID := map[uint]gin.H{}
			for _, o := range objects {
				if id, ok := o["id"].(uint); ok {
					byID[id] = o
				}
			}
			for i, hit := range coverHits {
				if o, ok := byID[hit.ImageID]; ok {
					persons[coverIdx[i]]["cover_url"] = o["thumbnail_url"]
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"persons": persons}})
}

// GetPersonImages GET /api/photos/persons/:id/images?page&limit
func GetPersonImages(c *gin.Context) {
	faceID := activeFacePluginID("person_images")
	if faceID == "" {
		photoPluginUnavailable(c, facePluginID)
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limit := parseSemanticLimit(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	raw, err := callPhotoPlugin(ctx, faceID, "person_images", gin.H{
		"person_id": personIDValue(c.Param("id")), "user_id": semanticUserID(c),
		"page": page, "limit": limit,
	})
	if err != nil {
		applog.Logger.Warn("face person_images failed", "error", err)
		photoPluginUnavailable(c, facePluginID)
		return
	}
	hits, total, err := parsePluginHits(raw)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": "face_cluster_bad_response", "message": "人脸插件响应格式错误", "error": err.Error()})
		return
	}
	objects, err := hydratePluginHits(c, hits)
	if err != nil {
		if err == errPhotoScopeHandled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"images": objects, "total": total, "page": page, "limit": limit,
	}})
}

// RenamePerson POST /api/photos/persons/:id/rename {name}
func RenamePerson(c *gin.Context) {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请输入人物名称", "error": "请输入人物名称"})
		return
	}
	faceID := activeFacePluginID("rename")
	if faceID == "" {
		photoPluginUnavailable(c, facePluginID)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	if _, err := callPhotoPlugin(ctx, faceID, "rename", gin.H{
		"person_id": personIDValue(c.Param("id")), "user_id": semanticUserID(c),
		"name": strings.TrimSpace(body.Name),
	}); err != nil {
		applog.Logger.Warn("face rename failed", "error", err)
		photoPluginUnavailable(c, facePluginID)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"id": c.Param("id"), "name": strings.TrimSpace(body.Name),
	}})
}

// MergePersons POST /api/photos/persons/merge {from_id,to_id}
func MergePersons(c *gin.Context) {
	var body struct {
		FromID json.RawMessage `json:"from_id"`
		ToID   json.RawMessage `json:"to_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.FromID) == 0 || len(body.ToID) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return
	}
	faceID := activeFacePluginID("merge")
	if faceID == "" {
		photoPluginUnavailable(c, facePluginID)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	if _, err := callPhotoPlugin(ctx, faceID, "merge", gin.H{
		"from_id": json.RawMessage(body.FromID), "to_id": json.RawMessage(body.ToID),
		"user_id": semanticUserID(c),
	}); err != nil {
		applog.Logger.Warn("face merge failed", "error", err)
		photoPluginUnavailable(c, facePluginID)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{}})
}

// ---------- 标签（核心库，不依赖插件在线） ----------

// GetPhotoTags GET /api/photos/tags 标签云 + 计数（按图数倒序）
func GetPhotoTags(c *gin.Context) {
	uidVal, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
		return
	}
	q := model.DB.Table("image_tags").
		Select("image_tags.tag AS tag, COUNT(DISTINCT image_tags.image_id) AS count").
		Joins("JOIN images ON images.id = image_tags.image_id").
		Joins("LEFT JOIN image_metadata ON image_metadata.image_id = images.id").
		Group("image_tags.tag").
		Order("count DESC, image_tags.tag ASC").
		Limit(200)
	if !isAdminRequest(c) {
		q = q.Where("images.user_id = ?", uidVal.(uint))
	}
	if c.Query("show_nsfw") != "1" {
		q = q.Where("COALESCE(image_metadata.is_nsfw, false) = ?", false)
	}
	var rows []struct {
		Tag   string
		Count int64
	}
	if err := q.Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询标签失败", "error": err.Error()})
		return
	}
	tags := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		tags = append(tags, gin.H{"tag": r.Tag, "count": r.Count})
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"tags": tags}})
}

// GetTagImages GET /api/photos/tags/:tag/images?page&limit
func GetTagImages(c *gin.Context) {
	tag := strings.TrimSpace(c.Param("tag"))
	if tag == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	limit := parseSemanticLimit(c)

	countQ, ok := photoScope(c)
	if !ok {
		return
	}
	var total int64
	if err := countQ.Joins("JOIN image_tags ON image_tags.image_id = images.id").
		Where("image_tags.tag = ?", tag).
		Distinct("images.id").Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	q, ok := photoScope(c)
	if !ok {
		return
	}
	var rows []photoRow
	if err := q.Joins("JOIN image_tags ON image_tags.image_id = images.id").
		Where("image_tags.tag = ?", tag).
		Order(takenExpr + " DESC, images.id DESC").
		Offset((page - 1) * limit).Limit(limit).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	// 同图同标签多来源会重复行，按 id 去重保序
	seen := map[uint]bool{}
	deduped := rows[:0]
	for _, r := range rows {
		if !seen[r.ID] {
			seen[r.ID] = true
			deduped = append(deduped, r)
		}
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"images": buildPhotoObjects(c, deduped), "total": total, "page": page, "limit": limit,
	}})
}

// ---------- OCR 文字搜索 ----------

// SearchPhotoText GET /api/photos/search_text?q=&limit=
func SearchPhotoText(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请输入搜索内容", "error": "请输入搜索内容"})
		return
	}
	if !pluginCapabilityAvailable(ocrPluginID, "search_text") {
		photoPluginUnavailable(c, ocrPluginID)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	raw, err := callPhotoPlugin(ctx, ocrPluginID, "search_text", gin.H{
		"query": q, "user_id": semanticUserID(c), "limit": parseSemanticLimit(c),
	})
	if err != nil {
		applog.Logger.Warn("ocr search_text failed", "error", err)
		photoPluginUnavailable(c, ocrPluginID)
		return
	}
	hits, _, err := parsePluginHits(raw)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": "ocr_bad_response", "message": "OCR 插件响应格式错误", "error": err.Error()})
		return
	}
	objects, err := hydratePluginHits(c, hits)
	if err != nil {
		if err == errPhotoScopeHandled {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"images": objects}})
}

// ---------- 去水印 / 超分（结果存新图） ----------

type inpaintRegion struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// InpaintPhoto POST /api/photos/:id/inpaint {regions:[{x,y,w,h} 归一化 0~1]}
func InpaintPhoto(c *gin.Context) {
	id, ok := parsePhotoIDParam(c)
	if !ok {
		return
	}
	var body struct {
		Regions []inpaintRegion `json:"regions"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.Regions) == 0 || len(body.Regions) > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "请框选要修复的区域", "error": "请框选要修复的区域"})
		return
	}
	for _, r := range body.Regions {
		if r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > 1.01 || r.Y+r.H > 1.01 {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "框选区域不合法", "error": "框选区域不合法"})
			return
		}
	}
	if !pluginCapabilityAvailable(dewatermarkPluginID, "inpaint") {
		photoPluginUnavailable(c, dewatermarkPluginID)
		return
	}
	img, ok := ownPhotoImage(c, id)
	if !ok {
		return
	}
	width, height := img.Width, img.Height
	if width <= 0 || height <= 0 {
		// 存量图片可能没有宽高记录，读原图头兜底（插件需要像素坐标）。
		data, err := readStoredImageBytes(img)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取原图失败", "error": err.Error()})
			return
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "无法读取原图尺寸", "error": "invalid image dimensions"})
			return
		}
		width, height = int64(cfg.Width), int64(cfg.Height)
	}
	runImageTransform(c, img, dewatermarkPluginID, "inpaint",
		gin.H{"regions": inpaintPixelRegions(body.Regions, width, height)}, "_inpaint", 10*time.Minute)
}

// inpaintPixelRegions 把前端的 0~1 归一化框选转换成去水印插件契约的
// 原图像素坐标 [[x,y,w,h],...]，并夹到图片范围内、保证宽高至少 1px。
func inpaintPixelRegions(regions []inpaintRegion, width, height int64) [][4]int {
	out := make([][4]int, 0, len(regions))
	for _, r := range regions {
		x := int(math.Round(r.X * float64(width)))
		y := int(math.Round(r.Y * float64(height)))
		w := int(math.Round(r.W * float64(width)))
		h := int(math.Round(r.H * float64(height)))
		if x < 0 {
			x = 0
		}
		if y < 0 {
			y = 0
		}
		if x >= int(width) {
			x = int(width) - 1
		}
		if y >= int(height) {
			y = int(height) - 1
		}
		if w < 1 {
			w = 1
		}
		if h < 1 {
			h = 1
		}
		if x+w > int(width) {
			w = int(width) - x
		}
		if y+h > int(height) {
			h = int(height) - y
		}
		out = append(out, [4]int{x, y, w, h})
	}
	return out
}

// UpscalePhoto POST /api/photos/:id/upscale {scale:2|4}
func UpscalePhoto(c *gin.Context) {
	id, ok := parsePhotoIDParam(c)
	if !ok {
		return
	}
	var body struct {
		Scale int `json:"scale"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || (body.Scale != 2 && body.Scale != 4) {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "放大倍数须为 2 或 4", "error": "放大倍数须为 2 或 4"})
		return
	}
	if !pluginCapabilityAvailable(upscalePluginID, "upscale") {
		photoPluginUnavailable(c, upscalePluginID)
		return
	}
	img, ok := ownPhotoImage(c, id)
	if !ok {
		return
	}
	runImageTransform(c, img, upscalePluginID, "upscale",
		gin.H{"scale": body.Scale}, fmt.Sprintf("_upscale%dx", body.Scale), 15*time.Minute)
}

// runImageTransform 喂原图给变换类插件，结果解码校验后存为新图入库。
func runImageTransform(c *gin.Context, img *model.Images, pluginID, capability string, extra gin.H, nameSuffix string, timeout time.Duration) {
	data, err := readStoredImageBytes(img)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取原图失败", "error": err.Error()})
		return
	}
	payload := gin.H{
		"image_id": img.ID, "user_id": img.UserID,
		"image_base64": base64.StdEncoding.EncodeToString(data),
	}
	for k, v := range extra {
		payload[k] = v
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
	defer cancel()
	raw, err := callPhotoPlugin(ctx, pluginID, capability, payload)
	if err != nil {
		applog.Logger.Warn("image transform failed", "plugin", pluginID, "image_id", img.ID, "error", err)
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "code": strings.ReplaceAll(pluginID, "-", "_") + "_failed",
			"message": pluginDisplayNames[pluginID] + "处理失败", "error": err.Error()})
		return
	}
	var resp struct {
		ImageBase64 string `json:"image_base64"`
		Image       string `json:"image"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "message": "插件响应格式错误", "error": err.Error()})
		return
	}
	b64 := resp.ImageBase64
	if b64 == "" {
		b64 = resp.Image
	}
	if i := strings.Index(b64, ","); strings.HasPrefix(b64, "data:") && i >= 0 {
		b64 = b64[i+1:]
	}
	out, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(out) == 0 {
		c.JSON(http.StatusBadGateway, gin.H{"status": false, "message": "插件返回的图片数据不合法", "error": "invalid image_base64"})
		return
	}
	rec, err := saveDerivedImage(c, img, out, nameSuffix)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存处理结果失败", "error": err.Error()})
		return
	}
	objects := buildPhotoObjects(c, []photoRow{{Images: *rec}})
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"image": objects[0]}})
}

// saveDerivedImage 把插件产出存为当前用户的新图（沿用原图策略，权限随原图）。
func saveDerivedImage(c *gin.Context, src *model.Images, data []byte, nameSuffix string) (*model.Images, error) {
	uidVal, _ := c.Get("userID")
	uid, _ := uidVal.(uint)
	user, err := model.GetUserByID(model.DB, uid)
	if err != nil {
		return nil, err
	}
	if !checkUserCapacity(c, user, int64(len(data))) {
		return nil, fmt.Errorf("存储空间不足")
	}
	policy, ok := readUserUploadPolicy(c, user)
	if !ok {
		return nil, fmt.Errorf("未找到上传策略配置")
	}
	userConfig, err := user.GetUserConfig()
	if err != nil {
		userConfig = model.GetDefaultUserConfig()
	}
	strategy, strategyConfigData, err := resolveUploadStrategy(model.DB, user, userConfig, strconv.Itoa(int(src.StrategyID)))
	if err != nil {
		// 原图策略当前用户不可用（如管理员处理他人图）时回退默认可用策略
		strategy, strategyConfigData, err = resolveUploadStrategy(model.DB, user, userConfig, "")
		if err != nil {
			return nil, err
		}
	}
	ext := ".png"
	if cfg, format, derr := image.DecodeConfig(bytes.NewReader(data)); derr == nil {
		_ = cfg
		switch format {
		case "jpeg":
			ext = ".jpg"
		case "png":
			ext = ".png"
		case "webp":
			ext = ".webp"
		case "gif":
			ext = ".gif"
		}
	} else {
		return nil, fmt.Errorf("处理结果不是有效图片")
	}
	base := strings.TrimSuffix(src.OriginName, filepath.Ext(src.OriginName))
	if base == "" {
		base = "image"
	}
	filename := base + nameSuffix + ext
	storageConfig := convertStrategyToStorageConfig(strategyConfigData)
	imageInfo, err := utils.SaveImageBytesWithStorage(data, filename, uid, policy.PathNamingRule, policy.FileNamingRule, storageConfig)
	if err != nil {
		return nil, err
	}
	rec := &model.Images{
		UserID: uid, GroupID: model.EffectiveImageGroupID(model.DB),
		StrategyID: strategy.ID, ImageKey: imageInfo.MD5, Path: imageInfo.Path,
		Name: filepath.Base(imageInfo.Path), OriginName: filename,
		Size: imageInfo.SizeBytes, Mimetype: imageInfo.Mimetype, Extension: imageInfo.Extension,
		Md5: imageInfo.MD5, SHA1: imageInfo.SHA1, Width: imageInfo.Width, Height: imageInfo.Height,
		Permissions: src.Permissions, UploadIp: c.ClientIP(),
	}
	savedPath := imageInfo.Path
	rec, isDup, err := createImageRecordWithDedup(rec)
	if err != nil {
		cleanupOrphanFile(strategy, strategyConfigData, savedPath)
		return nil, err
	}
	if isDup {
		cleanupOrphanFile(strategy, strategyConfigData, savedPath)
	}
	_ = model.IncrementUserImageCount(model.DB, uid)
	return rec, nil
}

// ---------- 管理员回填 ----------

var pluginBackfillCaps = map[string]struct {
	batchCap string
	maxDim   int
	quality  int
}{
	facePluginID:        {"detect_batch", 1024, 85},
	faceInsightPluginID: {"detect_batch", 1024, 85},
	autoTagPluginID:     {"tag_batch", thumbWidth, 82},
	ocrPluginID:         {"ocr_batch", 2000, 88},
}

// PluginBackfillPhotos POST /api/admin/photos/plugin-backfill?plugin=face-cluster|face-cluster-insightface|auto-tag|ocr
// plugin=face-cluster 时自动选当前可用的人脸插件（InsightFace 版优先）。
func PluginBackfillPhotos(c *gin.Context) {
	pluginID := strings.TrimSpace(c.Query("plugin"))
	if pluginID == facePluginID {
		if active := activeFacePluginID("detect_batch"); active != "" {
			pluginID = active
		}
	}
	spec, valid := pluginBackfillCaps[pluginID]
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "plugin 参数须为 face-cluster、face-cluster-insightface、auto-tag 或 ocr", "error": "plugin 参数不合法"})
		return
	}
	if !pluginCapabilityAvailable(pluginID, spec.batchCap) {
		photoPluginUnavailable(c, pluginID)
		return
	}
	var images []model.Images
	if err := model.DB.Select("id", "user_id", "md5", "path", "strategy_id").
		Order("id ASC").Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询图片失败", "error": err.Error()})
		return
	}
	go pluginBackfillRun(pluginID, spec, images)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"queued": len(images), "plugin": pluginID,
	}})
}

func pluginBackfillRun(pluginID string, spec struct {
	batchCap string
	maxDim   int
	quality  int
}, images []model.Images) {
	const batchSize = 16
	done, failed := 0, 0
	for start := 0; start < len(images); start += batchSize {
		end := min(start+batchSize, len(images))
		items := make([]gin.H, 0, end-start)
		batchImgs := make([]*model.Images, 0, end-start)
		for i := start; i < end; i++ {
			img := &images[i]
			b64, err := resizedImageBase64(img, spec.maxDim, spec.quality)
			if err != nil {
				failed++
				applog.Logger.Warn("plugin backfill: read image failed", "plugin", pluginID, "image_id", img.ID, "error", err)
				continue
			}
			items = append(items, gin.H{"image_id": img.ID, "user_id": img.UserID, "image_base64": b64})
			batchImgs = append(batchImgs, img)
		}
		if len(items) == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		raw, err := callPhotoPlugin(ctx, pluginID, spec.batchCap, gin.H{"items": items})
		cancel()
		if err != nil {
			failed += len(items)
			applog.Logger.Warn("plugin backfill batch failed", "plugin", pluginID, "from", start, "error", err)
			if !pluginCapabilityAvailable(pluginID, spec.batchCap) {
				break // 插件中途挂掉就停，避免整库空转
			}
			continue
		}
		done += len(items)
		// auto-tag 批量结果逐张落标签/NSFW（results 含 image_id 对应）
		if pluginID == autoTagPluginID {
			applyAutoTagBatchResults(batchImgs, raw)
		}
	}
	applog.Logger.Info("plugin backfill finished", "plugin", pluginID, "done", done, "failed", failed, "total", len(images))
}

func applyAutoTagBatchResults(imgs []*model.Images, raw json.RawMessage) {
	var resp struct {
		Results []json.RawMessage `json:"results"`
		Items   []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return
	}
	rows := resp.Results
	if len(rows) == 0 {
		rows = resp.Items
	}
	byID := map[uint]*model.Images{}
	for _, img := range imgs {
		byID[img.ID] = img
	}
	for _, row := range rows {
		var head struct {
			ImageID uint `json:"image_id"`
		}
		if json.Unmarshal(row, &head) != nil || head.ImageID == 0 {
			continue
		}
		if img, ok := byID[head.ImageID]; ok {
			applyAutoTagResult(img, row)
		}
	}
}
