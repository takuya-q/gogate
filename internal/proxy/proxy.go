package proxy

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"

	"github.com/takuya-q/gogate/internal/balancer"
	"github.com/takuya-q/gogate/internal/config"
)

type Gateway struct {
	routes    []config.Route
	balancers map[string]*balancer.RoundRobin
	proxies   map[string]*httputil.ReverseProxy
}

func NewGateway(ctx context.Context, cfg *config.Config) (*Gateway, error) {
	routes := make([]config.Route, len(cfg.Routes))
	copy(routes, cfg.Routes)
	sort.Slice(routes, func(i, j int) bool {
		return len(routes[i].Path) > len(routes[j].Path)
	})

	balancers := make(map[string]*balancer.RoundRobin, len(routes))
	proxies := make(map[string]*httputil.ReverseProxy)

	for _, route := range routes {
		for _, backendURLStr := range route.Backends {
			if backendURLStr == "" {
				return nil, fmt.Errorf("route %q contains empty backend URL", route.Path)
			}
			target, err := url.Parse(backendURLStr)
			if err != nil || target.Scheme == "" || target.Host == "" {
				return nil, fmt.Errorf("invalid backend URL %q for route %q", backendURLStr, route.Path)
			}
			if _, exists := proxies[backendURLStr]; !exists {
				proxies[backendURLStr] = newReverseProxy(target)
			}
		}
		balancers[route.Path] = balancer.NewRoundRobin(ctx, route.Backends)
	}

	return &Gateway{
		routes:    routes,
		balancers: balancers,
		proxies:   proxies,
	}, nil
}

func newReverseProxy(target *url.URL) *httputil.ReverseProxy {
	rp := httputil.NewSingleHostReverseProxy(target)
	defaultDirector := rp.Director
	rp.Director = func(req *http.Request) {
		defaultDirector(req)
		req.Host = target.Host
	}
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		slog.Error("Upstream proxy error", "path", r.URL.Path, "backend", target.String(), "error", err)
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
	}
	return rp
}

func matchRoute(reqPath, routePath string) bool {
	if routePath == "/" {
		return true
	}
	clean := strings.TrimRight(routePath, "/")
	if clean == "" {
		return false
	}
	return reqPath == clean || strings.HasPrefix(reqPath, clean+"/")
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var targetPath string
	for _, route := range g.routes {
		if matchRoute(r.URL.Path, route.Path) {
			targetPath = route.Path
			break
		}
	}
	if targetPath == "" {
		http.Error(w, "Route not found", http.StatusNotFound)
		return
	}

	routeBalancer, ok := g.balancers[targetPath]
	if !ok {
		http.Error(w, "Balancer not found", http.StatusInternalServerError)
		return
	}

	backendURLStr := routeBalancer.Next()
	if backendURLStr == "" {
		http.Error(w, "Bad Gateway: No backends", http.StatusBadGateway)
		return
	}

	rp, ok := g.proxies[backendURLStr]
	if !ok {
		slog.Error("Cached proxy not found", "backend", backendURLStr)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	slog.Info("Proxying request", "path", r.URL.Path, "backend", backendURLStr)
	rp.ServeHTTP(w, r)
}
