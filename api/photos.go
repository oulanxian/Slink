package api

// 照片智能 API：时间线 / 回忆 / 智能相册 / 重复分组 / 回填。
// 数据来自 image_metadata（EXIF+规则），未处理的图用上传时间兜底进时间线。
// 权限口径与现有图片接口一致：普通用户只看自己的，管理员看全部。

import (
	"Slink/middleware"
	"Slink/model"
	"Slink/utils"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// photoRow images LEFT JOIN image_metadata 的扫描结构
type photoRow struct {
	model.Images
	MetaTakenAt       *time.Time `gorm:"column:meta_taken_at"`
	MetaWidth         int64      `gorm:"column:meta_width"`
	MetaHeight        int64      `gorm:"column:meta_height"`
	MetaThumbPath     string     `gorm:"column:meta_thumb_path"`
	MetaCameraModel   string     `gorm:"column:meta_camera_model"`
	MetaDominantColor string     `gorm:"column:meta_dominant_color"`
	MetaIsScreenshot  bool       `gorm:"column:meta_is_screenshot"`
	MetaIsSelfie      bool       `gorm:"column:meta_is_selfie"`
	MetaIsPanorama    bool       `gorm:"column:meta_is_panorama"`
	MetaIsFavorite    bool       `gorm:"column:meta_is_favorite"`
	MetaIsNSFW        bool       `gorm:"column:meta_is_nsfw"`
	MetaNSFWScore     float64    `gorm:"column:meta_nsfw_score"`
	MetaGPSLat        *float64   `gorm:"column:meta_gps_lat"`
	MetaGPSLng        *float64   `gorm:"column:meta_gps_lng"`
	MetaDHash         int64      `gorm:"column:meta_d_hash"`
}

func (r *photoRow) takenAt() time.Time {
	if r.MetaTakenAt != nil && !r.MetaTakenAt.IsZero() {
		return *r.MetaTakenAt
	}
	return r.CreatedAt
}

const photoSelect = `images.*,
	image_metadata.taken_at AS meta_taken_at,
	COALESCE(image_metadata.width,0) AS meta_width,
	COALESCE(image_metadata.height,0) AS meta_height,
	COALESCE(image_metadata.thumb_path,'') AS meta_thumb_path,
	COALESCE(image_metadata.camera_model,'') AS meta_camera_model,
	COALESCE(image_metadata.dominant_color,'') AS meta_dominant_color,
	COALESCE(image_metadata.is_screenshot,false) AS meta_is_screenshot,
	COALESCE(image_metadata.is_selfie,false) AS meta_is_selfie,
	COALESCE(image_metadata.is_panorama,false) AS meta_is_panorama,
	COALESCE(image_metadata.is_favorite,false) AS meta_is_favorite,
	COALESCE(image_metadata.is_nsfw,false) AS meta_is_nsfw,
	COALESCE(image_metadata.nsfw_score,0) AS meta_nsfw_score,
	image_metadata.gps_lat AS meta_gps_lat,
	image_metadata.gps_lng AS meta_gps_lng,
	COALESCE(image_metadata.d_hash,0) AS meta_d_hash`

// photoScope 基础查询：范围过滤 + 左连元数据
func photoScope(c *gin.Context) (*gorm.DB, bool) {
	uidVal, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
		return nil, false
	}
	q := model.DB.Table("images").
		Select(photoSelect).
		Joins("LEFT JOIN image_metadata ON image_metadata.image_id = images.id")
	if !isAdminRequest(c) {
		q = q.Where("images.user_id = ?", uidVal.(uint))
	}
	// 敏感图默认隐藏（auto-tag 判定），前端开关传 show_nsfw=1 才显示
	if c.Query("show_nsfw") != "1" {
		q = q.Where("COALESCE(image_metadata.is_nsfw, false) = ?", false)
	}
	return q, true
}

const takenExpr = "COALESCE(image_metadata.taken_at, images.created_at)"

// buildPhotoObjects 复用现有图片字段 + taken_at/width/height/thumbnail_url 等
func buildPhotoObjects(c *gin.Context, rows []photoRow) []gin.H {
	strategyMap := make(map[uint]*model.Strategies)
	if all, err := model.GetAllStrategies(model.DB); err == nil {
		for i := range all {
			strategyMap[all[i].ID] = &all[i]
		}
	}
	out := make([]gin.H, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		img := &r.Images
		pathname := normalizePathnameForLinks(img.Path)
		var links map[string]string
		strategyName := ""
		if st, ok := strategyMap[img.StrategyID]; ok {
			strategyName = st.Name
			if uc, err := strategyUtilsConfigFromModel(c, st); err == nil {
				links = utils.GenerateImageLinksWithConfig(pathname, img.OriginName, uc)
				links = signPrivateLinks(links, pathname, img.OriginName, uc, strategyIsLocal(st), img.Permissions, privateLinkTTL)
			}
		}
		if links == nil {
			links = map[string]string{"url": "/static/" + pathname}
		}
		width, height := r.MetaWidth, r.MetaHeight
		if width == 0 {
			width = img.Width
		}
		if height == 0 {
			height = img.Height
		}
		thumbURL := links["url"] // 未生成缩略图时回退原图
		if r.MetaThumbPath != "" {
			thumbURL = thumbnailURL(c, img)
		}
		out = append(out, gin.H{
			"id": img.ID, "pathname": pathname, "origin_name": img.OriginName,
			"size": float64(img.Size) / (1024 * 1024), "size_bytes": img.Size,
			"mimetype": img.Mimetype, "md5": img.Md5, "sha1": img.SHA1,
			"url": links["url"], "links": links, "strategy_id": img.StrategyID, "strategy_name": strategyName,
			"permission": img.Permissions, "created_at": img.CreatedAt,
			"taken_at": r.takenAt().Unix(), "width": width, "height": height,
			"thumbnail_url": thumbURL, "camera_model": r.MetaCameraModel,
			"dominant_color": r.MetaDominantColor,
			"is_screenshot":  r.MetaIsScreenshot, "is_selfie": r.MetaIsSelfie,
			"is_panorama": r.MetaIsPanorama, "is_favorite": r.MetaIsFavorite,
			"is_nsfw": r.MetaIsNSFW, "nsfw_score": r.MetaNSFWScore,
		})
	}
	return out
}

func thumbnailURL(c *gin.Context, img *model.Images) string {
	u := fmt.Sprintf("/api/photos/thumbnail/%d", img.ID)
	if img.Permissions == 1 {
		if q, err := middleware.SignStaticPath(fmt.Sprintf("thumb:%d", img.ID), privateLinkTTL); err == nil {
			u += "?" + q
		}
	}
	return u
}

// GetPhotoTimeline GET /api/photos/timeline?limit=100&before=<unix>
func GetPhotoTimeline(c *gin.Context) {
	q, ok := photoScope(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if beforeStr := c.Query("before"); beforeStr != "" {
		if before, err := strconv.ParseInt(beforeStr, 10, 64); err == nil && before > 0 {
			q = q.Where(takenExpr+" < ?", time.Unix(before, 0))
		}
	}
	var rows []photoRow
	if err := q.Order(takenExpr + " DESC, images.id DESC").Limit(limit + 1).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询时间线失败", "error": err.Error()})
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	objects := buildPhotoObjects(c, rows)
	groups := []gin.H{}
	var curDate string
	var curImages []gin.H
	flush := func() {
		if curDate != "" {
			groups = append(groups, gin.H{"date": curDate, "images": curImages})
		}
	}
	for i := range rows {
		date := rows[i].takenAt().Format("2006-01-02")
		if date != curDate {
			flush()
			curDate = date
			curImages = []gin.H{}
		}
		curImages = append(curImages, objects[i])
	}
	flush()
	var nextBefore int64
	if hasMore && len(rows) > 0 {
		nextBefore = rows[len(rows)-1].takenAt().Unix()
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"groups": groups, "has_more": hasMore, "next_before": nextBefore,
	}})
}

// loadScopedPhotos 载入范围内全部照片行（个人量级，设上限防爆）
func loadScopedPhotos(c *gin.Context, capN int) ([]photoRow, bool) {
	q, ok := photoScope(c)
	if !ok {
		return nil, false
	}
	var rows []photoRow
	if err := q.Order(takenExpr + " DESC, images.id DESC").Limit(capN).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询照片失败", "error": err.Error()})
		return nil, false
	}
	return rows, true
}

// GetPhotoMemories GET /api/photos/memories 那年今日 + 最近旅行事件
func GetPhotoMemories(c *gin.Context) {
	rows, ok := loadScopedPhotos(c, 20000)
	if !ok {
		return
	}
	now := time.Now()
	memories := []gin.H{}

	// 那年今日：历年同月同日（±1 天窗口容错时区）
	var onThisDay []photoRow
	years := map[int]bool{}
	for _, r := range rows {
		t := r.takenAt()
		if t.Year() >= now.Year() {
			continue
		}
		for _, off := range []int{-1, 0, 1} {
			d := now.AddDate(0, 0, off)
			if t.Month() == d.Month() && t.Day() == d.Day() {
				onThisDay = append(onThisDay, r)
				years[t.Year()] = true
				break
			}
		}
	}
	if len(onThisDay) > 0 {
		if len(onThisDay) > 30 {
			onThisDay = onThisDay[:30]
		}
		objs := buildPhotoObjects(c, onThisDay)
		yearList := make([]int, 0, len(years))
		for y := range years {
			yearList = append(yearList, y)
		}
		sort.Ints(yearList)
		memories = append(memories, gin.H{
			"key": "on-this-day", "title": "那年今日",
			"subtitle": fmt.Sprintf("%d 张 · %v 年", len(onThisDay), yearList),
			"count":    len(onThisDay), "cover_url": objs[0]["thumbnail_url"], "images": objs,
		})
	}

	// 旅行事件（简化时空聚类）：同日 >=4 张，且 GPS 扩散 >1km 或 >=8 张
	byDate := map[string][]photoRow{}
	var dates []string
	for _, r := range rows {
		d := r.takenAt().Format("2006-01-02")
		if _, seen := byDate[d]; !seen {
			dates = append(dates, d)
		}
		byDate[d] = append(byDate[d], r)
	}
	trips := 0
	for _, d := range dates { // rows 已按时间倒序，dates 即最近优先
		if trips >= 5 {
			break
		}
		day := byDate[d]
		if len(day) < 4 || d == now.Format("2006-01-02") {
			continue
		}
		if len(day) < 8 && gpsSpreadKm(day) <= 1 {
			continue
		}
		show := day
		if len(show) > 30 {
			show = show[:30]
		}
		objs := buildPhotoObjects(c, show)
		memories = append(memories, gin.H{
			"key": "trip:" + d, "title": d + " 的旅行",
			"subtitle": fmt.Sprintf("%d 张照片", len(day)),
			"count":    len(day), "cover_url": objs[0]["thumbnail_url"], "images": objs,
		})
		trips++
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"memories": memories}})
}

func gpsSpreadKm(rows []photoRow) float64 {
	var pts [][2]float64
	for _, r := range rows {
		if r.MetaGPSLat != nil && r.MetaGPSLng != nil {
			pts = append(pts, [2]float64{*r.MetaGPSLat, *r.MetaGPSLng})
		}
	}
	maxD := 0.0
	for i := 0; i < len(pts); i++ {
		for j := i + 1; j < len(pts); j++ {
			if d := haversineKm(pts[i], pts[j]); d > maxD {
				maxD = d
			}
		}
	}
	return maxD
}

func haversineKm(a, b [2]float64) float64 {
	const R = 6371.0
	lat1, lat2 := a[0]*math.Pi/180, b[0]*math.Pi/180
	dLat := (b[0] - a[0]) * math.Pi / 180
	dLng := (b[1] - a[1]) * math.Pi / 180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1)*math.Cos(lat2)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * R * math.Asin(math.Sqrt(h))
}

// smartAlbumDef 智能相册定义：key -> 名称 + 过滤谓词（Go 侧过滤，个人量级）
type smartAlbumDef struct {
	key, name string
	match     func(r *photoRow) bool
}

func smartAlbumDefs() []smartAlbumDef {
	weekAgo := time.Now().AddDate(0, 0, -30)
	return []smartAlbumDef{
		{"screenshots", "截图", func(r *photoRow) bool { return r.MetaIsScreenshot }},
		{"selfies", "自拍", func(r *photoRow) bool { return r.MetaIsSelfie }},
		{"panoramas", "全景", func(r *photoRow) bool { return r.MetaIsPanorama }},
		{"favorites", "收藏", func(r *photoRow) bool { return r.MetaIsFavorite }},
		{"recent", "最近上传", func(r *photoRow) bool { return r.CreatedAt.After(weekAgo) }},
	}
}

// matchSmartKey 解析 key（含 device:<model> / month:<yyyy-mm>）返回谓词
func matchSmartKey(key string) (func(r *photoRow) bool, bool) {
	for _, d := range smartAlbumDefs() {
		if d.key == key {
			return d.match, true
		}
	}
	if strings.HasPrefix(key, "device:") {
		modelName := strings.TrimPrefix(key, "device:")
		return func(r *photoRow) bool { return r.MetaCameraModel == modelName }, true
	}
	if strings.HasPrefix(key, "month:") {
		month := strings.TrimPrefix(key, "month:")
		return func(r *photoRow) bool { return r.takenAt().Format("2006-01") == month }, true
	}
	return nil, false
}

// GetSmartAlbums GET /api/photos/albums/smart
func GetSmartAlbums(c *gin.Context) {
	rows, ok := loadScopedPhotos(c, 20000)
	if !ok {
		return
	}
	albums := []gin.H{}
	addAlbum := func(key, name string, matched []photoRow) {
		if len(matched) == 0 {
			return
		}
		cover := buildPhotoObjects(c, matched[:1])[0]["thumbnail_url"]
		albums = append(albums, gin.H{"key": key, "name": name, "count": len(matched), "cover_url": cover})
	}
	for _, d := range smartAlbumDefs() {
		var matched []photoRow
		for i := range rows {
			if d.match(&rows[i]) {
				matched = append(matched, rows[i])
			}
		}
		addAlbum(d.key, d.name, matched)
	}
	// 设备相册
	devices := map[string][]photoRow{}
	months := map[string][]photoRow{}
	for i := range rows {
		if rows[i].MetaCameraModel != "" {
			devices[rows[i].MetaCameraModel] = append(devices[rows[i].MetaCameraModel], rows[i])
		}
		m := rows[i].takenAt().Format("2006-01")
		months[m] = append(months[m], rows[i])
	}
	devNames := make([]string, 0, len(devices))
	for n := range devices {
		devNames = append(devNames, n)
	}
	sort.Slice(devNames, func(i, j int) bool { return len(devices[devNames[i]]) > len(devices[devNames[j]]) })
	for _, n := range devNames {
		addAlbum("device:"+n, n, devices[n])
	}
	monthNames := make([]string, 0, len(months))
	for m := range months {
		monthNames = append(monthNames, m)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(monthNames)))
	for _, m := range monthNames {
		addAlbum("month:"+m, m, months[m])
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"albums": albums}})
}

// GetSmartAlbumImages GET /api/photos/albums/smart/:key/images?page&limit
func GetSmartAlbumImages(c *gin.Context) {
	key := c.Param("key")
	match, valid := matchSmartKey(key)
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "未知智能相册", "error": "未知智能相册"})
		return
	}
	rows, ok := loadScopedPhotos(c, 20000)
	if !ok {
		return
	}
	var matched []photoRow
	for i := range rows {
		if match(&rows[i]) {
			matched = append(matched, rows[i])
		}
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "60"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 500 {
		limit = 60
	}
	total := len(matched)
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"images": buildPhotoObjects(c, matched[start:end]),
		"total":  total, "page": page, "limit": limit,
	}})
}

// GetPhotoDuplicates GET /api/photos/duplicates dHash 汉明距离<=5 分组
func GetPhotoDuplicates(c *gin.Context) {
	rows, ok := loadScopedPhotos(c, 20000)
	if !ok {
		return
	}
	var hashed []photoRow
	for _, r := range rows {
		if r.MetaDHash != 0 {
			hashed = append(hashed, r)
		}
	}
	groupsIdx := groupSimilarHashes(hashed, 5)
	groups := []gin.H{}
	for _, idxs := range groupsIdx {
		members := make([]photoRow, 0, len(idxs))
		maxDist := 0
		for _, i := range idxs {
			members = append(members, hashed[i])
		}
		for i := 0; i < len(members); i++ {
			for j := i + 1; j < len(members); j++ {
				d := hammingDistance(uint64(members[i].MetaDHash), uint64(members[j].MetaDHash))
				if d > maxDist {
					maxDist = d
				}
			}
		}
		groups = append(groups, gin.H{
			"images": buildPhotoObjects(c, members), "max_distance": maxDist,
		})
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"groups": groups}})
}

// groupSimilarHashes 并查集分组；候选对用 6 段分桶（距离<=5 必有一段全等，鸽巢原理）
func groupSimilarHashes(rows []photoRow, threshold int) [][]int {
	n := len(rows)
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[ra] = rb
		}
	}
	segments := []struct{ shift, mask uint64 }{
		{0, 0x7FF}, {11, 0x7FF}, {22, 0x7FF}, {33, 0x7FF}, {44, 0x3FF}, {54, 0x3FF},
	}
	buckets := map[uint64][]int{}
	for i := range rows {
		h := uint64(rows[i].MetaDHash)
		for si, seg := range segments {
			key := uint64(si)<<56 | ((h >> seg.shift) & seg.mask)
			for _, j := range buckets[key] {
				if hammingDistance(h, uint64(rows[j].MetaDHash)) <= threshold {
					union(i, j)
				}
			}
			buckets[key] = append(buckets[key], i)
		}
	}
	byRoot := map[int][]int{}
	for i := 0; i < n; i++ {
		r := find(i)
		byRoot[r] = append(byRoot[r], i)
	}
	var out [][]int
	for _, members := range byRoot {
		if len(members) >= 2 {
			out = append(out, members)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// BackfillPhotos POST /api/admin/photos/backfill 存量回填（缺失/失败，?force=1 全部）
func BackfillPhotos(c *gin.Context) {
	q := model.DB.Table("images").
		Joins("LEFT JOIN image_metadata ON image_metadata.image_id = images.id")
	if c.Query("force") != "1" {
		q = q.Where("image_metadata.id IS NULL OR image_metadata.status = ?", "failed")
	}
	var ids []uint
	if err := q.Pluck("images.id", &ids).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "查询待回填图片失败", "error": err.Error()})
		return
	}
	// 后台喂队列（阻塞式，避免队列满丢弃）
	go func(list []uint) {
		for _, id := range list {
			enqueuePhotoProcessing(id)
			// 队列接近满时稍等，让 worker 消化
			for len(photoQueue) > 400 {
				time.Sleep(200 * time.Millisecond)
			}
		}
	}(ids)
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{"queued": len(ids)}})
}

// ServePhotoThumbnail GET /api/photos/thumbnail/:id
// 公开图直接给；私有图需签名 ?exp&sig 或属主/管理员登录态。
func ServePhotoThumbnail(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return
	}
	img, err := model.GetImageByID(model.DB, uint(id))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "图片不存在", "error": "图片不存在"})
		return
	}
	if img.Permissions == 1 {
		authorized := middleware.VerifyStaticSignature(fmt.Sprintf("thumb:%d", img.ID), c.Query("exp"), c.Query("sig"))
		if !authorized {
			if user := middleware.OptionalAuthUser(c); user != nil && (user.IsAdmin == 1 || user.ID == img.UserID) {
				authorized = true
			}
		}
		if !authorized {
			c.JSON(http.StatusForbidden, gin.H{"status": false, "message": "该图片为私有图片，需要授权访问", "error": "该图片为私有图片，需要授权访问"})
			return
		}
		c.Header("Cache-Control", "private, no-store")
	} else {
		c.Header("Cache-Control", "public, max-age=604800, immutable")
	}
	full := filepath.Join(thumbDir(), img.Md5+".jpg")
	if _, err := os.Stat(full); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "缩略图未生成", "error": "缩略图未生成"})
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox")
	c.File(full)
}

// TogglePhotoFavorite POST /api/photos/:id/favorite {favorite?:bool}
func TogglePhotoFavorite(c *gin.Context) {
	uidVal, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"status": false, "message": "用户未认证", "error": "用户未认证"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "参数错误", "error": "参数错误"})
		return
	}
	img, err := model.GetImageByID(model.DB, uint(id))
	if err != nil || (img.UserID != uidVal.(uint) && !isAdminRequest(c)) {
		c.JSON(http.StatusNotFound, gin.H{"status": false, "message": "图片不存在", "error": "图片不存在"})
		return
	}
	var body struct {
		Favorite *bool `json:"favorite"`
	}
	_ = c.ShouldBindJSON(&body)
	meta, merr := model.GetImageMetadata(model.DB, img.ID)
	if merr != nil {
		// 元数据还没处理出来，先建占位行并触发处理
		meta = &model.ImageMetadata{ImageID: img.ID, UserID: img.UserID, Status: "pending"}
		applyTakenAtFallback(meta, img, nil)
		if err := model.UpsertImageMetadata(model.DB, meta); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存收藏失败", "error": err.Error()})
			return
		}
		enqueuePhotoProcessing(img.ID)
	}
	target := !meta.IsFavorite
	if body.Favorite != nil {
		target = *body.Favorite
	}
	if err := model.DB.Model(&model.ImageMetadata{}).
		Where("image_id = ?", img.ID).Update("is_favorite", target).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存收藏失败", "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": true, "message": "success", "data": gin.H{
		"id": img.ID, "is_favorite": target,
	}})
}
