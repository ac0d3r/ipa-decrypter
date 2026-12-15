package api

import (
	"cmp"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/itunes"
	"github.com/ac0d3r/ipa-decrypter/internal/services"
	"github.com/gin-gonic/gin"
)

func (s *Server) registerPublicRoutes(r gin.IRouter) {
	v1 := r.Group("/api/v1")
	v1.GET("/queue", s.handleQueue)
	v1.GET("/cache", s.handleCache)
	v1.GET("/cache/by-bundle", s.handleCacheByBundle)
	v1.GET("/regions", s.handleRegions)
	v1.GET("/search", s.handleSearch)

	authed := v1.Group("", s.requireAuth())
	authed.GET("/versions", s.handleVersions)
	authed.POST("/request", s.handleRequest)
	authed.GET("/tasks/:id", s.handleTask)
	authed.GET("/tasks/:id/file", s.handleTaskFile)
}

func (s *Server) handleSearch(c *gin.Context) {
	region := c.Query("region")
	bundleID := strings.TrimSpace(c.Query("bundle_id"))
	q := strings.TrimSpace(c.Query("q"))

	var (
		results []itunes.AppResult
		err     error
	)
	switch {
	case bundleID != "":
		results, err = itunes.Lookup(c.Request.Context(), bundleID, region)
	case q != "":
		limit, _ := strconv.Atoi(c.Query("limit"))
		results, err = itunes.Search(c.Request.Context(), q, region, limit)
	default:
		writeErr(c, errStatus(http.StatusBadRequest, "bundle_id or q required"))
		return
	}
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}

func (s *Server) handleRegions(c *gin.Context) {
	regions, err := s.Tasks.Regions()
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"regions": regions})
}

func (s *Server) handleVersions(c *gin.Context) {
	bundleID := c.Query("bundle_id")
	region := c.Query("region")
	appID, _ := strconv.ParseInt(c.Query("app_id"), 10, 64)
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	page, err := s.Versions.ListPage(c.Request.Context(), bundleID, region, appID, offset, limit)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func (s *Server) handleRequest(c *gin.Context) {
	var in services.TaskRequestInput
	if err := c.ShouldBindJSON(&in); err != nil {
		writeErr(c, err)
		return
	}
	t, err := s.Tasks.Request(in)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, taskDetail(&t))
}

func (s *Server) handleQueue(c *gin.Context) {
	q, err := s.Tasks.Queue()
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"queue": taskSummaries(q)})
}

// handleCache lists the most recently completed tasks.
func (s *Server) handleCache(c *gin.Context) {
	items, err := s.Tasks.Cache(20)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"cache": taskSummaries(items)})
}

// handleCacheByBundle groups completed tasks for the comma-separated
// bundle_ids by bundle ID.
func (s *Server) handleCacheByBundle(c *gin.Context) {
	var ids []string
	for id := range strings.SplitSeq(c.Query("bundle_ids"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	byBundle, err := s.Tasks.CachedByBundles(strings.TrimSpace(c.Query("region")), ids)
	if err != nil {
		writeErr(c, err)
		return
	}
	out := make(map[string][]taskJSON, len(byBundle))
	for id, tasks := range byBundle {
		out[id] = taskSummaries(tasks)
	}
	c.JSON(http.StatusOK, gin.H{"by_bundle": out})
}

func (s *Server) handleTask(c *gin.Context) {
	t, err := s.Tasks.Get(c.Param("id"))
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, taskDetail(&t))
}

func (s *Server) handleTaskFile(c *gin.Context) {
	t, err := s.Tasks.Get(c.Param("id"))
	if err != nil {
		writeErr(c, err)
		return
	}
	if t.Status != db.TaskCompleted || t.OutputPath == "" {
		writeErr(c, errStatus(http.StatusConflict, "task not ready"))
		return
	}
	if _, err := os.Stat(t.OutputPath); err != nil {
		writeErr(c, errStatus(http.StatusNotFound, "file not found"))
		return
	}
	c.FileAttachment(t.OutputPath, downloadName(&t))
}

// downloadName is "<bundle id>_<version>.ipa", so versions of one app do
// not overwrite each other.
func downloadName(t *db.Task) string {
	if v := cmp.Or(t.DisplayVersion, t.ExternalVersionID); v != "" {
		return t.BundleID + "_" + v + ".ipa"
	}
	return t.BundleID + ".ipa"
}

// taskJSON is the API shape of a task. It leaves out server paths and the
// account ID; Logs is only filled for single-task responses.
type taskJSON struct {
	ID                string    `json:"id"`
	BundleID          string    `json:"bundle_id"`
	AppName           string    `json:"app_name"`
	Region            string    `json:"region"`
	ExternalVersionID string    `json:"external_version_id,omitempty"`
	DisplayVersion    string    `json:"display_version,omitempty"`
	IconURL           string    `json:"icon_url,omitempty"`
	SizeBytes         int64     `json:"size_bytes,omitempty"`
	Status            string    `json:"status"`
	Error             string    `json:"error,omitempty"`
	Logs              []string  `json:"logs,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func taskSummary(t *db.Task) taskJSON {
	return taskJSON{
		ID:                t.ID,
		BundleID:          t.BundleID,
		AppName:           t.AppName,
		Region:            t.Region,
		ExternalVersionID: t.ExternalVersionID,
		DisplayVersion:    t.DisplayVersion,
		IconURL:           t.IconURL,
		SizeBytes:         t.SizeBytes,
		Status:            t.Status,
		Error:             t.Error,
		CreatedAt:         t.CreatedAt,
		UpdatedAt:         t.UpdatedAt,
	}
}

func taskDetail(t *db.Task) taskJSON {
	v := taskSummary(t)
	v.Logs = t.Logs
	return v
}

func taskSummaries(tasks []db.Task) []taskJSON {
	out := make([]taskJSON, 0, len(tasks))
	for i := range tasks {
		out = append(out, taskSummary(&tasks[i]))
	}
	return out
}
