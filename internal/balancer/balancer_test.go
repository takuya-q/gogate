package balancer

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestRoundRobin_Distribution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rr := NewRoundRobinWithInterval(ctx, []string{
		"http://127.0.0.1:9001",
		"http://127.0.0.1:9002",
		"http://127.0.0.1:9003",
	}, time.Hour)

	counts := make(map[string]int)
	for i := 0; i < 6; i++ {
		got := rr.Next()
		counts[got]++
	}
	for _, u := range []string{"http://127.0.0.1:9001", "http://127.0.0.1:9002", "http://127.0.0.1:9003"} {
		if counts[u] != 2 {
			t.Fatalf("expected backend %s to be picked 2 times, got %d", u, counts[u])
		}
	}

	// Mark one backend down and verify it is skipped.
	rr.backends[1].SetAlive(false)
	for i := 0; i < 6; i++ {
		if got := rr.Next(); got == "http://127.0.0.1:9002" {
			t.Fatalf("expected dead backend to be skipped, got %s", got)
		}
	}

	// Mark all backends down and verify empty string is returned.
	for _, b := range rr.backends {
		b.SetAlive(false)
	}
	if got := rr.Next(); got != "" {
		t.Fatalf("expected empty backend URL when all are down, got %q", got)
	}
}

func TestRoundRobin_ConcurrentNext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rr := NewRoundRobinWithInterval(ctx, []string{
		"http://127.0.0.1:9001",
		"http://127.0.0.1:9002",
	}, time.Hour)

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if rr.Next() == "" {
					t.Error("unexpected empty backend URL")
				}
			}
		}()
	}
	wg.Wait()
}

func TestRoundRobin_HealthCheckLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start listener: %v", err)
	}
	addr := "http://" + ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rr := NewRoundRobinWithInterval(ctx, []string{addr}, 25*time.Millisecond)
	if !rr.backends[0].IsAlive() {
		t.Fatal("expected backend to start alive")
	}

	// Close listener so the health check marks the backend down.
	if err := ln.Close(); err != nil {
		t.Fatalf("failed to close listener: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !rr.backends[0].IsAlive() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rr.backends[0].IsAlive() {
		t.Fatal("expected health check to mark closed backend as down")
	}
}
