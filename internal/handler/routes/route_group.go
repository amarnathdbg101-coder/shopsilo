package routes

import (
	"net/http"
	"strings"

	"github.com/amarnathdbg101-coder/gox/mwx"
)

type routeGroup struct {
	mux         *http.ServeMux
	prefix      string
	middlewares []mwx.Middleware
}

func newRouteGroup() *routeGroup {
	return &routeGroup{mux: http.NewServeMux()}
}

func (g *routeGroup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mux.ServeHTTP(w, r)
}

func (g *routeGroup) Use(middlewares ...mwx.Middleware) {
	g.middlewares = append(g.middlewares, middlewares...)
}

func (g *routeGroup) With(middlewares ...mwx.Middleware) *routeGroup {
	child := g.clone()
	child.Use(middlewares...)
	return child
}

func (g *routeGroup) Group(register func(*routeGroup)) {
	register(g.clone())
}

func (g *routeGroup) Route(prefix string, register func(*routeGroup)) {
	child := g.clone()
	child.prefix = joinRoutePath(g.prefix, prefix)
	register(child)
}

func (g *routeGroup) Get(pattern string, handler http.HandlerFunc) {
	g.handle(http.MethodGet, pattern, handler)
}

func (g *routeGroup) Post(pattern string, handler http.HandlerFunc) {
	g.handle(http.MethodPost, pattern, handler)
}

func (g *routeGroup) Put(pattern string, handler http.HandlerFunc) {
	g.handle(http.MethodPut, pattern, handler)
}

func (g *routeGroup) Patch(pattern string, handler http.HandlerFunc) {
	g.handle(http.MethodPatch, pattern, handler)
}

func (g *routeGroup) Delete(pattern string, handler http.HandlerFunc) {
	g.handle(http.MethodDelete, pattern, handler)
}

func (g *routeGroup) handle(method, pattern string, handler http.Handler) {
	pattern = joinRoutePath(g.prefix, pattern)
	pattern = strings.ReplaceAll(pattern, "/*", "/{path...}")
	g.mux.Handle(method+" "+pattern, mwx.Use(g.middlewares...)(handler))
}

func (g *routeGroup) clone() *routeGroup {
	return &routeGroup{
		mux:         g.mux,
		prefix:      g.prefix,
		middlewares: append([]mwx.Middleware(nil), g.middlewares...),
	}
}

func joinRoutePath(prefix, pattern string) string {
	if prefix == "" {
		return "/" + strings.TrimLeft(pattern, "/")
	}
	return strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(pattern, "/")
}
