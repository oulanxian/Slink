package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"Slink/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// ---- 构造带 EXIF 的 JPEG 样本（小端 TIFF，IFD0+Exif+GPS）----

type tiffEntry struct {
	tag   uint16
	typ   uint16 // 2=ASCII 3=SHORT 4=LONG 5=RATIONAL
	count uint32
	data  []byte // 原始值字节（小端）
}

func asciiEntry(tag uint16, s string) tiffEntry {
	b := append([]byte(s), 0)
	return tiffEntry{tag, 2, uint32(len(b)), b}
}
func shortEntry(tag uint16, v uint16) tiffEntry {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return tiffEntry{tag, 3, 1, b}
}
func longEntry(tag uint16, v uint32) tiffEntry {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return tiffEntry{tag, 4, 1, b}
}
func rationalEntry(tag uint16, pairs ...[2]uint32) tiffEntry {
	b := make([]byte, 0, len(pairs)*8)
	for _, p := range pairs {
		var buf [8]byte
		binary.LittleEndian.PutUint32(buf[0:4], p[0])
		binary.LittleEndian.PutUint32(buf[4:8], p[1])
		b = append(b, buf[:]...)
	}
	return tiffEntry{tag, 5, uint32(len(pairs)), b}
}

// buildIFD 序列化一个 IFD，base 为该 IFD 在 TIFF 中的偏移；
// 外部值（>4字节）紧随 IFD 之后存放。返回字节与总长度。
func buildIFD(entries []tiffEntry, base int) []byte {
	// 按 tag 排序（EXIF 规范要求）
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			if entries[j].tag < entries[i].tag {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}
	ifdLen := 2 + len(entries)*12 + 4
	extOffset := base + ifdLen
	out := new(bytes.Buffer)
	_ = binary.Write(out, binary.LittleEndian, uint16(len(entries)))
	var ext bytes.Buffer
	for _, e := range entries {
		_ = binary.Write(out, binary.LittleEndian, e.tag)
		_ = binary.Write(out, binary.LittleEndian, e.typ)
		_ = binary.Write(out, binary.LittleEndian, e.count)
		if len(e.data) <= 4 {
			padded := make([]byte, 4)
			copy(padded, e.data)
			out.Write(padded)
		} else {
			_ = binary.Write(out, binary.LittleEndian, uint32(extOffset+ext.Len()))
			ext.Write(e.data)
			if ext.Len()%2 == 1 {
				ext.WriteByte(0)
			}
		}
	}
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // next IFD
	out.Write(ext.Bytes())
	return out.Bytes()
}

func makeExifJPEG(t *testing.T) []byte {
	t.Helper()
	// 先算各 IFD 偏移：header 8 字节，IFD0 紧随
	// IFD0 条目数固定 7（Make/Model/Orientation/Software/DateTime/ExifPtr/GPSPtr）
	// 用占位先构建一遍量长度（指针值不影响长度）
	exifEntries := []tiffEntry{
		asciiEntry(0x9003, "2025:10:01 08:30:00"), // DateTimeOriginal
		shortEntry(0x8827, 400),                   // ISO
		rationalEntry(0x829A, [2]uint32{1, 640}),  // ExposureTime
		rationalEntry(0x829D, [2]uint32{18, 10}),  // FNumber 1.8
		rationalEntry(0x920A, [2]uint32{24, 1}),   // FocalLength 24mm
		asciiEntry(0xA434, "iPhone 16 Pro front camera 2.69mm f/1.9"), // LensModel
	}
	gpsEntries := []tiffEntry{
		{0x0000, 1, 4, []byte{2, 3, 0, 0}}, // GPSVersionID BYTE
		asciiEntry(0x0001, "N"),
		rationalEntry(0x0002, [2]uint32{30, 1}, [2]uint32{15, 1}, [2]uint32{0, 1}), // 30.25
		asciiEntry(0x0003, "E"),
		rationalEntry(0x0004, [2]uint32{120, 1}, [2]uint32{9, 1}, [2]uint32{0, 1}), // 120.15
	}
	ifd0Placeholder := []tiffEntry{
		asciiEntry(0x010F, "Apple"), asciiEntry(0x0110, "iPhone 16 Pro"),
		shortEntry(0x0112, 6), asciiEntry(0x0131, "18.0"),
		asciiEntry(0x0132, "2025:10:01 08:30:00"),
		longEntry(0x8769, 0), longEntry(0x8825, 0),
	}
	ifd0Len := len(buildIFD(append([]tiffEntry{}, ifd0Placeholder...), 8))
	exifOffset := 8 + ifd0Len
	exifLen := len(buildIFD(append([]tiffEntry{}, exifEntries...), exifOffset))
	gpsOffset := exifOffset + exifLen

	ifd0 := []tiffEntry{
		asciiEntry(0x010F, "Apple"), asciiEntry(0x0110, "iPhone 16 Pro"),
		shortEntry(0x0112, 6), asciiEntry(0x0131, "18.0"),
		asciiEntry(0x0132, "2025:10:01 08:30:00"),
		longEntry(0x8769, uint32(exifOffset)), longEntry(0x8825, uint32(gpsOffset)),
	}
	tiff := new(bytes.Buffer)
	tiff.WriteString("II")
	_ = binary.Write(tiff, binary.LittleEndian, uint16(42))
	_ = binary.Write(tiff, binary.LittleEndian, uint32(8))
	tiff.Write(buildIFD(ifd0, 8))
	tiff.Write(buildIFD(exifEntries, exifOffset))
	tiff.Write(buildIFD(gpsEntries, gpsOffset))

	// 底图 JPEG，插入 APP1 Exif 段
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 5), 128, 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatal(err)
	}
	raw := jpg.Bytes()
	app1 := new(bytes.Buffer)
	app1.Write([]byte{0xFF, 0xE1})
	segLen := 2 + 6 + tiff.Len()
	_ = binary.Write(app1, binary.BigEndian, uint16(segLen))
	app1.WriteString("Exif\x00\x00")
	app1.Write(tiff.Bytes())
	out := append([]byte{}, raw[:2]...)
	out = append(out, app1.Bytes()...)
	out = append(out, raw[2:]...)
	return out
}

func TestExtractExif(t *testing.T) {
	meta := &model.ImageMetadata{}
	extractExif(makeExifJPEG(t), meta)
	if meta.CameraMake != "Apple" || meta.CameraModel != "iPhone 16 Pro" {
		t.Fatalf("camera = %q/%q", meta.CameraMake, meta.CameraModel)
	}
	if meta.Orientation != 6 || meta.ISO != 400 {
		t.Fatalf("orientation/iso = %d/%d", meta.Orientation, meta.ISO)
	}
	if meta.FNumber < 1.79 || meta.FNumber > 1.81 || meta.FocalLength != 24 {
		t.Fatalf("fnumber/focal = %v/%v", meta.FNumber, meta.FocalLength)
	}
	if meta.ExposureTime != "1/640" {
		t.Fatalf("exposure = %q", meta.ExposureTime)
	}
	if meta.TakenAt == nil || meta.TakenAt.Format("2006-01-02 15:04") != "2025-10-01 08:30" {
		t.Fatalf("taken_at = %v", meta.TakenAt)
	}
	if meta.GPSLat == nil || *meta.GPSLat < 30.24 || *meta.GPSLat > 30.26 {
		t.Fatalf("gps lat = %v", meta.GPSLat)
	}
	if meta.GPSLng == nil || *meta.GPSLng < 120.14 || *meta.GPSLng > 120.16 {
		t.Fatalf("gps lng = %v", meta.GPSLng)
	}
	// 前置镜头 -> 自拍
	img := &model.Images{OriginName: "IMG_0001.jpg", Extension: "jpg"}
	meta.Width, meta.Height = 48, 64
	classifyPhoto(meta, img)
	if !meta.IsSelfie {
		t.Fatal("front camera should classify as selfie")
	}
	if meta.IsScreenshot {
		t.Fatal("camera photo must not be screenshot")
	}
}

func TestDHashSimilar(t *testing.T) {
	mk := func(shift int) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 90, 80))
		for y := 0; y < 80; y++ {
			for x := 0; x < 90; x++ {
				v := uint8((x + shift) * 255 / 90)
				img.Set(x, y, color.RGBA{v, v, v, 255})
			}
		}
		return img
	}
	h1 := computeDHash(mk(0))
	h2 := computeDHash(mk(2)) // 轻微变化
	if d := hammingDistance(h1, h2); d > 5 {
		t.Fatalf("similar images distance = %d, want <=5", d)
	}
	// 反向渐变应距离很大
	inv := image.NewRGBA(image.Rect(0, 0, 90, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 90; x++ {
			v := uint8(255 - x*255/90)
			inv.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	if d := hammingDistance(h1, computeDHash(inv)); d < 32 {
		t.Fatalf("inverse gradient distance = %d, want large", d)
	}
}

func TestScreenshotRule(t *testing.T) {
	meta := &model.ImageMetadata{Width: 1179, Height: 2556}
	img := &model.Images{OriginName: "Screenshot_20251219.png", Extension: "png"}
	classifyPhoto(meta, img)
	if !meta.IsScreenshot {
		t.Fatalf("screenshot not detected, score=%d", screenshotScore(meta, img))
	}
	// 普通 PNG 照片（非常规尺寸、无截图文件名）不应误判
	meta2 := &model.ImageMetadata{Width: 800, Height: 600}
	img2 := &model.Images{OriginName: "photo.png", Extension: "png"}
	classifyPhoto(meta2, img2)
	if meta2.IsScreenshot {
		t.Fatalf("plain png misclassified, score=%d", screenshotScore(meta2, img2))
	}
	// 全景
	meta3 := &model.ImageMetadata{Width: 6000, Height: 2000, CameraModel: "iPhone"}
	classifyPhoto(meta3, &model.Images{OriginName: "pano.jpg", Extension: "jpg"})
	if !meta3.IsPanorama {
		t.Fatal("panorama not detected")
	}
}

// ---- 时间线/相册/重复分组集成 ----

func setupPhotoDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Images{}, &model.ImageMetadata{}, &model.Strategies{}); err != nil {
		t.Fatal(err)
	}
	old := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = old })

	mk := func(id, userID uint, name string, taken time.Time, hash uint64, shot bool) {
		img := model.Images{
			ID: id, UserID: userID, StrategyID: 1, Path: name, Name: name,
			OriginName: name, Size: 1024, Mimetype: "image/jpeg", Extension: "jpg",
			Md5: name, Width: 100, Height: 100, CreatedAt: taken,
		}
		if err := db.Create(&img).Error; err != nil {
			t.Fatal(err)
		}
		meta := model.ImageMetadata{
			ImageID: id, UserID: userID, TakenAt: &taken, Status: "done",
			DHash: int64(hash), IsScreenshot: shot, CameraModel: "iPhone 16 Pro",
		}
		if err := db.Create(&meta).Error; err != nil {
			t.Fatal(err)
		}
	}
	day1 := time.Date(2025, 10, 1, 10, 0, 0, 0, time.Local)
	day2 := time.Date(2025, 10, 2, 10, 0, 0, 0, time.Local)
	mk(1, 1, "a.jpg", day1, 0xFF00FF00FF00FF00, false)
	mk(2, 1, "b.jpg", day1.Add(time.Hour), 0xFF00FF00FF00FF01, false) // 与 a 距离 1
	mk(3, 1, "c.png", day2, 0x0F0F0F0F0F0F0F0F, true)
	mk(4, 2, "other.jpg", day2, 0xFF00FF00FF00FF00, false) // 他人图
}

func callPhotoHandler(t *testing.T, handler gin.HandlerFunc, url string, userID uint, isAdmin uint) map[string]interface{} {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, url, nil)
	c.Set("userID", userID)
	c.Set("isAdmin", isAdmin)
	handler(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPhotoTimelineAndAlbums(t *testing.T) {
	setupPhotoDB(t)
	out := callPhotoHandler(t, GetPhotoTimeline, "/api/photos/timeline?limit=100", 1, 0)
	data := out["data"].(map[string]interface{})
	groups := data["groups"].([]interface{})
	if len(groups) != 2 {
		t.Fatalf("timeline groups=%d want 2 (own photos only)", len(groups))
	}
	first := groups[0].(map[string]interface{})
	if first["date"] != "2025-10-02" {
		t.Fatalf("first group date=%v", first["date"])
	}
	// 管理员看全部：10-02 组应有 2 张
	outAdmin := callPhotoHandler(t, GetPhotoTimeline, "/api/photos/timeline?limit=100", 9, 1)
	groupsAdmin := outAdmin["data"].(map[string]interface{})["groups"].([]interface{})
	day2 := groupsAdmin[0].(map[string]interface{})["images"].([]interface{})
	if len(day2) != 2 {
		t.Fatalf("admin day2 images=%d want 2", len(day2))
	}
	// 游标分页
	outPage := callPhotoHandler(t, GetPhotoTimeline, "/api/photos/timeline?limit=2", 1, 0)
	pageData := outPage["data"].(map[string]interface{})
	if pageData["has_more"] != true || pageData["next_before"].(float64) == 0 {
		t.Fatalf("pagination has_more/next_before = %v/%v", pageData["has_more"], pageData["next_before"])
	}
	// 智能相册含 screenshots/device/month
	outAlbums := callPhotoHandler(t, GetSmartAlbums, "/api/photos/albums/smart", 1, 0)
	albums := outAlbums["data"].(map[string]interface{})["albums"].([]interface{})
	keys := map[string]bool{}
	for _, a := range albums {
		keys[a.(map[string]interface{})["key"].(string)] = true
	}
	for _, want := range []string{"screenshots", "device:iPhone 16 Pro", "month:2025-10"} {
		if !keys[want] {
			t.Fatalf("smart album %q missing, keys=%v", want, keys)
		}
	}
	// 重复分组：a/b 一组，他人图不进来
	outDup := callPhotoHandler(t, GetPhotoDuplicates, "/api/photos/duplicates", 1, 0)
	dupGroups := outDup["data"].(map[string]interface{})["groups"].([]interface{})
	if len(dupGroups) != 1 {
		t.Fatalf("dup groups=%d want 1", len(dupGroups))
	}
	members := dupGroups[0].(map[string]interface{})["images"].([]interface{})
	if len(members) != 2 {
		t.Fatalf("dup members=%d want 2", len(members))
	}
}
