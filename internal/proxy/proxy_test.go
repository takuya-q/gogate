package proxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/takuya-q/gogate/internal/balancer"
	"github.com/takuya-q/gogate/internal/config"
)

func TestGateway_RoundRobinRouting(t *testing.T) {
	b1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "backend-1")
	}))
	defer b1.Close()

	b2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "backend-2")
	}))
	defer b2.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := &config.Config{
		Routes: []config.Route{
			{Path: "/api1", Backends: []string{b1.URL, b2.URL}},
		},
	}

	gw, err := NewGateway(ctx, cfg)
	if err != nil {
		t.Fatalf("NewGateway failed: %v", err)
	}

	hits := make(map[string]int)
	for i := 0; i < 4; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api1/hello", nil)
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		hits[rec.Body.String()]++
	}

	if hits["backend-1"] != 2 || hits["backend-2"] != 2 {
		t.Fatalf("expected balanced hits (2/2), got %v", hits)
	}
}

func TestGateway_RoutePrefixMatching(t *testing.T) {
	b1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "api1")
	}))
	defer b1.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := &config.Config{
		Routes: []config.Route{
			{Path: "/api1", Backends: []string{b1.URL}},
		},
	}

	gw, err := NewGateway(ctx, cfg)
	if err != nil {
		t.Fatalf("NewGateway failed: %v", err)
	}

	cases := []struct {
		path string
		want int
	}{
		{path: "/api1", want: http.StatusOK},
		{path: "/api1/items", want: http.StatusOK},
		{path: "/api100", want: http.StatusNotFound},
		{path: "/api2", want: http.StatusNotFound},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("path %q: expected %d, got %d", tc.path, tc.want, rec.Code)
		}
	}
}

func TestGateway_NoAliveBackends(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := &config.Config{
		Routes: []config.Route{
			{Path: "/api1", Backends: []string{"http://127.0.0.1:1"}},
		},
	}

	gw, err := NewGateway(ctx, cfg)
	if err != nil {
		t.Fatalf("NewGateway failed: %v", err)
	}

	gw.balancers["/api1"] = balancer.NewRoundRobinWithInterval(ctx, nil, 0)

	req := httptest.NewRequest(http.MethodGet, "/api1", nil)
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway, got %d", rec.Code)
	}
}
