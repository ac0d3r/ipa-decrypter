// Package itunes queries the public iTunes Search API.
package itunes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type AppResult struct {
	BundleID  string  `json:"bundle_id"`
	Name      string  `json:"name"`
	IconURL   string  `json:"icon_url"`
	Version   string  `json:"version"`
	Seller    string  `json:"seller"`
	Price     float64 `json:"price"`
	AppID     int64   `json:"app_id"`
	SizeBytes int64   `json:"size_bytes"`
}

type lookupResponse struct {
	Results []struct {
		TrackID       int64     `json:"trackId"`
		TrackName     string    `json:"trackName"`
		BundleID      string    `json:"bundleId"`
		ArtworkURL100 string    `json:"artworkUrl100"`
		Version       string    `json:"version"`
		SellerName    string    `json:"sellerName"`
		Price         float64   `json:"price"`
		FileSizeBytes flexInt64 `json:"fileSizeBytes"`
	} `json:"results"`
}

// flexInt64 accepts a JSON number or a numeric string (the API returns
// fileSizeBytes as a string). Unparsable values decode as 0 rather than
// failing the whole response.
type flexInt64 int64

func (n *flexInt64) UnmarshalJSON(b []byte) error {
	v, _ := strconv.ParseInt(strings.TrimSpace(strings.Trim(string(b), `"`)), 10, 64)
	*n = flexInt64(v)
	return nil
}

var client = &http.Client{Timeout: 15 * time.Second}

const baseURL = "https://itunes.apple.com"

func Lookup(ctx context.Context, bundleID, country string) ([]AppResult, error) {
	bundleID = strings.TrimSpace(bundleID)
	if bundleID == "" {
		return nil, errors.New("bundle id required")
	}
	q := url.Values{"bundleId": {bundleID}, "country": {normalizeCountry(country)}}
	return fetch(ctx, "/lookup", q)
}

func Search(ctx context.Context, term, country string, limit int) ([]AppResult, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, errors.New("search term required")
	}
	if limit <= 0 {
		limit = 15
	}
	q := url.Values{
		"term":    {term},
		"entity":  {"software"},
		"country": {normalizeCountry(country)},
		"limit":   {strconv.Itoa(limit)},
	}
	return fetch(ctx, "/search", q)
}

func normalizeCountry(country string) string {
	if country = strings.ToLower(strings.TrimSpace(country)); country != "" {
		return country
	}
	return "us"
}

func fetch(ctx context.Context, path string, q url.Values) ([]AppResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("itunes status %d", resp.StatusCode)
	}
	var raw lookupResponse
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	out := make([]AppResult, 0, len(raw.Results))
	for i := range raw.Results {
		r := &raw.Results[i]
		out = append(out, AppResult{
			BundleID:  r.BundleID,
			Name:      r.TrackName,
			IconURL:   strings.Replace(r.ArtworkURL100, "100x100bb", "512x512bb", 1),
			Version:   r.Version,
			Seller:    r.SellerName,
			Price:     r.Price,
			AppID:     r.TrackID,
			SizeBytes: int64(r.FileSizeBytes),
		})
	}
	return out, nil
}
