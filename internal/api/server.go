package api

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ac0d3r/ipa-decrypter/internal/services"
	"github.com/gin-gonic/gin"
)

type Server struct {
	*services.Registry
	WebDir  string
	Version string // reported by /health
}

// Engine builds the HTTP handler: the JSON API plus the SPA in WebDir.
func (s *Server) Engine() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/health", s.handleHealth)

	s.registerPublicRoutes(r)
	s.registerAuthRoutes(r)

	admin := r.Group("/api/v1/admin", s.requireAdmin())
	s.registerAdminRoutes(admin)
	s.registerUserRoutes(admin)
	s.registerVoucherRoutes(admin)

	r.NoRoute(s.handleNoRoute)

	return r
}

func (s *Server) handleNoRoute(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/api/") {
		writeErr(c, errStatus(http.StatusNotFound, "not found"))
		return
	}
	if s.WebDir == "" {
		c.Status(http.StatusNotFound)
		return
	}
	// Serve the static file if it exists; otherwise fall back to the SPA
	// entry point. Clean on a rooted path removes any "..".
	file := filepath.Join(s.WebDir, filepath.FromSlash(path.Clean("/"+c.Request.URL.Path)))
	if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
		c.File(file)
		return
	}
	c.File(filepath.Join(s.WebDir, "index.html"))
}

func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "ipa-decrypter", "version": s.Version})
}
