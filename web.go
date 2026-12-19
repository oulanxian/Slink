package main

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// 前端构建产物嵌入二进制，单文件直接运行。
// build.sh 会把 SlinkWeb/dist 复制到 web/dist 再编译；
// 仓库内 web/dist 只有占位页，开发模式下磁盘 SlinkWeb/dist 优先。

//go:embed all:web/dist
var embeddedWeb embed.FS

func webFS() (http.FileSystem, bool) {
	if _, err := os.Stat("SlinkWeb/dist/index.html"); err == nil {
		return http.Dir("SlinkWeb/dist"), true
	}
	sub, err := fs.Sub(embeddedWeb, "web/dist")
	if err != nil {
		return nil, false
	}
	return http.FS(sub), false
}

func serveFrontend(r *gin.Engine) {
	fsys, _ := webFS()
	if fsys == nil {
		return
	}
	r.StaticFS("/assets", assetFS(fsys))
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api") {
			c.JSON(404, gin.H{"code": 404, "message": "接口不存在", "data": nil})
			return
		}
		// 静态文件（favicon.ico 等）存在则直给，否则回退 index.html（SPA）
		name := strings.TrimPrefix(path.Clean("/"+p), "/")
		if name != "" && name != "index.html" {
			if f, err := fsys.Open(name); err == nil {
				f.Close()
				c.FileFromFS(name, fsys)
				return
			}
		}
		f, err := fsys.Open("index.html")
		if err != nil {
			c.String(500, "frontend not built")
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		c.DataFromReader(200, st.Size(), "text/html; charset=utf-8", f, nil)
	})
}

type subFS struct {
	base http.FileSystem
	dir  string
}

func assetFS(base http.FileSystem) http.FileSystem { return subFS{base, "assets"} }

func (s subFS) Open(name string) (http.File, error) {
	return s.base.Open(path.Join(s.dir, strings.TrimPrefix(name, "/")))
}
