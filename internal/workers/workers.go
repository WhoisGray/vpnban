// Package workers schedules independent, indexed tasks with bounded concurrency.
package workers

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"
)

const (
	FileLimit     = 80
	ProviderLimit = 64
)

type Policy struct {
	Limit    int
	Adaptive bool
}

func IsOpenWrt() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Stat("/etc/openwrt_release")
	return err == nil
}

func Configure(count, ceiling int) Policy {
	if count != 0 {
		return Policy{Limit: max(1, count)}
	}
	if IsOpenWrt() {
		ceiling = min(ceiling, max(4, min(16, runtime.GOMAXPROCS(0)*2)))
	}
	return Policy{Limit: ceiling, Adaptive: true}
}

func (p Policy) String() string {
	if p.Adaptive {
		return fmt.Sprintf("auto (max %d)", p.Limit)
	}
	return fmt.Sprint(p.Limit)
}

type tuner struct {
	target, limit int
	previous      int
	lastRate      float64
	trySmaller    bool
	hold          int
}

// Try a larger pool while throughput improves. After an unsuccessful increase,
// test whether fewer workers can sustain the same throughput.
func (t *tuner) adjust(rate float64) {
	old := t.target
	switch {
	case t.target > t.previous && t.previous > 0 && rate < t.lastRate*1.05:
		t.target = t.previous
		t.trySmaller = true
		t.previous = 0
		t.hold = 1
	case t.target < t.previous && rate < t.lastRate*0.95:
		t.target = t.previous
		t.trySmaller = false
		t.previous = 0
		t.hold = 2
	case t.hold > 0:
		t.hold--
	case (t.trySmaller || rate < t.lastRate*0.8) && old > 1:
		t.target = old - max(1, old/4)
		t.trySmaller = true
		t.previous = old
	case old == t.limit:
		t.trySmaller = true
		t.previous = 0
		t.hold = 2
	default:
		t.target = min(t.limit, old+max(1, old/2))
		t.trySmaller = false
		t.previous = old
	}
	t.lastRate = rate
}

// Run processes indices in [0,total). A worker retiring after a resize finishes
// its current task. On cancellation the return value counts the admitted prefix.
func Run(ctx context.Context, total int, p Policy, task func(int)) int {
	if total == 0 || ctx.Err() != nil {
		return 0
	}
	limit := min(total, max(1, p.Limit))
	target := limit
	if p.Adaptive {
		target = min(limit, max(2, min(32, runtime.GOMAXPROCS(0)*4)))
	}
	t := tuner{target: target, limit: limit}
	var mu sync.Mutex
	var wg sync.WaitGroup
	next, live, samples := 0, target, 0
	window := time.Now()
	var work func()
	work = func() {
		defer wg.Done()
		mu.Lock()
		for next < total && ctx.Err() == nil && live <= t.target {
			i := next
			next++
			mu.Unlock()
			task(i)
			mu.Lock()
			if !p.Adaptive || next == total {
				continue
			}
			samples++
			if samples < t.target {
				continue
			}
			now := time.Now()
			elapsed := now.Sub(window)
			if elapsed < 150*time.Millisecond {
				continue
			}
			t.adjust(float64(samples) / elapsed.Seconds())
			samples, window = 0, now
			add := min(t.target-live, total-next)
			if add > 0 {
				live += add
				wg.Add(add)
				for range add {
					go work()
				}
			}
		}
		live--
		mu.Unlock()
	}
	wg.Add(target)
	for range target {
		go work()
	}
	wg.Wait()
	return next
}

func Map[T, R any](items []T, p Policy, task func(T) R) []R {
	if len(items) == 0 {
		return nil
	}
	out := make([]R, len(items))
	Run(context.Background(), len(items), p, func(i int) { out[i] = task(items[i]) })
	return out
}
