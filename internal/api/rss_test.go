package api

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// parsedFeed is what RMAB reads from the feed: item.link, size, pubDate,
// guid, comments and prowlarrindexer's text.
type parsedFeed struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title    string  `xml:"title"`
			GUID     string  `xml:"guid"`
			Link     string  `xml:"link"`
			Comments *string `xml:"comments"`
			Size     string  `xml:"size"`
			PubDate  string  `xml:"pubDate"`
			Indexer  struct {
				ID   string `xml:"id,attr"`
				Text string `xml:",chardata"`
			} `xml:"prowlarrindexer"`
			Enclosure struct {
				URL    string `xml:"url,attr"`
				Length string `xml:"length,attr"`
				Type   string `xml:"type,attr"`
			} `xml:"enclosure"`
			Attrs []struct {
				Name  string `xml:"name,attr"`
				Value string `xml:"value,attr"`
			} `xml:"http://torznab.com/schemas/2015/feed attr"`
		} `xml:"item"`
	} `xml:"channel"`
}

func parseFeed(t *testing.T, rec *httptest.ResponseRecorder) parsedFeed {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/rss+xml; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if !strings.HasPrefix(rec.Body.String(), `<?xml version="1.0" encoding="UTF-8"?>`+"\n<rss ") {
		t.Errorf("feed does not start with the XML header: %.80q", rec.Body.String())
	}
	var feed parsedFeed
	if err := xml.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("feed is not valid XML: %v\n%s", err, rec.Body)
	}
	return feed
}

// TestRSSGolden pins the exact document for one release.
func TestRSSGolden(t *testing.T) {
	env := newEnv(t, &fakeHydra{releases: []model.Release{release("1", "Project Hail Mary")}}, "http://shim:9696")
	rec := serve(env.h.RSS, "/1/api?t=search&cat=3030&limit=100&extended=1&apikey=shimkey")
	want := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>NZBHydra2</title>
    <item>
      <title>Project Hail Mary</title>
      <guid>guid-1</guid>
      <prowlarrindexer id="1">NZBgeek</prowlarrindexer>
      <link>http://shim:9696/1/download?link=tok-1&amp;file=Project+Hail+Mary.nzb</link>
      <comments>http://hydra:5076/details/1</comments>
      <size>123456</size>
      <pubDate>Tue, 01 Sep 2026 10:30:00 +0000</pubDate>
      <enclosure url="http://shim:9696/1/download?link=tok-1&amp;file=Project+Hail+Mary.nzb" length="123456" type="application/x-nzb"></enclosure>
      <torznab:attr name="category" value="3030"></torznab:attr>
    </item>
  </channel>
</rss>`
	if got := rec.Body.String(); got != want {
		t.Errorf("feed\n got:\n%s\nwant:\n%s", got, want)
	}
	if want := []hydra.SearchRequest{{Categories: []int{3030}, Limit: 100}}; !reflect.DeepEqual(env.hydra.searches, want) {
		t.Errorf("searches %+v, want %+v", env.hydra.searches, want)
	}
}

func TestRSSRequest(t *testing.T) {
	tests := []struct {
		name     string
		override []int // Options.RSSCategories (SHIM_RSS_CATEGORIES)
		query    string
		want     hydra.SearchRequest
	}{
		{"rmab monitor", nil, "t=search&cat=3030&limit=100&extended=1", hydra.SearchRequest{Categories: []int{3030}, Limit: 100}},
		{"comma list", nil, "t=search&cat=3030,7020", hydra.SearchRequest{Categories: []int{3030, 7020}}},
		{"query ignored", nil, "t=search&q=ignored&cat=7020", hydra.SearchRequest{Categories: []int{7020}}},
		{"no parameters", nil, "", hydra.SearchRequest{}},
		{"empty override keeps cat", []int{}, "t=search&cat=3030", hydra.SearchRequest{Categories: []int{3030}}},
		{"override replaces cat", []int{3130}, "t=search&cat=3030&limit=100&extended=1", hydra.SearchRequest{Categories: []int{3130}, Limit: 100}},
		{"override without cat", []int{3130, 7020}, "t=search", hydra.SearchRequest{Categories: []int{3130, 7020}}},
		{"override ignores invalid cat", []int{3130}, "t=search&cat=x", hydra.SearchRequest{Categories: []int{3130}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, nil, "")
			env.h.opts.RSSCategories = tc.override
			parseFeed(t, serve(env.h.RSS, "/1/api?"+tc.query))
			if len(env.hydra.searches) != 1 || !reflect.DeepEqual(env.hydra.searches[0], tc.want) {
				t.Errorf("searches %+v, want [%+v]", env.hydra.searches, tc.want)
			}
			if !env.hydra.hadDeadline {
				t.Error("RSS search has no deadline")
			}
		})
	}
}

func TestRSSItems(t *testing.T) {
	special := release("2", `Tom & Jerry <"Special"> 'Ed.' ]]>`)
	special.InfoURL = ""
	special.SourceIndexer = ""
	special.Categories = []int{3030, 7020}

	tests := []struct {
		name     string
		releases []model.Release
		check    func(t *testing.T, feed parsedFeed)
	}{
		{
			name: "empty",
			check: func(t *testing.T, feed parsedFeed) {
				if feed.Version != "2.0" || feed.Channel.Title != "NZBHydra2" || len(feed.Channel.Items) != 0 {
					t.Errorf("feed %+v", feed)
				}
			},
		},
		{
			name:     "special characters and fallbacks",
			releases: []model.Release{special},
			check: func(t *testing.T, feed parsedFeed) {
				if len(feed.Channel.Items) != 1 {
					t.Fatalf("items %d", len(feed.Channel.Items))
				}
				item := feed.Channel.Items[0]
				if item.Title != special.Title {
					t.Errorf("title %q, want %q", item.Title, special.Title)
				}
				if item.Comments != nil {
					t.Errorf("comments present although empty: %q", *item.Comments)
				}
				if item.Indexer.ID != "1" || item.Indexer.Text != "NZBHydra2" {
					t.Errorf("prowlarrindexer %+v", item.Indexer)
				}
				if item.GUID != "guid-2" || item.Size != "123456" || item.PubDate != "Tue, 01 Sep 2026 10:30:00 +0000" {
					t.Errorf("guid/size/pubDate %q %q %q", item.GUID, item.Size, item.PubDate)
				}
				if item.Enclosure.Length != "123456" || item.Enclosure.Type != "application/x-nzb" || item.Enclosure.URL != item.Link {
					t.Errorf("enclosure %+v", item.Enclosure)
				}
				if !downloadLinkRE.MatchString(item.Link) {
					t.Errorf("link %q", item.Link)
				}
				var cats []string
				for _, a := range item.Attrs {
					if a.Name == "category" {
						cats = append(cats, a.Value)
					}
				}
				if !reflect.DeepEqual(cats, []string{"3030", "7020"}) {
					t.Errorf("categories %v", cats)
				}
			},
		},
		{
			name:     "unencodable skipped",
			releases: []model.Release{release("unencodable", "Bad"), release("3", "Good")},
			check: func(t *testing.T, feed parsedFeed) {
				if len(feed.Channel.Items) != 1 || feed.Channel.Items[0].Title != "Good" {
					t.Errorf("items %+v", feed.Channel.Items)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{releases: tc.releases}, "")
			rec := serve(env.h.RSS, "/1/api?t=search&cat=3030")
			tc.check(t, parseFeed(t, rec))
			assertNoSecrets(t, "feed", rec.Body.String())
			assertNoSecrets(t, "log", env.logs.String())
		})
	}
}

func TestRSSHydraErrors(t *testing.T) {
	for _, tc := range hydraErrors {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, &fakeHydra{err: tc.err}, "")
			rec := serve(env.h.RSS, "/1/api?t=search&cat=3030")
			if rec.Code != tc.wantStatus {
				t.Errorf("status %d, want %d", rec.Code, tc.wantStatus)
			}
			if got := messageOf(t, rec); got != tc.wantMsg {
				t.Errorf("message %q, want %q", got, tc.wantMsg)
			}
			assertNoSecrets(t, "body", rec.Body.String())
			assertNoSecrets(t, "log", env.logs.String())
		})
	}
}
