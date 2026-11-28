package workers

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestTunerFindsPlateauAndRecovers(t *testing.T) {
	tuner := tuner{target: 8, limit: 18}
	// Capacity saturates at six workers, then the bottleneck clears.
	for range 24 {
		tuner.adjust(float64(min(6, tuner.target)) * 100)
		if tuner.target < 1 || tuner.target > 18 {
			t.Fatalf("target outside budget: %d", tuner.target)
		}
	}
	if tuner.target < 5 || tuner.target > 9 {
		t.Fatalf("expected near plateau, got %d", tuner.target)
	}
	for range 24 {
		tuner.adjust(float64(tuner.target) * 100)
		if tuner.target == 18 {
			return
		}
	}
	t.Fatal("did not expand after bottleneck cleared")
}

func TestMapOrderAndFixedLimit(t *testing.T) {
	p := Configure(3, 16)
	started := make(chan struct{}, 12)
	release := make(chan struct{})
	items := []int{5, 4, 3, 2, 1, 0}
	var active atomic.Int32
	result := make(chan []int)
	go func() {
		result <- Map(items, p, func(v int) int {
			n := active.Add(1)
			if n > 3 {
				t.Errorf("fixed pool admitted %d concurrent tasks", n)
			}
			started <- struct{}{}
			<-release
			active.Add(-1)
			return v * 2
		})
	}()
	for range 3 {
		<-started
	}
	close(release)
	if got := <-result; !slices.Equal(got, []int{10, 8, 6, 4, 2, 0}) {
		t.Fatalf("results %v", got)
	}
}

func TestCancelStopsAdmission(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if n := Run(ctx, 100, Configure(1, 8), func(int) { cancel() }); n != 1 {
		t.Fatalf("started %d tasks", n)
	}
	if n := Run(ctx, 100, Configure(0, 8), func(int) { t.Fatal("unexpected task") }); n != 0 {
		t.Fatalf("started %d tasks after cancellation", n)
	}
}

func BenchmarkWaitingTasks(b *testing.B) {
	// A reproducible I/O wait, without depending on external VPN endpoints.
	for _, p := range []Policy{Configure(32, ProviderLimit), Configure(0, ProviderLimit)} {
		b.Run(p.String(), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				Run(context.Background(), 12000, p, func(int) { time.Sleep(4 * time.Millisecond) })
			}
		})
	}
}

func TestRunResizesDuringWork(t *testing.T) {
	previous := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(previous)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		capacity := make(chan struct{}, 4)
		var active atomic.Int32
		var earlyPeak, latePeak int32
		var mu sync.Mutex
		visits := make([]int, 8000)
		Run(context.Background(), len(visits), Policy{Limit: 24, Adaptive: true}, func(i int) {
			elapsed := time.Since(start)
			n := active.Add(1)
			mu.Lock()
			switch {
			case elapsed < 2*time.Second:
				earlyPeak = max(earlyPeak, n)
			case elapsed > 6*time.Second:
				latePeak = max(latePeak, n)
			}
			mu.Unlock()
			if elapsed >= 2*time.Second {
				capacity <- struct{}{}
				defer func() { <-capacity }()
			}
			time.Sleep(10 * time.Millisecond)
			visits[i]++
			active.Add(-1)
		})
		if earlyPeak != 24 || latePeak >= earlyPeak || latePeak < 4 {
			t.Fatalf("peak without bottleneck %d, with bottleneck %d", earlyPeak, latePeak)
		}
		for i, count := range visits {
			if count != 1 {
				t.Fatalf("task %d ran %d times", i, count)
			}
		}
	})
}
