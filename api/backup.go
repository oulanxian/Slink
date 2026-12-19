package api

import (
	"Slink/applog"
	"Slink/model"
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	backupManifestName = "manifest.json"
	backupSQLiteInZip  = "database.sqlite"
	backupConfigDir    = "config"
	backupStaticDir    = "static"
	// 导入压缩包上限 2GiB（旧 600MiB 对 583MB 图床数据太紧）
	backupMaxImportBytes = 2 << 30
	// 解压后总量上限 4GiB，防 zip bomb 打满磁盘
	backupMaxExtractBytes = 4 << 30
	// 包内文件数上限
	backupMaxEntries = 200_000
	// 单个 config 文件上限
	backupMaxConfigFileBytes = 10 << 20
)

// backupManifestV1 与压缩包中 manifest.json 对应
type backupManifestV1 struct {
	Version         int    `json:"version"`
	App             string `json:"app"`
	CreatedAt       string `json:"created_at"`
	DBType          string `json:"db_type"`
	SQLiteInZip     bool   `json:"sqlite_in_zip"`
	ExportDBName    string `json:"export_db_name"`
	SQLiteInZipName string `json:"sqlite_in_zip_name,omitempty"`
	Note            string `json:"note,omitempty"`
}

// isAllowedImportZipPath 包内路径白名单：仅 manifest、database.sqlite、
// config/、static/ 下的相对路径；拒绝绝对路径、..、反斜杠、盘符。
func isAllowedImportZipPath(p string) bool {
	if p == "" || strings.Contains(p, "\\") || strings.HasPrefix(p, "/") {
		return false
	}
	if len(p) >= 2 && p[1] == ':' { // Windows 盘符
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	if p == backupManifestName || p == backupSQLiteInZip {
		return true
	}
	if p == "config" || p == "config/" || strings.HasPrefix(p, "config/") {
		return true
	}
	if p == "static" || p == "static/" || strings.HasPrefix(p, "static/") {
		return true
	}
	return false
}

func isSqliteDBType(t string) bool {
	t = strings.ToLower(strings.TrimSpace(t))
	return t == "" || t == "sqlite" || t == "sqlite3"
}

// vacuumSQLiteInto 用 VACUUM INTO 生成一致性快照（包含 WAL 中未落盘事务）
func vacuumSQLiteInto(dest string) error {
	if model.DB == nil {
		return fmt.Errorf("数据库未初始化")
	}
	// dest 为本进程生成的临时路径；单引号转义后拼入（VACUUM INTO 不支持参数绑定）
	escaped := strings.ReplaceAll(dest, "'", "''")
	return model.DB.Exec(fmt.Sprintf("VACUUM INTO '%s'", escaped)).Error
}

// ExportFullBackup 打包 config 目录、SQLite 一致性快照、static 下的本地资源为 zip。
// 全程流式写出，不把文件全量读入内存；DB 快照失败时在写响应头前报错。
func ExportFullBackup(c *gin.Context) {
	cfg, err := model.LoadDatabaseConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取数据库配置失败", "error": err.Error()})
		return
	}

	manifest := backupManifestV1{
		Version:   1,
		App:       "slink",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		DBType:    strings.ToLower(strings.TrimSpace(cfg.Type)),
	}
	if manifest.DBType == "" {
		manifest.DBType = "sqlite"
	}
	manifest.SQLiteInZip = isSqliteDBType(manifest.DBType)
	manifest.ExportDBName = cfg.DBName
	manifest.SQLiteInZipName = backupSQLiteInZip
	if !manifest.SQLiteInZip {
		manifest.Note = "当前为非 SQLite 数据库，压缩包中不包含数据库转储，仅含 config 与 static；恢复数据库请使用外部工具。"
	}

	// 先生成 DB 快照并校验，失败直接报错，不返回假成功 zip
	var dbSnapshotPath string
	if manifest.SQLiteInZip {
		tmp, err := os.CreateTemp("", "slink-export-*.sqlite")
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建临时文件失败", "error": err.Error()})
			return
		}
		dbSnapshotPath = tmp.Name()
		tmp.Close()
		os.Remove(dbSnapshotPath) // VACUUM INTO 要求目标不存在
		defer os.Remove(dbSnapshotPath)
		if err := vacuumSQLiteInto(dbSnapshotPath); err != nil {
			applog.Logger.Error("export backup: vacuum failed", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "生成数据库快照失败", "error": err.Error()})
			return
		}
		if st, err := os.Stat(dbSnapshotPath); err != nil || st.Size() == 0 {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "数据库快照为空"})
			return
		}
	}

	c.Header("Content-Type", "application/zip")
	fname := fmt.Sprintf("slink-backup-%s.zip", time.Now().Format("20060102-150405"))
	c.Header("Content-Disposition", "attachment; filename="+fname)
	c.Status(http.StatusOK)

	zw := zip.NewWriter(c.Writer)
	defer func() { _ = zw.Close() }()

	manData, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeZipFile(zw, backupManifestName, manData); err != nil {
		applog.Logger.Error("export backup: write manifest", "error", err)
		return
	}

	// config（小文件，Deflate）
	if err := streamDirToZip(zw, backupConfigDir, "config", zip.Deflate); err != nil {
		applog.Logger.Error("export backup: config walk", "error", err)
		return
	}

	if manifest.SQLiteInZip {
		if err := streamFileToZip(zw, backupSQLiteInZip, dbSnapshotPath, zip.Deflate); err != nil {
			applog.Logger.Error("export backup: add sqlite", "error", err)
			return
		}
	}

	// static 图片本身已压缩，Store 直存更快、省 CPU
	if err := streamDirToZip(zw, backupStaticDir, "static", zip.Store); err != nil {
		applog.Logger.Error("export backup: static walk", "error", err)
		return
	}
}

func writeZipFile(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// streamFileToZip 流式把单个文件写入 zip
func streamFileToZip(zw *zip.Writer, zipName, diskPath string, method uint16) error {
	f, err := os.Open(diskPath)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := &zip.FileHeader{Name: zipName, Method: method}
	if st, err := f.Stat(); err == nil {
		hdr.Modified = st.ModTime()
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// streamDirToZip 流式把目录写入 zip（跳过符号链接，避免把链接目标打包出去）
func streamDirToZip(zw *zip.Writer, dir, zipPrefix string, method uint16) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	return filepath.Walk(dir, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			if os.IsNotExist(werr) {
				return nil
			}
			return werr
		}
		if info.IsDir() {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		return streamFileToZip(zw, zipPrefix+"/"+filepath.ToSlash(rel), p, method)
	})
}

const restoreConfirmToken = "RESTORE"

// safeRestoreSQLitePath 决定恢复时 SQLite 文件的落点，防包内 database.json
// 指定任意绝对路径覆盖系统文件：
//   - 包内路径在当前工作目录或当前 DB 目录内 -> 原样使用；
//   - 否则映射到当前 DB 所在目录 + 包内文件名（跨机恢复可用）。
func safeRestoreSQLitePath(pkgDBName string, currentCfg *model.DBConfig) (string, error) {
	name := strings.TrimSpace(pkgDBName)
	if name == "" {
		name = "data.db"
	}
	base := filepath.Base(name)
	ext := strings.ToLower(filepath.Ext(base))
	if ext != ".db" && ext != ".sqlite" && ext != ".sqlite3" {
		return "", fmt.Errorf("包内数据库文件名不合法: %s", base)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	within := func(root string) bool {
		rel, err := filepath.Rel(root, abs)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if within(cwd) {
		return abs, nil
	}
	// 当前 DB 目录
	curDir := cwd
	if currentCfg != nil && strings.TrimSpace(currentCfg.DBName) != "" {
		if curAbs, err := filepath.Abs(currentCfg.DBName); err == nil {
			if abs == curAbs {
				return abs, nil
			}
			curDir = filepath.Dir(curAbs)
			if within(curDir) {
				return abs, nil
			}
		}
	}
	return filepath.Join(curDir, base), nil
}

// snapshotCurrentState 导入前快照现有 config/static/SQLite 到 .restore-snapshot-<ts>/
// 失败回滚用；成功后删除。返回快照目录。
func snapshotCurrentState(currentCfg *model.DBConfig) (string, error) {
	dir := fmt.Sprintf(".restore-snapshot-%s", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	if _, err := os.Stat(backupConfigDir); err == nil {
		if err := copyDirTree(backupConfigDir, filepath.Join(dir, backupConfigDir)); err != nil {
			return "", fmt.Errorf("快照 config 失败: %w", err)
		}
	}
	if _, err := os.Stat(backupStaticDir); err == nil {
		if err := copyDirTree(backupStaticDir, filepath.Join(dir, backupStaticDir)); err != nil {
			return "", fmt.Errorf("快照 static 失败: %w", err)
		}
	}
	if currentCfg != nil && isSqliteDBType(currentCfg.Type) {
		dbPath := strings.TrimSpace(currentCfg.DBName)
		if dbPath == "" {
			dbPath = "data.db"
		}
		if _, err := os.Stat(dbPath); err == nil {
			snapDB := filepath.Join(dir, backupSQLiteInZip)
			// 优先 VACUUM INTO 一致性快照，失败退化为文件拷贝
			if err := vacuumSQLiteInto(snapDB); err != nil {
				if err := copyFile(dbPath, snapDB); err != nil {
					return "", fmt.Errorf("快照数据库失败: %w", err)
				}
			}
		}
	}
	return dir, nil
}

// rollbackFromSnapshot 从快照恢复 config/static/SQLite 并重开旧数据库
func rollbackFromSnapshot(snapshotDir string, currentCfg *model.DBConfig) error {
	_ = model.CloseDB()
	if snapCfg := filepath.Join(snapshotDir, backupConfigDir); dirExists(snapCfg) {
		_ = os.RemoveAll(backupConfigDir)
		if err := copyDirTree(snapCfg, backupConfigDir); err != nil {
			return err
		}
	}
	if snapStatic := filepath.Join(snapshotDir, backupStaticDir); dirExists(snapStatic) {
		_ = os.RemoveAll(backupStaticDir)
		if err := copyDirTree(snapStatic, backupStaticDir); err != nil {
			return err
		}
	}
	if currentCfg != nil && isSqliteDBType(currentCfg.Type) {
		snapDB := filepath.Join(snapshotDir, backupSQLiteInZip)
		if _, err := os.Stat(snapDB); err == nil {
			dbPath := strings.TrimSpace(currentCfg.DBName)
			if dbPath == "" {
				dbPath = "data.db"
			}
			if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err == nil {
				_ = copyFile(snapDB, dbPath)
				// 清理 WAL/SHM 残留，避免与快照不一致
				_ = os.Remove(dbPath + "-wal")
				_ = os.Remove(dbPath + "-shm")
			}
		}
	}
	if currentCfg != nil {
		return model.InitDBWithConfig(currentCfg)
	}
	return nil
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// ImportFullBackup 从 zip 恢复 config、可选 SQLite、static。
// 流式解压 + 解压总量上限防 zip bomb；覆盖前自动快照，失败回滚。
func ImportFullBackup(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, backupMaxImportBytes)
	// 内存参数 32MB，超出部分落临时文件，避免大包吃满内存
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "解析上传失败，文件可能超过大小限制 (2GB)", "error": err.Error()})
		return
	}
	if strings.TrimSpace(c.PostForm("confirm")) != restoreConfirmToken {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  false,
			"message": "拒绝恢复：请在上传时附带字段 confirm=RESTORE 以确认将覆盖本机数据",
		})
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "需要 multipart 文件字段 file", "error": err.Error()})
		return
	}
	if !strings.HasSuffix(strings.ToLower(fh.Filename), ".zip") {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "只接受 .zip 文件"})
		return
	}

	zr, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "无法读取上传", "error": err.Error()})
		return
	}
	defer zr.Close()

	tmpZip, err := os.CreateTemp("", "slink-import-*.zip")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建临时文件失败", "error": err.Error()})
		return
	}
	tmpPath := tmpZip.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err = io.Copy(tmpZip, zr); err != nil {
		_ = tmpZip.Close()
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存临时包失败", "error": err.Error()})
		return
	}
	_ = tmpZip.Close()

	reader, err := zip.OpenReader(tmpPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "不是有效的 zip 包", "error": err.Error()})
		return
	}
	defer reader.Close()

	if len(reader.File) > backupMaxEntries {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内文件数量过多"})
		return
	}
	// 预检：路径白名单 + 声明解压总量
	var declaredTotal uint64
	for _, file := range reader.File {
		if !isAllowedImportZipPath(file.Name) {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内存在非法路径: " + file.Name})
			return
		}
		if file.Mode()&os.ModeSymlink != 0 {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内不允许符号链接: " + file.Name})
			return
		}
		declaredTotal += file.UncompressedSize64
		if declaredTotal > backupMaxExtractBytes {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包解压后超过大小上限 (4GB)"})
			return
		}
		if strings.HasPrefix(file.Name, "config/") && file.UncompressedSize64 > backupMaxConfigFileBytes {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内 config 文件过大: " + file.Name})
			return
		}
	}

	extractDir, err := os.MkdirTemp("", "slink-extract-*")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建解压目录失败", "error": err.Error()})
		return
	}
	defer func() { _ = os.RemoveAll(extractDir) }()

	// 流式解压，实际写入量同样受总量上限约束（防声明大小造假）
	var extractedTotal int64
	for _, file := range reader.File {
		dest := filepath.Join(extractDir, filepath.FromSlash(file.Name))
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(dest, 0755); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建目录失败", "error": err.Error()})
				return
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建父目录失败", "error": err.Error()})
			return
		}
		rf, err := file.Open()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "读取包内文件失败", "error": err.Error()})
			return
		}
		out, err := os.Create(dest)
		if err != nil {
			_ = rf.Close()
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "写出解压文件失败", "error": err.Error()})
			return
		}
		remaining := int64(backupMaxExtractBytes) - extractedTotal
		written, copyErr := io.Copy(out, io.LimitReader(rf, remaining+1))
		_ = rf.Close()
		_ = out.Close()
		extractedTotal += written
		if copyErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "保存解压数据失败", "error": copyErr.Error()})
			return
		}
		if extractedTotal > backupMaxExtractBytes {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包解压后超过大小上限 (4GB)"})
			return
		}
	}

	manPath := filepath.Join(extractDir, backupManifestName)
	manData, err := os.ReadFile(manPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内缺少 manifest.json"})
		return
	}
	var manifest backupManifestV1
	if err := json.Unmarshal(manData, &manifest); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "manifest.json 无法解析", "error": err.Error()})
		return
	}
	if manifest.Version != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "不支持的备份版本", "version": manifest.Version})
		return
	}

	extractedConfig := filepath.Join(extractDir, backupConfigDir)
	if _, err := os.Stat(extractedConfig); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内缺少 config 目录", "error": err.Error()})
		return
	}
	extractedDBJSON := filepath.Join(extractDir, "config", "database.json")
	if _, err := os.Stat(extractedDBJSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内 config/database.json 缺失", "error": err.Error()})
		return
	}

	pendingCfg, err := model.LoadDatabaseConfigFromFile(extractedDBJSON)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内 database.json 无法解析", "error": err.Error()})
		return
	}
	currentCfg, _ := model.LoadDatabaseConfig()

	// SQLite 落点限定在安全目录内（防任意文件覆盖）
	var targetDBPath string
	sqliteInExtract := filepath.Join(extractDir, backupSQLiteInZip)
	if isSqliteDBType(pendingCfg.Type) {
		if _, err := os.Stat(sqliteInExtract); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": "包内缺少 database.sqlite，无法按 SQLite 恢复", "error": err.Error()})
			return
		}
		targetDBPath, err = safeRestoreSQLitePath(pendingCfg.DBName, currentCfg)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": false, "message": err.Error()})
			return
		}
		pendingCfg.DBName = targetDBPath
	}

	// 覆盖前快照，失败回滚
	snapshotDir, err := snapshotCurrentState(currentCfg)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"status": false, "message": "创建恢复前快照失败，已中止恢复", "error": err.Error()})
		return
	}
	fail := func(status int, msg string, err error) {
		applog.Logger.Error("import backup failed, rolling back", "message", msg, "error", err, "snapshot", snapshotDir)
		if rbErr := rollbackFromSnapshot(snapshotDir, currentCfg); rbErr != nil {
			applog.Logger.Error("import backup rollback failed", "error", rbErr, "snapshot", snapshotDir)
			c.JSON(http.StatusInternalServerError, gin.H{
				"status":  false,
				"message": msg + "；回滚也失败，快照保留在 " + snapshotDir + "，请手动恢复并重启",
				"error":   err.Error(),
			})
			return
		}
		_ = os.RemoveAll(snapshotDir)
		c.JSON(status, gin.H{"status": false, "message": msg + "（已回滚到恢复前状态）", "error": err.Error()})
	}

	if err := model.CloseDB(); err != nil {
		fail(http.StatusInternalServerError, "关闭当前数据库失败", err)
		return
	}

	// 替换 config
	_ = os.RemoveAll(backupConfigDir)
	if err := copyDirTree(extractedConfig, backupConfigDir); err != nil {
		fail(http.StatusInternalServerError, "写入 config 失败", err)
		return
	}
	// 把 database.json 中的 DBName 改写为安全落点，保证重启后一致
	if isSqliteDBType(pendingCfg.Type) {
		if err := rewriteDatabaseJSONName(filepath.Join(backupConfigDir, "database.json"), targetDBPath); err != nil {
			fail(http.StatusInternalServerError, "改写 database.json 失败", err)
			return
		}
		if err := os.MkdirAll(filepath.Dir(targetDBPath), 0755); err != nil {
			fail(http.StatusInternalServerError, "创建数据库目录失败", err)
			return
		}
		if err := copyFile(sqliteInExtract, targetDBPath); err != nil {
			fail(http.StatusInternalServerError, "写入 SQLite 文件失败", err)
			return
		}
		_ = os.Remove(targetDBPath + "-wal")
		_ = os.Remove(targetDBPath + "-shm")
	}

	// 替换 static
	extractedStatic := filepath.Join(extractDir, backupStaticDir)
	if dirExists(extractedStatic) {
		_ = os.RemoveAll(backupStaticDir)
		if err := copyDirTree(extractedStatic, backupStaticDir); err != nil {
			fail(http.StatusInternalServerError, "恢复 static 失败", err)
			return
		}
	} else {
		_ = os.MkdirAll(backupStaticDir, 0755)
	}

	if err := model.InitDBWithConfig(pendingCfg); err != nil {
		fail(http.StatusInternalServerError, "恢复后重新打开数据库失败", err)
		return
	}

	_ = os.RemoveAll(snapshotDir)
	c.JSON(http.StatusOK, gin.H{
		"status":  true,
		"message": "恢复成功。若访问异常，请核对存储策略中的「访问网址」与 static 目录。",
	})
	applog.Logger.Info("full backup import 完成", "db_type", pendingCfg.Type)
}

// rewriteDatabaseJSONName 改写 database.json 的 DBName 字段（兼容大小写键名）
func rewriteDatabaseJSONName(path, dbName string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	m["DBName"] = dbName
	delete(m, "db_name")
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0600)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

func copyDirContents(srcDir, dstDir string) error {
	return filepath.Walk(srcDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		out := filepath.Join(dstDir, rel)
		if info.IsDir() {
			return os.MkdirAll(out, 0755)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil // 不复制符号链接
		}
		if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
			return err
		}
		return copyFile(p, out)
	})
}

func copyDirTree(srcRoot, dstRoot string) error {
	if err := os.MkdirAll(dstRoot, 0755); err != nil {
		return err
	}
	return copyDirContents(srcRoot, dstRoot)
}
