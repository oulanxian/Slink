package api

import (
	"Slink/model"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 五插件未安装时查询/操作接口必须返回 503 + 明确错误码，不能 500。
func pluginTestContext(method, target, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if body != "" {
		c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
	} else {
		c.Request = httptest.NewRequest(method, target, nil)
	}
	c.Set("userID", uint(1))
	return c, w
}

func assertPluginUnavailable(t *testing.T, w *httptest.ResponseRecorder, code string) {
	t.Helper()
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Status bool   `json:"status"`
		Code   string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if body.Status || body.Code != code {
		t.Fatalf("expected %s, got %+v", code, body)
	}
}

func TestPhotoPluginsUnavailable(t *testing.T) {
	cases := []struct {
		plugin, cap, code string
		run               func(c *gin.Context)
		method, target    string
		body              string
		params            gin.Params
	}{
		{facePluginID, "persons", "face_cluster_unavailable", GetPhotoPersons, "GET", "/api/photos/persons", "", nil},
		{facePluginID, "person_images", "face_cluster_unavailable", GetPersonImages, "GET", "/api/photos/persons/1/images", "", gin.Params{{Key: "id", Value: "1"}}},
		{facePluginID, "rename", "face_cluster_unavailable", RenamePerson, "POST", "/api/photos/persons/1/rename", `{"name":"小明"}`, gin.Params{{Key: "id", Value: "1"}}},
		{facePluginID, "merge", "face_cluster_unavailable", MergePersons, "POST", "/api/photos/persons/merge", `{"from_id":1,"to_id":2}`, nil},
		{ocrPluginID, "search_text", "ocr_unavailable", SearchPhotoText, "GET", "/api/photos/search_text?q=发票", "", nil},
		{dewatermarkPluginID, "inpaint", "dewatermark_unavailable", InpaintPhoto, "POST", "/api/photos/1/inpaint", `{"regions":[{"x":0.1,"y":0.1,"w":0.2,"h":0.2}]}`, gin.Params{{Key: "id", Value: "1"}}},
		{upscalePluginID, "upscale", "upscale_unavailable", UpscalePhoto, "POST", "/api/photos/1/upscale", `{"scale":2}`, gin.Params{{Key: "id", Value: "1"}}},
	}
	for _, tc := range cases {
		if pluginCapabilityAvailable(tc.plugin, tc.cap) {
			t.Skipf("%s plugin is running in this environment", tc.plugin)
		}
		c, w := pluginTestContext(tc.method, tc.target, tc.body)
		c.Params = tc.params
		tc.run(c)
		assertPluginUnavailable(t, w, tc.code)
	}
}

func TestPluginBackfillUnavailableAndInvalid(t *testing.T) {
	for _, pluginID := range []string{facePluginID, autoTagPluginID, ocrPluginID} {
		if pluginCapabilityAvailable(pluginID, pluginBackfillCaps[pluginID].batchCap) {
			t.Skipf("%s plugin is running in this environment", pluginID)
		}
		c, w := pluginTestContext("POST", "/api/admin/photos/plugin-backfill?plugin="+pluginID, "")
		PluginBackfillPhotos(c)
		assertPluginUnavailable(t, w, strings.ReplaceAll(pluginID, "-", "_")+"_unavailable")
	}
	c, w := pluginTestContext("POST", "/api/admin/photos/plugin-backfill?plugin=unknown", "")
	PluginBackfillPhotos(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown plugin, got %d", w.Code)
	}
}

func TestPhotoPluginBadParams(t *testing.T) {
	c, w := pluginTestContext("GET", "/api/photos/search_text?q=", "")
	SearchPhotoText(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty q: expected 400, got %d", w.Code)
	}
	c, w = pluginTestContext("POST", "/api/photos/1/upscale", `{"scale":3}`)
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	UpscalePhoto(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad scale: expected 400, got %d", w.Code)
	}
	c, w = pluginTestContext("POST", "/api/photos/1/inpaint", `{"regions":[{"x":0.9,"y":0,"w":0.5,"h":0.5}]}`)
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	InpaintPhoto(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad region: expected 400, got %d", w.Code)
	}
}

func TestParsePluginHits(t *testing.T) {
	hits, total, err := parsePluginHits(json.RawMessage(
		`{"results":[{"image_id":3,"score":0.9,"snippet":"发票金额"},{"id":"5","text":"hello"}],"total":7}`))
	if err != nil || total != 7 || len(hits) != 2 || hits[0].ImageID != 3 || hits[1].ImageID != 5 || hits[0].Snippet == "" {
		t.Fatalf("parse hits failed: %+v total=%d err=%v", hits, total, err)
	}
	hits, _, err = parsePluginHits(json.RawMessage(`{"image_ids":[1,2]}`))
	if err != nil || len(hits) != 2 {
		t.Fatalf("parse image_ids failed: %+v err=%v", hits, err)
	}
}

func TestParseNSFW(t *testing.T) {
	if score, is, has := parseNSFW(json.RawMessage(`{"score":0.9}`), nil, nil); !has || !is || score != 0.9 {
		t.Fatalf("object nsfw: %v %v %v", score, is, has)
	}
	if _, is, has := parseNSFW(json.RawMessage(`0.2`), nil, nil); !has || is {
		t.Fatalf("float nsfw below threshold should be false")
	}
	if _, is, has := parseNSFW(nil, nil, nil); has || is {
		t.Fatalf("missing nsfw should be has=false")
	}
}

// 标签落库 + 标签云/按标签查图 + NSFW 默认隐藏，核心库路径不依赖插件在线。
func TestPhotoTagsAndNSFWFilter(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Images{}, &model.ImageMetadata{}, &model.ImageTag{}, &model.Strategies{}); err != nil {
		t.Fatal(err)
	}
	old := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = old })

	img1 := &model.Images{UserID: 1, GroupID: 1, StrategyID: 1, ImageKey: "a", Path: "a.jpg", Name: "a.jpg", OriginName: "a.jpg", Md5: "m1", SHA1: "s1"}
	img2 := &model.Images{UserID: 1, GroupID: 1, StrategyID: 1, ImageKey: "b", Path: "b.jpg", Name: "b.jpg", OriginName: "b.jpg", Md5: "m2", SHA1: "s2"}
	if err := db.Create(img1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(img2).Error; err != nil {
		t.Fatal(err)
	}
	applyAutoTagResult(img1, json.RawMessage(`{"tags":[{"name":"猫","score":0.95},{"tag":"户外","score":0.8}],"nsfw":{"score":0.1}}`))
	applyAutoTagResult(img2, json.RawMessage(`{"tags":[{"name":"猫","score":0.9}],"nsfw":{"score":0.95,"is_nsfw":true}}`))

	c, w := pluginTestContext("GET", "/api/photos/tags", "")
	GetPhotoTags(c)
	if w.Code != http.StatusOK {
		t.Fatalf("tags: %d %s", w.Code, w.Body.String())
	}
	var tagsResp struct {
		Data struct {
			Tags []struct {
				Tag   string `json:"tag"`
				Count int64  `json:"count"`
			} `json:"tags"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tagsResp); err != nil {
		t.Fatal(err)
	}
	// NSFW 图默认隐藏：猫只计 1 张
	found := false
	for _, tg := range tagsResp.Data.Tags {
		if tg.Tag == "猫" {
			found = true
			if tg.Count != 1 {
				t.Fatalf("猫 count expected 1 (nsfw hidden), got %d", tg.Count)
			}
		}
	}
	if !found {
		t.Fatalf("猫 tag missing: %s", w.Body.String())
	}

	c, w = pluginTestContext("GET", "/api/photos/tags/猫/images?show_nsfw=1", "")
	c.Params = gin.Params{{Key: "tag", Value: "猫"}}
	GetTagImages(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("tag images show_nsfw: %d %s", w.Code, w.Body.String())
	}
}

func TestInpaintPixelRegions(t *testing.T) {
	got := inpaintPixelRegions([]inpaintRegion{
		{X: 0.28, Y: 0.43, W: 0.48, H: 0.14},
		{X: 0.999, Y: 0.999, W: 0.01, H: 0.01},
	}, 800, 600)
	want := [][4]int{{224, 258, 384, 84}, {799, 599, 1, 1}}
	if len(got) != len(want) {
		t.Fatalf("regions len=%d want=%d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("region[%d]=%v want=%v", i, got[i], want[i])
		}
	}
}
