package plugin

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// process 是一个运行中（或已退出）的插件进程。
type process struct {
	id        string
	port      int
	cmd       *exec.Cmd
	logF      *os.File
	done      chan struct{}
	mu        sync.Mutex
	err       error // 退出错误
	hasExited bool
}

func (p *process) exited() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hasExited
}

func (p *process) exitError() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err.Error()
	}
	return "进程已退出"
}

// Start 启动已安装插件并等健康检查通过（StartHealthTimeout 内）。
//
// 崩溃不自动拉起（取舍）：AI 插件崩溃多为模型/显存/配置问题，自动重启只会
// crash loop 烧 CPU 并刷爆日志；标记 unhealthy 由管理员看日志后手动重启。
// 将来若做自动拉起，应带指数退避与次数上限。
func (m *Manager) Start(id string) (Status, error) {
	m.mu.Lock()
	rec, ok := m.installedRecordLocked(id)
	if !ok {
		m.mu.Unlock()
		return Status{}, errf(CodePluginNotInstalled, "插件 %s 未安装", id)
	}
	if p, ok := m.running[id]; ok && !p.exited() {
		m.mu.Unlock()
		return Status{}, errf(CodeAlreadyRunning, "插件 %s 已在运行", id)
	}
	m.mu.Unlock()

	dir := m.pluginDir(id)
	entry := filepath.Join(dir, filepath.FromSlash(rec.Manifest.Entry))
	// 统一转绝对路径：Windows 上 CreateProcess 对相对的 lpApplicationName 按
	// 子进程工作目录（cmd.Dir）解析而非父进程 CWD，相对 DataDir 时会拼出
	// data\plugins\<id>\data\plugins\<id>\... 的错误路径导致启动失败；
	// Unix 下 chdir 后 exec 相对路径同理，绝对路径两侧都稳。
	if abs, err := filepath.Abs(entry); err == nil {
		entry = abs
	}
	if _, err := os.Stat(entry); err != nil {
		return Status{}, errf(CodeStartFailed, "插件 entry 不存在: %v", err)
	}
	port, err := freePort()
	if err != nil {
		return Status{}, errf(CodeStartFailed, "分配端口失败: %v", err)
	}
	dataDir := filepath.Join(dir, "data")
	logDir := filepath.Join(dir, "logs")
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.MkdirAll(logDir, 0o755)
	logF, err := os.OpenFile(filepath.Join(logDir, "plugin.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return Status{}, errf(CodeStartFailed, "打开插件日志失败: %v", err)
	}
	fmt.Fprintf(logF, "\n=== %s start %s port=%d ===\n", time.Now().Format(time.RFC3339), id, port)

	cmd := exec.Command(entry)
	cmd.Dir = dir
	cmd.Stdout = logF
	cmd.Stderr = logF
	cmd.Env = pluginEnv(id, port, dir, dataDir, m.CoreURL)
	// 独立进程组，核心退出/停止时能整组杀掉插件拉起的子进程（Unix；Windows 退回单进程）。
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		logF.Close()
		return Status{}, errf(CodeStartFailed, "启动插件失败: %v", err)
	}
	p := &process{id: id, port: port, cmd: cmd, logF: logF, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		p.mu.Lock()
		p.hasExited = true
		p.err = err
		p.mu.Unlock()
		logF.Close()
		close(p.done)
	}()

	m.mu.Lock()
	m.running[id] = p
	m.mu.Unlock()

	timeout := m.StartHealthTimeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if p.exited() {
			return Status{}, errf(CodeStartFailed, "插件进程启动后退出（%s），见日志 %s", p.exitError(), filepath.Join(logDir, "plugin.log"))
		}
		if m.checkHealth(port, rec.Manifest.HealthPath) {
			m.mu.Lock()
			st := m.statusFor(rec.Manifest, m.installed, m.running)
			m.mu.Unlock()
			return st, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 健康检查超时：杀掉进程避免半死状态占用资源。
	_ = m.Stop(id)
	return Status{}, errf(CodeStartFailed, "插件启动后 %s 内健康检查未通过，见日志 %s", timeout, filepath.Join(logDir, "plugin.log"))
}

// Stop 停止插件进程：SIGTERM 整组，5s 不退则 SIGKILL。未运行返回 plugin_not_running。
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	p, ok := m.running[id]
	if ok {
		delete(m.running, id)
	}
	m.mu.Unlock()
	if !ok || p.exited() {
		return errf(CodePluginNotRunning, "插件 %s 未运行", id)
	}
	terminate(p)
	return nil
}

func terminate(p *process) {
	signalProcessGroup(p.cmd, false)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		signalProcessGroup(p.cmd, true)
		<-p.done
	}
}

// Shutdown 停掉全部插件进程（核心退出时调用）。
func (m *Manager) Shutdown() {
	m.mu.Lock()
	procs := make([]*process, 0, len(m.running))
	for id, p := range m.running {
		procs = append(procs, p)
		delete(m.running, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range procs {
		if p.exited() {
			continue
		}
		wg.Add(1)
		go func(p *process) {
			defer wg.Done()
			terminate(p)
		}(p)
	}
	wg.Wait()
}

// checkHealth GET 插件 health_path，2s 超时，2xx 为健康。
func (m *Manager) checkHealth(port int, healthPath string) bool {
	if healthPath == "" {
		healthPath = "/health"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, healthPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

// ForwardResult 是能力转发的透传响应。
type ForwardResult struct {
	StatusCode  int
	ContentType string
	Body        []byte
}

// maxForwardBody 限制转发请求/响应体（base64 图片场景，沿用 aiext 契约 64MiB 上限）。
const maxForwardBody = 64 << 20

// Forward 把 JSON 请求转发到插件进程的 /<capability> 并透传响应。
// 插件未装/未运行/能力不存在返回带 code 的明确错误。
func (m *Manager) Forward(ctx context.Context, id, capability string, body []byte) (ForwardResult, error) {
	if len(body) > maxForwardBody {
		return ForwardResult{}, errf(CodePackageTooLarge, "请求体超过 %d 字节上限", maxForwardBody)
	}
	m.mu.Lock()
	rec, installed := m.installedRecordLocked(id)
	p, running := m.running[id]
	m.mu.Unlock()
	if !installed {
		return ForwardResult{}, errf(CodePluginNotInstalled, "插件 %s 未安装", id)
	}
	found := false
	for _, c := range rec.Manifest.Capabilities {
		if c == capability {
			found = true
			break
		}
	}
	if !found {
		return ForwardResult{}, errf(CodeCapabilityNotFound, "插件 %s 不提供能力 %q", id, capability)
	}
	if !running || p.exited() {
		return ForwardResult{}, errf(CodePluginNotRunning, "插件 %s 未运行", id)
	}

	url := fmt.Sprintf("http://127.0.0.1:%d/%s", p.port, capability)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return ForwardResult{}, errf(CodePluginUnhealthy, "构造转发请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// AI 推理可能耗时数分钟：转发不设总超时，由调用方 ctx 控制；
	// 仅连接阶段设超时，避免插件假死时无限等连接。
	client := &http.Client{Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	}}
	resp, err := client.Do(req)
	if err != nil {
		return ForwardResult{}, errf(CodePluginUnhealthy, "插件 %s 无响应: %v", id, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxForwardBody+1))
	if err != nil {
		return ForwardResult{}, errf(CodePluginUnhealthy, "读取插件响应失败: %v", err)
	}
	if int64(len(data)) > maxForwardBody {
		return ForwardResult{}, errf(CodePackageTooLarge, "插件响应超过 %d 字节上限", maxForwardBody)
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	return ForwardResult{StatusCode: resp.StatusCode, ContentType: ct, Body: data}, nil
}

// freePort 找一个空闲本地端口。关掉监听再交给插件绑定有极小竞态窗口，
// 插件绑定失败会退出并被 Start 的健康检查捕获报错，可接受。
func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// pluginEnv 构造插件环境：继承核心环境但剔除核心密钥，注入插件契约变量。
// 插件是管理员主动安装的受信代码，但没必要让它拿到 JWT 密钥/数据库密码。
func pluginEnv(id string, port int, dir, dataDir, coreURL string) []string {
	secretKeys := map[string]bool{
		"SLINK_JWT_SECRET": true, "DB_PASSWORD": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if secretKeys[key] || strings.HasPrefix(key, "SLINK_PLUGIN_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		fmt.Sprintf("SLINK_PLUGIN_PORT=%d", port),
		"SLINK_PLUGIN_ID="+id,
		"SLINK_PLUGIN_DIR="+dir,
		"SLINK_PLUGIN_DATA_DIR="+dataDir,
		"SLINK_CORE_URL="+coreURL,
	)
}
