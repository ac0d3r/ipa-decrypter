package services

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ac0d3r/ipa-decrypter/internal/ipatool"
	"github.com/ac0d3r/ipa-decrypter/internal/itunes"
	"github.com/ac0d3r/ipa-decrypter/internal/logger"
)

var versionLog = logger.WithComponent("version")

const (
	versionPageSize   = 5
	versionIDCacheTTL = 30 * time.Minute
	// metadataConcurrency bounds concurrent ipatool metadata calls per page.
	metadataConcurrency = 4
)

type VersionService struct {
	accounts *AccountService
	idCache  sync.Map // versionCacheKey -> cachedVersionIDs
}

// cachedVersionIDs is immutable once stored.
type cachedVersionIDs struct {
	ids     []string
	expires time.Time
}

func NewVersionService(accounts *AccountService) *VersionService {
	return &VersionService{accounts: accounts}
}

type AppVersion struct {
	ExternalVersionID string `json:"external_version_id"`
	DisplayVersion    string `json:"display_version,omitempty"`
	ReleaseDate       string `json:"release_date,omitempty"`
}

type VersionPage struct {
	Versions []AppVersion `json:"versions"`
	Total    int          `json:"total"`
	Offset   int          `json:"offset"`
	Limit    int          `json:"limit"`
	HasMore  bool         `json:"has_more"`
}

// ListPage lists an app's versions newest first, fetching metadata only for
// the requested page.
func (s *VersionService) ListPage(ctx context.Context, bundleID, region string, appID int64, offset, limit int) (VersionPage, error) {
	bundleID = strings.TrimSpace(bundleID)
	region = strings.ToLower(strings.TrimSpace(region))
	if bundleID == "" && appID <= 0 {
		return VersionPage{}, errors.New("bundle_id or app_id required")
	}
	if region == "" {
		return VersionPage{}, errors.New("region required")
	}
	offset = max(offset, 0)
	if limit <= 0 || limit > versionPageSize {
		limit = versionPageSize
	}

	acc, err := s.accounts.pickLoggedIn(region, false)
	if err != nil {
		return VersionPage{}, err
	}
	if appID <= 0 {
		appID = lookupAppID(ctx, bundleID, region)
	}
	ids, err := s.versionIDs(acc.HomeDir, bundleID, region, appID)
	if err != nil {
		return VersionPage{}, err
	}

	page := VersionPage{Versions: []AppVersion{}, Total: len(ids), Offset: offset, Limit: limit}
	if offset >= len(ids) {
		return page, nil
	}
	end := min(offset+limit, len(ids))
	page.Versions = s.fetchMetadata(acc.HomeDir, bundleID, appID, ids[offset:end])
	page.HasMore = end < len(ids)

	versionLog.WithFields(map[string]any{
		"bundle_id": bundleID,
		"offset":    offset,
		"limit":     limit,
		"total":     page.Total,
		"count":     len(page.Versions),
	}).Info("versions page listed")
	return page, nil
}

// versionIDs returns the app's external version IDs, newest first. The
// result is shared with the cache and must not be modified.
func (s *VersionService) versionIDs(home, bundleID, region string, appID int64) ([]string, error) {
	key := versionCacheKey(bundleID, region, appID)
	if v, ok := s.idCache.Load(key); ok {
		if entry := v.(cachedVersionIDs); time.Now().Before(entry.expires) {
			return entry.ids, nil
		}
		s.idCache.Delete(key)
	}

	versionLog.WithFields(map[string]any{
		"bundle_id": bundleID,
		"region":    region,
		"app_id":    appID,
	}).Info("listing version ids")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	ids, err := s.listVersionIDs(ctx, home, bundleID, appID)
	if err != nil && looksLikeLicenseRequired(err.Error()) {
		if err := s.acquireLicense(ctx, home, bundleID); err != nil {
			return nil, err
		}
		ids, err = s.listVersionIDs(ctx, home, bundleID, appID)
	}
	if err != nil {
		return nil, err
	}
	sortVersionIDsDesc(ids)
	s.idCache.Store(key, cachedVersionIDs{ids: ids, expires: time.Now().Add(versionIDCacheTTL)})
	return ids, nil
}

func (s *VersionService) listVersionIDs(ctx context.Context, home, bundleID string, appID int64) ([]string, error) {
	res, err := s.accounts.runner.ListVersions(ctx, home, bundleID, appID)
	if err == nil && res.ExitCode == 0 {
		log, ok := ipatool.LastSuccessLog(res.Stdout)
		if !ok {
			return nil, errors.New("list-versions: no success log in output")
		}
		return ipatool.StringSliceField(log, "externalVersionIdentifiers"), nil
	}
	msg := ipatool.ResultMessage(res, err)
	log := versionLog.WithFields(map[string]any{"bundle_id": bundleID, "app_id": appID})
	switch {
	case looksLikeLicenseRequired(msg):
		log.Info("license required for list-versions")
		return nil, errors.New("license is required")
	case looksLikeAppleUnknownError(msg):
		log.WithField("error", msg).Warn("list-versions unavailable for app")
		return []string{}, nil
	default:
		log.WithField("error", msg).Error("list-versions failed")
		return nil, fmt.Errorf("list-versions failed: %s", msg)
	}
}

func (s *VersionService) acquireLicense(ctx context.Context, home, bundleID string) error {
	if bundleID == "" {
		return errors.New("license is required (bundle id missing for purchase)")
	}
	log := versionLog.WithField("bundle_id", bundleID)
	log.Info("acquiring app license")
	res, err := s.accounts.runner.Purchase(ctx, home, bundleID)
	if err == nil && res.ExitCode == 0 {
		return nil
	}
	msg := ipatool.ResultMessage(res, err)
	switch {
	case looksLikeLicenseAlreadyOwned(msg):
		return nil
	case looksLikeAppleHTTP204(msg):
		log.Info("purchase returned HTTP 204, treating as success")
		return nil
	}
	log.WithField("error", msg).Warn("purchase failed")
	if msg == "" {
		msg = fmt.Sprintf("exit code %d (no output from ipatool)", res.ExitCode)
	}
	if looksLikeAppleUnknownError(msg) {
		return fmt.Errorf("purchase failed: Apple returned an unknown error (often paid apps, region mismatch, or Apple-owned apps): %s", msg)
	}
	return fmt.Errorf("license is required: purchase failed: %s", msg)
}

// lookupAppID resolves a bundle ID to its App Store ID, or 0 if unknown.
func lookupAppID(ctx context.Context, bundleID, region string) int64 {
	if bundleID == "" {
		return 0
	}
	results, err := itunes.Lookup(ctx, bundleID, region)
	if err != nil || len(results) == 0 {
		return 0
	}
	return results[0].AppID
}

// fetchMetadata fills in display version and release date for ids. A
// failed lookup leaves those fields empty rather than failing the page.
func (s *VersionService) fetchMetadata(home, bundleID string, appID int64, ids []string) []AppVersion {
	out := make([]AppVersion, len(ids))
	sem := make(chan struct{}, metadataConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		out[i].ExternalVersionID = id
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := s.accounts.runner.GetVersionMetadata(ctx, home, bundleID, appID, id)
			if err != nil || res.ExitCode != 0 {
				return
			}
			if log, ok := ipatool.LastSuccessLog(res.Stdout); ok {
				out[i].DisplayVersion = ipatool.StringField(log, "displayVersion")
				out[i].ReleaseDate = ipatool.StringField(log, "releaseDate")
			}
		})
	}
	wg.Wait()
	return out
}

func versionCacheKey(bundleID, region string, appID int64) string {
	if bundleID != "" {
		return region + "|" + bundleID
	}
	return fmt.Sprintf("%s|app:%d", region, appID)
}

// sortVersionIDsDesc sorts numeric version IDs in descending order without
// parsing them: for unsigned integers without leading zeros, a longer string
// is a larger number and equal lengths compare lexically.
func sortVersionIDsDesc(ids []string) {
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(b, a))
	})
}
