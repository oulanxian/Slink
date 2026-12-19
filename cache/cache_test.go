package cache

import (
	"sync"
	"testing"
	"time"
)

func TestMemoryCacheExpiredConcurrent(t *testing.T) {
	c := NewMemoryCache()
	_ = c.Set("k", "v", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.Get("k")
			_ = c.Set("k2", "v2", time.Minute)
			_, _ = c.Get("k2")
		}()
	}
	wg.Wait()
	if _, err := c.Get("k"); err == nil {
		t.Fatal("expired key should miss")
	}
}
