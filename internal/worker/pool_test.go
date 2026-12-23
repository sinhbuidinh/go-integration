package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	var active, peak atomic.Int32
	pool, err := New(20, time.Second, func(ctx context.Context, j Job) error {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(time.Millisecond)
		if j.EventID%10 == 0 {
			return errors.New("sample failure")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	jobs := make([]Job, 1000)
	for i := range jobs {
		jobs[i].EventID = int64(i + 1)
	}
	start := time.Now()
	stats := pool.Run(t.Context(), jobs)
	t.Logf("%+v elapsed=%s", stats, time.Since(start))
	if stats.Submitted != 1000 || stats.Started != 1000 || stats.Succeeded != 900 || stats.Failed != 100 || stats.Peak > 20 || peak.Load() > 20 {
		t.Fatal(stats)
	}
}

func TestCancelFullQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 3)
	p, err := New(3, time.Minute, func(ctx context.Context, _ Job) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan Stats, 1)
	go func() { done <- p.Run(ctx, make([]Job, 1000)) }()
	deadline := time.After(2 * time.Second)
	for range 3 {
		select {
		case <-started:
		case <-deadline:
			t.Fatal("workers failed to start")
		}
	}
	cancel()
	select {
	case s := <-done:
		t.Logf("cancellation: %+v", s)
		if s.Started != 3 || s.Peak != 3 || s.Canceled != 3 || s.Submitted > 6 {
			t.Fatal(s)
		}
	case <-deadline:
		t.Fatal("blocked shutdown")
	}
	if s := p.Run(ctx, []Job{{}}); s != (Stats{}) {
		t.Fatal(s)
	}
}

func TestTimeoutAndDrain(t *testing.T) {
	p, err := New(1, 10*time.Millisecond, func(ctx context.Context, j Job) error {
		if j.EventID == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s := p.Run(t.Context(), []Job{{1}, {2}}); s.Failed != 1 || s.Succeeded != 1 || s.Peak != 1 {
		t.Fatal(s)
	}
	if s := p.Run(t.Context(), nil); s != (Stats{}) {
		t.Fatal(s)
	}
}

func BenchmarkPool(b *testing.B) {
	p, err := New(20, time.Second, func(context.Context, Job) error { return nil })
	if err != nil {
		b.Fatal(err)
	}
	jobs := make([]Job, 1000)
	for b.Loop() {
		if s := p.Run(b.Context(), jobs); s.Succeeded != 1000 || s.Peak > 20 {
			b.Fatal(s)
		}
	}
}
