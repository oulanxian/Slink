package api

// 照片智能处理管线：EXIF 抽取 + 真缩略图 + dHash + 主色 + 规则分类。
// 零模型、纯 Go。上传成功后异步入队（限并发保护小内存机器），
// 失败只记 image_metadata.status=failed，不影响上传与图床功能。
// 缩略图统一存本地缓存目录（远程存储策略也一样）：取舍是列表页不回源
// 对象存储拉原图、生成逻辑单一；代价是本机磁盘每图多 ~20-60KB，
// 且多机部署时缩略图不共享（单机个人部署可接受）。

import (
	"Slink/applog"
	"Slink/model"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"math/bits"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "image/gif"
	_ "image/png"

	"github.com/dsoprea/go-exif/v3"
	exifcommon "github.com/dsoprea/go-exif/v3/common"
	"golang.org/x/image/draw"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// ---------- 异步队列 ----------

var (
	photoQueue     = make(chan uint, 512)
	photoQueueOnce sync.Once
	photoInflight  sync.Map // imageID -> struct{}，防重复入队
)

// enqueuePhotoProcessing 上传/回填后调用，非阻塞；队列满则丢弃（可回填补）。
func enqueuePhotoProcessing(imageID uint) {
	if imageID == 0 || model.DB == nil {
		return
	}
	photoQueueOnce.Do(func() {
		for i := 0; i < 2; i++ { // 并发 2：解码大图吃内存，1GB 机器够用
			go func() {
				for id := range photoQueue {
					photoInflight.Delete(id)
					func() {
						defer func() { _ = recover() }()
						if err := processPhotoMetadata(id); err != nil {
							applog.Logger.Warn("photo metadata process failed", "image_id", id, "error", err)
						}
					}()
				}
			}()
		}
	})
	if _, loaded := photoInflight.LoadOrStore(imageID, struct{}{}); loaded {
		return
	}
	select {
	case photoQueue <- imageID:
	default:
		photoInflight.Delete(imageID)
		applog.Logger.Warn("photo metadata queue full, dropped", "image_id", imageID)
	}
}

func thumbDir() string {
	if d := strings.TrimSpace(os.Getenv("SLINK_THUMB_DIR")); d != "" {
		return d
	}
	return filepath.Join("static", "thumbs")
}

// processPhotoMetadata 处理单张图：读字节 -> EXIF -> 解码算哈希/主色/缩略图 -> 入库。
func processPhotoMetadata(imageID uint) error {
	img, err := model.GetImageByID(model.DB, imageID)
	if err != nil {
		return err
	}
	meta := &model.ImageMetadata{
		ImageID: img.ID, UserID: img.UserID, Status: "done",
		Width: img.Width, Height: img.Height,
	}
	data, readErr := readStoredImageBytes(img)
	if readErr != nil {
		meta.Status = "failed"
		meta.Error = truncateStr(readErr.Error(), 240)
		applyTakenAtFallback(meta, img, nil)
		_ = model.UpsertImageMetadata(model.DB, meta)
		return readErr
	}

	extractExif(data, meta)
	applyTakenAtFallback(meta, img, data)

	// 解码像素：dHash/主色/缩略图。HEIC 等 Go 解不了的格式只留 EXIF。
	if decoded, _, derr := image.Decode(bytes.NewReader(data)); derr == nil {
		oriented := applyOrientation(decoded, meta.Orientation)
		b := oriented.Bounds()
		meta.Width, meta.Height = int64(b.Dx()), int64(b.Dy())
		meta.DHash = int64(computeDHash(oriented))
		meta.DominantColor = dominantColor(oriented)
		if tp, terr := writeThumbnail(oriented, img.Md5); terr == nil {
			meta.ThumbPath = tp
		} else {
			applog.Logger.Warn("thumbnail failed", "image_id", img.ID, "error", terr)
		}
	}
	classifyPhoto(meta, img)
	if err := model.UpsertImageMetadata(model.DB, meta); err != nil {
		return err
	}
	// 语义搜索插件可用时顺带建向量索引（缩略图已生成，喂图便宜）；不可用静默跳过
	embedPhotoIfAvailable(img)
	// 人脸/标签/OCR 插件可用时异步喂图（各自失败静默，不阻塞图床）
	processPhotoPluginsIfAvailable(img)
	return nil
}

// readStoredImageBytes 本地策略读盘；远程策略按策略访问 URL 拉取（公开图可达，
// 私有远程图可能拉不到，记 failed 等回填/改公开后重试）。
func readStoredImageBytes(img *model.Images) ([]byte, error) {
	st, err := model.GetStrategyForStoredImage(model.DB, img.StrategyID)
	if err != nil {
		return nil, fmt.Errorf("存储策略不存在: %w", err)
	}
	scd, err := model.GetStrategyConfigData(st)
	if err != nil {
		return nil, err
	}
	if isLocalStorageType(scd.StorageType) {
		base := localStorageDiskBasePath(scd)
		rel := strings.TrimPrefix(strings.ReplaceAll(img.Path, "\\", "/"), "static/")
		full := filepath.Join(base, filepath.FromSlash(rel))
		// 防路径逃逸
		baseAbs, _ := filepath.Abs(base)
		fullAbs, _ := filepath.Abs(full)
		if fullAbs != baseAbs && !strings.HasPrefix(fullAbs, baseAbs+string(filepath.Separator)) {
			return nil, fmt.Errorf("非法存储路径")
		}
		return os.ReadFile(fullAbs)
	}
	baseURL := strings.TrimSpace(scd.URL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(scd.Domain)
	}
	if baseURL == "" {
		return nil, fmt.Errorf("远程策略未配置访问域名，无法回读原图")
	}
	url := strings.TrimSuffix(baseURL, "/") + "/" + normalizePathnameForLinks(img.Path)
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("拉取远程原图失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取远程原图失败，状态码 %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---------- EXIF ----------

// extractExif 用 dsoprea/go-exif 抽取（JPEG/PNG eXIf/HEIC 容器均靠
// SearchAndExtractExif 扫描 EXIF 块）。无 EXIF 不是错误，字段留空走兜底。
func extractExif(data []byte, meta *model.ImageMetadata) {
	raw, err := exif.SearchAndExtractExif(data)
	if err != nil || len(raw) == 0 {
		return
	}
	im, err := exifcommon.NewIfdMappingWithStandard()
	if err != nil {
		return
	}
	_, index, err := exif.Collect(im, exif.NewTagIndex(), raw)
	if err != nil {
		return
	}
	var takenOriginal, takenDigitized, takenIFD0 string
	var offsetOriginal string
	for _, ifd := range index.Ifds {
		for _, entry := range ifd.Entries() {
			name := entry.TagName()
			switch name {
			case "Make", "Model", "LensModel", "Software",
				"DateTimeOriginal", "DateTimeDigitized", "DateTime",
				"OffsetTimeOriginal", "ExposureTime":
				v, verr := entry.Value()
				if verr != nil {
					continue
				}
				s, _ := v.(string)
				s = strings.TrimSpace(strings.Trim(s, "\x00"))
				switch name {
				case "Make":
					if meta.CameraMake == "" {
						meta.CameraMake = s
					}
				case "Model":
					if meta.CameraModel == "" {
						meta.CameraModel = s
					}
				case "LensModel":
					meta.LensModel = s
				case "Software":
					if meta.Software == "" {
						meta.Software = s
					}
				case "DateTimeOriginal":
					takenOriginal = s
				case "DateTimeDigitized":
					takenDigitized = s
				case "DateTime":
					if takenIFD0 == "" {
						takenIFD0 = s
					}
				case "OffsetTimeOriginal":
					offsetOriginal = s
				case "ExposureTime":
					meta.ExposureTime = s
				}
			case "ISOSpeedRatings", "PhotographicSensitivity", "Orientation":
				if n, ok := entryFirstInt(entry); ok {
					if name == "Orientation" {
						meta.Orientation = n
					} else if meta.ISO == 0 {
						meta.ISO = n
					}
				}
			case "FNumber", "FocalLength":
				if f, ok := entryFirstFloat(entry); ok {
					if name == "FNumber" {
						meta.FNumber = f
					} else {
						meta.FocalLength = f
					}
				}
			case "ExposureTimeRational":
				// 不存在此标签，占位防误改
			}
			// ExposureTime 实际是 RATIONAL，上面 string 分支取不到，这里补
			if name == "ExposureTime" && meta.ExposureTime == "" {
				if f, ok := entryFirstFloat(entry); ok && f > 0 {
					if f >= 1 {
						meta.ExposureTime = strconv.FormatFloat(f, 'f', -1, 64)
					} else {
						meta.ExposureTime = fmt.Sprintf("1/%d", int(math.Round(1/f)))
					}
				}
			}
		}
	}
	for _, cand := range []string{takenOriginal, takenDigitized, takenIFD0} {
		if t, ok := parseExifTime(cand, offsetOriginal); ok {
			meta.TakenAt = &t
			meta.TakenAtSrc = "exif"
			break
		}
	}
	if gpsIfd, ok := index.Lookup["IFD/GPSInfo"]; ok && gpsIfd != nil {
		if gi, gerr := gpsIfd.GpsInfo(); gerr == nil && gi != nil {
			lat, lng := gi.Latitude.Decimal(), gi.Longitude.Decimal()
			if !(lat == 0 && lng == 0) && math.Abs(lat) <= 90 && math.Abs(lng) <= 180 {
				meta.GPSLat, meta.GPSLng = &lat, &lng
			}
		}
	}
	// 纯数字 Make/Model 多为解析噪声，丢弃（借 PhotoPrism 经验）
	if isAllDigits(meta.CameraMake) {
		meta.CameraMake = ""
	}
	if isAllDigits(meta.CameraModel) {
		meta.CameraModel = ""
	}
}

func entryFirstInt(entry *exif.IfdTagEntry) (int, bool) {
	v, err := entry.Value()
	if err != nil {
		return 0, false
	}
	switch t := v.(type) {
	case []uint16:
		if len(t) > 0 {
			return int(t[0]), true
		}
	case []uint32:
		if len(t) > 0 {
			return int(t[0]), true
		}
	case []int32:
		if len(t) > 0 {
			return int(t[0]), true
		}
	case []byte:
		if len(t) > 0 {
			return int(t[0]), true
		}
	}
	return 0, false
}

func entryFirstFloat(entry *exif.IfdTagEntry) (float64, bool) {
	v, err := entry.Value()
	if err != nil {
		return 0, false
	}
	switch t := v.(type) {
	case []exifcommon.Rational:
		if len(t) > 0 && t[0].Denominator != 0 {
			return float64(t[0].Numerator) / float64(t[0].Denominator), true
		}
	case []exifcommon.SignedRational:
		if len(t) > 0 && t[0].Denominator != 0 {
			return float64(t[0].Numerator) / float64(t[0].Denominator), true
		}
	case []uint16:
		if len(t) > 0 {
			return float64(t[0]), true
		}
	case []uint32:
		if len(t) > 0 {
			return float64(t[0]), true
		}
	}
	return 0, false
}

// parseExifTime 解析 "2026:12:19 10:00:00"，带 OffsetTimeOriginal 用其时区，
// 否则按站点本地时区。
func parseExifTime(s, offset string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	loc := time.Local
	if offset != "" {
		if t, err := time.Parse("2006:01:02 15:04:05 -07:00", s+" "+strings.TrimSpace(offset)); err == nil {
			return t, true
		}
	}
	t, err := time.ParseInLocation("2006:01:02 15:04:05", s, loc)
	if err != nil || t.Year() < 1970 || t.Year() > 2100 {
		return time.Time{}, false
	}
	return t, true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// applyTakenAtFallback 无 EXIF 时间时：PNG 等用上传时间兜底（文件时间在
// 远程存储不可得，本地文件 mtime 接近上传时间，统一用记录创建时间）。
func applyTakenAtFallback(meta *model.ImageMetadata, img *model.Images, _ []byte) {
	if meta.TakenAt != nil {
		return
	}
	t := img.CreatedAt
	if t.IsZero() {
		t = time.Now()
	}
	meta.TakenAt = &t
	meta.TakenAtSrc = "upload"
}

// ---------- 方向校正 / 缩略图 / dHash / 主色 ----------

// applyOrientation 按 EXIF orientation 1-8 旋转/翻转（缩略图与哈希都用校正后图）。
func applyOrientation(src image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	swap := orientation >= 5
	dw, dh := w, h
	if swap {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.Set(dx, dy, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

const thumbWidth = 400

// writeThumbnail 生成 400px 宽 JPEG 缩略图，按 MD5 命名天然去重。
// 大图先两级降采样控制内存峰值。
func writeThumbnail(src image.Image, md5Str string) (string, error) {
	if md5Str == "" {
		return "", fmt.Errorf("md5 为空")
	}
	dir := thumbDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	rel := path.Join("thumbs", md5Str+".jpg")
	full := filepath.Join(dir, md5Str+".jpg")
	if _, err := os.Stat(full); err == nil {
		return rel, nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("图片尺寸异常")
	}
	cur := src
	// 两级降采样：先到 1600 再到 400，避免超大图单步缩放的中间内存
	for _, target := range []int{1600, thumbWidth} {
		cb := cur.Bounds()
		if cb.Dx() <= target {
			continue
		}
		nh := cb.Dy() * target / cb.Dx()
		if nh < 1 {
			nh = 1
		}
		dst := image.NewRGBA(image.Rect(0, 0, target, nh))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), cur, cb, draw.Src, nil)
		cur = dst
	}
	tmp := full + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	encErr := jpeg.Encode(f, cur, &jpeg.Options{Quality: 82})
	closeErr := f.Close()
	if encErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		if encErr != nil {
			return "", encErr
		}
		return "", closeErr
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return rel, nil
}

// computeDHash 64 位差异哈希：9x8 灰度，逐行比较相邻像素。
func computeDHash(src image.Image) uint64 {
	small := image.NewGray(image.Rect(0, 0, 9, 8))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), src, src.Bounds(), draw.Src, nil)
	var hash uint64
	bit := 0
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if small.GrayAt(x, y).Y > small.GrayAt(x+1, y).Y {
				hash |= 1 << uint(bit)
			}
			bit++
		}
	}
	return hash
}

func hammingDistance(a, b uint64) int { return bits.OnesCount64(a ^ b) }

// dominantColor 采样平均色（跳过近透明像素），返回 #rrggbb。
func dominantColor(src image.Image) string {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return ""
	}
	stepX := max(1, w/64)
	stepY := max(1, h/64)
	var rSum, gSum, bSum, n uint64
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, a := src.At(x, y).RGBA()
			if a < 0x8000 {
				continue
			}
			rSum += uint64(r >> 8)
			gSum += uint64(g >> 8)
			bSum += uint64(bl >> 8)
			n++
		}
	}
	if n == 0 {
		return ""
	}
	c := color.RGBA{uint8(rSum / n), uint8(gSum / n), uint8(bSum / n), 255}
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// ---------- 规则分类 ----------

// 常见屏幕分辨率（宽x高，含横竖两种朝向在判定处处理）
var screenResolutions = map[[2]int64]bool{
	{1170, 2532}: true, {1179, 2556}: true, {1206, 2622}: true, {1320, 2868}: true,
	{1284, 2778}: true, {1290, 2796}: true, {1125, 2436}: true, {828, 1792}: true,
	{750, 1334}: true, {1242, 2688}: true, {1080, 2400}: true, {1080, 2340}: true,
	{1440, 3120}: true, {1440, 3200}: true, {1080, 1920}: true, {1440, 2560}: true,
	{1920, 1080}: true, {2560, 1440}: true, {3840, 2160}: true, {2560, 1600}: true,
	{2880, 1800}: true, {1512, 982}: true, {3024, 1964}: true, {3456, 2234}: true,
	{1366, 768}: true, {1536, 864}: true, {1280, 800}: true, {1680, 1050}: true,
}

// screenshotScore 多信号评分：文件名/PNG/无相机/屏幕分辨率/无 GPS。
func screenshotScore(meta *model.ImageMetadata, img *model.Images) int {
	score := 0
	name := strings.ToLower(img.OriginName)
	for _, kw := range []string{"screenshot", "screen_shot", "screen shot", "截图", "截屏", "屏幕快照", "capture"} {
		if strings.Contains(name, kw) {
			score += 3
			break
		}
	}
	ext := strings.ToLower(strings.TrimPrefix(img.Extension, "."))
	if ext == "png" {
		score++
	}
	if meta.CameraMake == "" && meta.CameraModel == "" {
		score++
	}
	if screenResolutions[[2]int64{meta.Width, meta.Height}] ||
		screenResolutions[[2]int64{meta.Height, meta.Width}] {
		score += 2
	}
	if meta.GPSLat == nil {
		score++
	}
	return score
}

func classifyPhoto(meta *model.ImageMetadata, img *model.Images) {
	// 有相机 EXIF 的基本不是截图；无相机时评分>=4 判定
	meta.IsScreenshot = meta.CameraModel == "" && screenshotScore(meta, img) >= 4
	lens := strings.ToLower(meta.LensModel)
	meta.IsSelfie = strings.Contains(lens, "front") || strings.Contains(lens, "前置") ||
		strings.Contains(lens, "selfie")
	if meta.Height > 0 && float64(meta.Width)/float64(meta.Height) > 2.5 {
		meta.IsPanorama = true
	}
}
