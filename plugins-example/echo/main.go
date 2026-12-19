// echo 是 Slink 插件的最小示例：实现 /health 健康检查与 /echo 能力（原样回显 JSON）。
// 它证明插件契约全链路：manifest.json + entry 可执行文件，监听 SLINK_PLUGIN_PORT。
//
// 构建（产物 echo 不入库，构建后与 manifest.json 一起打包/放同一目录安装）：
//
//	go build -o echo .
//
// 安装：管理员调用 POST /api/admin/plugins/echo/install {"local_path":"<本目录绝对路径>"}
// 或把 echo + manifest.json 打成 zip 后用 {"source_url":"https://.../echo.zip"}。
package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("SLINK_PLUGIN_PORT")
	if port == "" {
		port = "18090" // 脱离核心单独调试时的默认端口
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","plugin":"echo"}`))
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			http.Error(w, `{"error":"read body failed"}`, http.StatusBadRequest)
			return
		}
		var payload any
		if len(body) > 0 {
			if err := json.Unmarshal(body, &payload); err != nil {
				http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"echo":    payload,
			"plugin":  os.Getenv("SLINK_PLUGIN_ID"),
			"core":    os.Getenv("SLINK_CORE_URL"),
			"dataDir": os.Getenv("SLINK_PLUGIN_DATA_DIR"),
		})
	})
	// 只监听本机：插件不直接对外，全部流量经核心鉴权转发。
	addr := "127.0.0.1:" + port
	log.Printf("echo plugin listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
