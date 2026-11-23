package config

import (
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func valid() map[string]string {
	return map[string]string{
		"SHIM_API_KEY":  "0123456789abcdef0123",
		"HYDRA_URL":     "http://hydra:5076/",
		"HYDRA_API_KEY": "hydrakey",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(valid()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != DefaultListen || cfg.IndexerName != DefaultIndexerName {
		t.Errorf("defaults not applied: %+v", cfg)
	}
	if got := cfg.HydraURL.String(); got != "http://hydra:5076" {
		t.Errorf("HydraURL = %q, want trailing slash trimmed", got)
	}
	if cfg.SearchTimeout != DefaultSearchTimeout || cfg.DownloadTimeout != DefaultDownloadTimeout {
		t.Errorf("timeouts = %v/%v", cfg.SearchTimeout, cfg.DownloadTimeout)
	}
	if cfg.LogLevel != slog.LevelInfo || cfg.PublicURL != nil || cfg.HydraIndexers != nil || cfg.RSSCategories != nil {
		t.Errorf("unexpected optional values: %+v", cfg)
	}
}

func TestLoadOptional(t *testing.T) {
	v := valid()
	v["HYDRA_URL"] = "https://example.org/hydra/"
	v["HYDRA_INDEXERS"] = " NZBgeek, ,DrunkenSlug "
	v["SHIM_PUBLIC_URL"] = "http://shim:9696"
	v["SEARCH_TIMEOUT"] = "90s"
	v["LOG_LEVEL"] = "debug"
	v["SHIM_RSS_CATEGORIES"] = " 3130, ,3030,3130 "
	cfg, err := Load(env(v))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := strings.Join(cfg.HydraIndexers, "|"); got != "NZBgeek|DrunkenSlug" {
		t.Errorf("HydraIndexers = %q", got)
	}
	if cfg.HydraURL.Path != "/hydra" {
		t.Errorf("HydraURL.Path = %q", cfg.HydraURL.Path)
	}
	if cfg.PublicURL == nil || cfg.PublicURL.Host != "shim:9696" {
		t.Errorf("PublicURL = %v", cfg.PublicURL)
	}
	if !reflect.DeepEqual(cfg.RSSCategories, []int{3130, 3030}) {
		t.Errorf("RSSCategories = %v, want [3130 3030]", cfg.RSSCategories)
	}
	if cfg.SearchTimeout != 90*time.Second || cfg.LogLevel != slog.LevelDebug {
		t.Errorf("SearchTimeout/LogLevel = %v/%v", cfg.SearchTimeout, cfg.LogLevel)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]struct {
		set  map[string]string
		want string
	}{
		"missing all":       {map[string]string{"SHIM_API_KEY": "", "HYDRA_URL": "", "HYDRA_API_KEY": ""}, "SHIM_API_KEY is required"},
		"short key":         {map[string]string{"SHIM_API_KEY": "short"}, "at least 16"},
		"bad scheme":        {map[string]string{"HYDRA_URL": "ftp://hydra"}, "HYDRA_URL"},
		"relative":          {map[string]string{"HYDRA_URL": "hydra:5076"}, "HYDRA_URL"},
		"query":             {map[string]string{"HYDRA_URL": "http://hydra/?a=b"}, "query"},
		"bad duration":      {map[string]string{"SEARCH_TIMEOUT": "soon"}, "SEARCH_TIMEOUT"},
		"negative":          {map[string]string{"DOWNLOAD_TIMEOUT": "-1s"}, "positive"},
		"bad level":         {map[string]string{"LOG_LEVEL": "loud"}, "LOG_LEVEL"},
		"bad public url":    {map[string]string{"SHIM_PUBLIC_URL": "shim"}, "SHIM_PUBLIC_URL"},
		"bad rss category":  {map[string]string{"SHIM_RSS_CATEGORIES": "3030,audio"}, "SHIM_RSS_CATEGORIES"},
		"zero rss category": {map[string]string{"SHIM_RSS_CATEGORIES": "0"}, "positive category ID"},
		"missing hydrakey":  {map[string]string{"HYDRA_API_KEY": ""}, "HYDRA_API_KEY is required"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			v := valid()
			for k, val := range tc.set {
				v[k] = val
			}
			_, err := Load(env(v))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}
