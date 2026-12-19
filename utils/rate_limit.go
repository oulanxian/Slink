package utils

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// GroupConfig 用户组配置结构（简化版本，避免循环导入）
type GroupConfig struct {
	LimitPerMinute uint `json:"limit_per_minute"`
	LimitPerHour   uint `json:"limit_per_hour"`
	LimitPerDay    uint `json:"limit_per_day"`
	LimitPerWeek   uint `json:"limit_per_week"`
	LimitPerMonth  uint `json:"limit_per_month"`
}

// ---------------------------------------------------------------------------
// 通用滑动窗口限流器（进程内）
//
// 单实例部署足够；多实例时各实例独立计数（图床默认单实例，可接受）。
// 每个 key 保存窗口内的时间戳切片，切片长度被 limit 封顶，
// 并在访问时顺带清理过期条目，避免内存无界增长。
// ---------------------------------------------------------------------------

type slidingWindowLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
	now     func() time.Time // 可注入，便于测试
}

func newSlidingWindowLimiter() *slidingWindowLimiter {
	return &slidingWindowLimiter{entries: make(map[string][]time.Time), now: time.Now}
}

// pruneLocked 删除 key 在 cutoff 之前的记录，返回保留的记录。
func (l *slidingWindowLimiter) pruneLocked(key string, cutoff time.Time) []time.Time {
	ts := l.entries[key]
	// 时间戳按插入顺序递增，二分找第一个未过期的
	i := sort.Search(len(ts), func(i int) bool { return ts[i].After(cutoff) })
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.entries, key)
	} else {
		l.entries[key] = ts
	}
	return ts
}

// cleanupLocked 在条目过多时清理全部过期 key，防止攻击者用海量不同 key 撑爆内存。
func (l *slidingWindowLimiter) cleanupLocked(maxAge time.Duration) {
	if len(l.entries) < 10000 {
		return
	}
	cutoff := l.now().Add(-maxAge)
	for key := range l.entries {
		l.pruneLocked(key, cutoff)
	}
}

// allow 检查 key 在 window 内是否未达 limit；未达则记录一次并返回 true。
// limit==0 表示不限。被拒时不记录（避免锁定期被持续请求无限延长）。
func (l *slidingWindowLimiter) allow(key string, limit int, window time.Duration) (bool, time.Duration) {
	if limit <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(window)
	now := l.now()
	ts := l.pruneLocked(key, now.Add(-window))
	if len(ts) >= limit {
		return false, ts[0].Add(window).Sub(now)
	}
	l.entries[key] = append(ts, now)
	return true, 0
}

// check 只检查不记录：返回是否已达 limit 及还需等待多久。
func (l *slidingWindowLimiter) check(key string, limit int, window time.Duration) (bool, time.Duration) {
	if limit <= 0 {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	ts := l.pruneLocked(key, now.Add(-window))
	if len(ts) >= limit {
		return true, ts[0].Add(window).Sub(now)
	}
	return false, 0
}

// record 记录一次事件（不做上限判断，但切片封顶防止无界增长）。
func (l *slidingWindowLimiter) record(key string, window time.Duration, cap int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(window)
	now := l.now()
	ts := l.pruneLocked(key, now.Add(-window))
	if cap > 0 && len(ts) >= cap {
		// 已达封顶：丢弃最旧一条再追加，保证锁定期随时间滑动解除
		ts = ts[1:]
	}
	l.entries[key] = append(ts, now)
}

func (l *slidingWindowLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *slidingWindowLimiter) count(key string, window time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pruneLocked(key, l.now().Add(-window)))
}

func (l *slidingWindowLimiter) keys() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.entries))
	for k := range l.entries {
		out = append(out, k)
	}
	return out
}

// ---------------------------------------------------------------------------
// 上传频率限制（按用户，多窗口）
// ---------------------------------------------------------------------------

var uploadLimiter = newSlidingWindowLimiter()

type rateWindow struct {
	name   string
	limit  uint
	window time.Duration
}

func uploadWindows(cfg *GroupConfig) []rateWindow {
	if cfg == nil {
		return nil
	}
	return []rateWindow{
		{"per_minute", cfg.LimitPerMinute, time.Minute},
		{"per_hour", cfg.LimitPerHour, time.Hour},
		{"per_day", cfg.LimitPerDay, 24 * time.Hour},
		{"per_week", cfg.LimitPerWeek, 7 * 24 * time.Hour},
		{"per_month", cfg.LimitPerMonth, 30 * 24 * time.Hour},
	}
}

func uploadKey(userID uint, windowName string) string {
	return fmt.Sprintf("upload:%d:%s", userID, windowName)
}

// CheckRateLimit 检查并记录一次上传。任一窗口达到上限即拒绝（不记录本次）。
// 策略中某窗口 limit==0 表示该窗口不限（兼容旧策略默认值）。
func CheckRateLimit(userID uint, groupConfig *GroupConfig) error {
	windows := uploadWindows(groupConfig)
	// 先全部检查，避免某个窗口拒绝时其他窗口已计数
	for _, w := range windows {
		if blocked, retry := uploadLimiter.check(uploadKey(userID, w.name), int(w.limit), w.window); blocked {
			return fmt.Errorf("上传频率超限（%s 上限 %d），请 %d 秒后重试", w.name, w.limit, int(retry.Seconds())+1)
		}
	}
	for _, w := range windows {
		if w.limit > 0 {
			uploadLimiter.record(uploadKey(userID, w.name), w.window, int(w.limit))
		}
	}
	return nil
}

// GetRateLimitInfo 返回各窗口当前计数与限额。
func GetRateLimitInfo(userID uint, groupConfig *GroupConfig) map[string]interface{} {
	if groupConfig == nil {
		groupConfig = &GroupConfig{}
	}
	enabled := false
	info := map[string]interface{}{}
	for _, w := range uploadWindows(groupConfig) {
		if w.limit > 0 {
			enabled = true
		}
		info[w.name] = map[string]interface{}{
			"current": uint(uploadLimiter.count(uploadKey(userID, w.name), w.window)),
			"limit":   w.limit,
		}
	}
	info["enabled"] = enabled
	if enabled {
		info["message"] = "上传频率限制已启用"
	} else {
		info["message"] = "上传频率限制未配置（各窗口上限为 0）"
	}
	return info
}

// ResetRateLimit 清除某用户的上传限流计数。
func ResetRateLimit(userID uint) error {
	for _, name := range []string{"per_minute", "per_hour", "per_day", "per_week", "per_month"} {
		uploadLimiter.reset(uploadKey(userID, name))
	}
	return nil
}

// GetRateLimitStats 返回限流器统计。
func GetRateLimitStats() map[string]interface{} {
	keys := uploadLimiter.keys()
	return map[string]interface{}{
		"enabled":    true,
		"total_keys": len(keys),
		"keys":       keys,
	}
}

// ---------------------------------------------------------------------------
// 登录 / 分享密码失败限流
//
// 规则：同一 key（IP+账号）在 5 分钟内失败 5 次后锁定，
// 锁定期随最早一次失败滑出窗口而解除；成功登录清零。
// 另对纯 IP 维度设更高阈值，防密码喷洒（同一 IP 试多个账号）。
// ---------------------------------------------------------------------------

const (
	AuthFailureLimit     = 5
	AuthIPFailureLimit   = 20
	AuthFailureWindow    = 5 * time.Minute
	authFailureRecordCap = 64
)

var authLimiter = newSlidingWindowLimiter()

func authAccountKey(ip, account string) string { return "auth:" + ip + "|" + account }
func authIPKey(ip string) string               { return "auth-ip:" + ip }

// CheckAuthRateLimit 检查该 IP+账号当前是否被锁定。
// 返回 (是否锁定, 建议等待时长)。
func CheckAuthRateLimit(ip, account string) (bool, time.Duration) {
	if blocked, retry := authLimiter.check(authAccountKey(ip, account), AuthFailureLimit, AuthFailureWindow); blocked {
		return true, retry
	}
	if blocked, retry := authLimiter.check(authIPKey(ip), AuthIPFailureLimit, AuthFailureWindow); blocked {
		return true, retry
	}
	return false, 0
}

// RecordAuthFailure 记录一次认证失败（账号维度 + IP 维度）。
func RecordAuthFailure(ip, account string) {
	authLimiter.record(authAccountKey(ip, account), AuthFailureWindow, authFailureRecordCap)
	authLimiter.record(authIPKey(ip), AuthFailureWindow, authFailureRecordCap)
}

// RecordAuthSuccess 成功后清零账号维度计数（IP 维度保留，防喷洒后洗白）。
func RecordAuthSuccess(ip, account string) {
	authLimiter.reset(authAccountKey(ip, account))
}
