package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// 插件未安装时搜索类接口必须返回明确的 unavailable 错误码（503），不能 500。
// 测试环境无已装插件，PluginManager 指向默认数据目录，目录里只有 catalog。
func semanticTestContext(target string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	c.Set("userID", uint(1))
	return c, w
}

func assertSemanticUnavailable(t *testing.T, w *httptest.ResponseRecorder) {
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
	if body.Status || body.Code != "semantic_search_unavailable" {
		t.Fatalf("expected semantic_search_unavailable, got %+v", body)
	}
}

func TestSearchPhotosPluginUnavailable(t *testing.T) {
	if semanticSearchAvailable() {
		t.Skip("semantic-search plugin is running in this environment")
	}
	c, w := semanticTestContext("/api/photos/search?q=" + "海边日落")
	SearchPhotos(c)
	assertSemanticUnavailable(t, w)
}

func TestSimilarPhotosPluginUnavailable(t *testing.T) {
	if semanticSearchAvailable() {
		t.Skip("semantic-search plugin is running in this environment")
	}
	c, w := semanticTestContext("/api/photos/1/similar")
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	SimilarPhotos(c)
	assertSemanticUnavailable(t, w)
}

func TestEmbedBackfillPluginUnavailable(t *testing.T) {
	if semanticSearchAvailable() {
		t.Skip("semantic-search plugin is running in this environment")
	}
	c, w := semanticTestContext("/api/admin/photos/embed-backfill")
	EmbedBackfillPhotos(c)
	assertSemanticUnavailable(t, w)
}

func TestSearchPhotosEmptyQuery(t *testing.T) {
	c, w := semanticTestContext("/api/photos/search?q=")
	SearchPhotos(c)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty query, got %d", w.Code)
	}
}
