// Package config reads and validates the shim's settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Defaults for optional settings.
const (
	DefaultListen          = ":9696"
	DefaultIndexerName     = "NZBHydra2"
	DefaultSearchTimeout   = 150 * time.Second // below ReadMeABook's 180 s search timeout
	DefaultDownloadTimeout = 50 * time.Second  // below ReadMeABook's 60 s download timeout
	minAPIKeyLength        = 16
)

// Config is the validated configuration.
type Config struct {
	// Listen is the address to listen on (SHIM_LISTEN), e.g. ":9696".
	Listen string
	// APIKey is the key ReadMeABook must present (SHIM_API_KEY). Entered in
	// ReadMeABook as the "Prowlarr API key".
	APIKey string
	// HydraURL is NZBHydra2's base URL (HYDRA_URL), without trailing slash.
	HydraURL *url.URL
	// HydraAPIKey is NZBHydra2's API key (HYDRA_API_KEY). Never sent anywhere but Hydra.
	HydraAPIKey string
	// HydraIndexers optionally restricts searches to these Hydra indexer names
	// (HYDRA_INDEXERS, comma-separated). Empty means all API-enabled indexers.
	HydraIndexers []string
	// RSSCategories optionally replaces the categories of RSS requests
	// (SHIM_RSS_CATEGORIES, comma-separated Newznab IDs). ReadMeABook's RSS
	// monitor always asks for 3030 and ignores the indexer's category
	// settings; set this (one shim per ReadMeABook instance) to feed it e.g.
	// 3130 instead. Nil means: use the categories ReadMeABook sends.
	RSSCategories []int
	// IndexerName is the name ReadMeABook shows for the virtual indexer (SHIM_INDEXER_NAME).
	IndexerName string
	// PublicURL optionally fixes the base of download links (SHIM_PUBLIC_URL).
	// Nil means: derive from each request's Host header.
	PublicURL *url.URL
	// SearchTimeout bounds one search against Hydra (SEARCH_TIMEOUT, Go duration).
	SearchTimeout time.Duration
	// DownloadTimeout bounds one NZB fetch from Hydra (DOWNLOAD_TIMEOUT, Go duration).
	DownloadTimeout time.Duration
	// LogLevel is debug, info, warn or error (LOG_LEVEL).
	LogLevel slog.Level
}

// Load builds a Config from getenv (normally os.Getenv). All problems are
// reported together.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }

	cfg := Config{
		Listen:          or(get("SHIM_LISTEN"), DefaultListen),
		APIKey:          get("SHIM_API_KEY"),
		HydraAPIKey:     get("HYDRA_API_KEY"),
		IndexerName:     or(get("SHIM_INDEXER_NAME"), DefaultIndexerName),
		SearchTimeout:   DefaultSearchTimeout,
		DownloadTimeout: DefaultDownloadTimeout,
		LogLevel:        slog.LevelInfo,
	}

	switch {
	case cfg.APIKey == "":
		errs = append(errs, errors.New("SHIM_API_KEY is required"))
	case len(cfg.APIKey) < minAPIKeyLength:
		errs = append(errs, fmt.Errorf("SHIM_API_KEY must be at least %d characters", minAPIKeyLength))
	}
	if cfg.HydraAPIKey == "" {
		errs = append(errs, errors.New("HYDRA_API_KEY is required"))
	}

	if raw := get("HYDRA_URL"); raw == "" {
		errs = append(errs, errors.New("HYDRA_URL is required"))
	} else if u, err := parseBaseURL(raw); err != nil {
		errs = append(errs, fmt.Errorf("HYDRA_URL: %w", err))
	} else {
		cfg.HydraURL = u
	}

	if raw := get("SHIM_PUBLIC_URL"); raw != "" {
		if u, err := parseBaseURL(raw); err != nil {
			errs = append(errs, fmt.Errorf("SHIM_PUBLIC_URL: %w", err))
		} else {
			cfg.PublicURL = u
		}
	}

	for _, name := range strings.Split(get("HYDRA_INDEXERS"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			cfg.HydraIndexers = append(cfg.HydraIndexers, name)
		}
	}

	if cats, err := categories(get("SHIM_RSS_CATEGORIES")); err != nil {
		errs = append(errs, fmt.Errorf("SHIM_RSS_CATEGORIES: %w", err))
	} else {
		cfg.RSSCategories = cats
	}

	if d, err := duration(get("SEARCH_TIMEOUT"), DefaultSearchTimeout); err != nil {
		errs = append(errs, fmt.Errorf("SEARCH_TIMEOUT: %w", err))
	} else {
		cfg.SearchTimeout = d
	}
	if d, err := duration(get("DOWNLOAD_TIMEOUT"), DefaultDownloadTimeout); err != nil {
		errs = append(errs, fmt.Errorf("DOWNLOAD_TIMEOUT: %w", err))
	} else {
		cfg.DownloadTimeout = d
	}

	if raw := get("LOG_LEVEL"); raw != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(raw)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL: %q is not debug, info, warn or error", raw))
		}
	}

	return cfg, errors.Join(errs...)
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// categories parses a comma-separated list of positive Newznab category IDs,
// skipping blanks and duplicates. An empty list gives nil.
func categories(raw string) ([]int, error) {
	var ids []int
	seen := map[int]bool{}
	for _, field := range strings.Split(raw, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		id, err := strconv.Atoi(field)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("%q is not a positive category ID like 3030", field)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func duration(raw string, fallback time.Duration) (time.Duration, error) {
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration like 90s or 2m", raw)
	}
	if d <= 0 {
		return 0, errors.New("must be positive")
	}
	return d, nil
}

// parseBaseURL accepts an absolute http(s) URL without query or fragment and
// returns it without a trailing slash.
func parseBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%q is not a valid URL", raw)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q must be an absolute http:// or https:// URL", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%q must not contain a query or fragment", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}
