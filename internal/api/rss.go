package api

import (
	"encoding/xml"
	"strconv"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

const (
	rssContentType   = "application/rss+xml; charset=utf-8"
	torznabNS        = "http://torznab.com/schemas/2015/feed"
	nzbEnclosureMIME = "application/x-nzb"
)

// rssFeed is the RSS 2.0 document of GET /1/api (DESIGN.md, "GET /1/api").
// Prefixed names are written literally: encoding/xml keeps "torznab:attr" as is.
type rssFeed struct {
	XMLName   xml.Name   `xml:"rss"`
	Version   string     `xml:"version,attr"`
	TorznabNS string     `xml:"xmlns:torznab,attr"`
	Channel   rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title string    `xml:"title"`
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title     string        `xml:"title"`
	GUID      string        `xml:"guid"`
	Indexer   rssIndexer    `xml:"prowlarrindexer"`
	Link      string        `xml:"link"`
	Comments  string        `xml:"comments,omitempty"`
	Size      int64         `xml:"size"`
	PubDate   string        `xml:"pubDate"`
	Enclosure rssEnclosure  `xml:"enclosure"`
	Attrs     []torznabAttr `xml:"torznab:attr"`
}

type rssIndexer struct {
	ID   int    `xml:"id,attr"`
	Name string `xml:",chardata"`
}

type rssEnclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type torznabAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// rssPubDate formats t like Newznab feeds do: RFC 1123 with a numeric zone, in UTC.
func rssPubDate(t time.Time) string {
	return publishTime(t).Format(time.RFC1123Z)
}

// publishTime returns t in UTC, or the current time when Hydra gave no date,
// so ReadMeABook never sees year 0001 (which would rank as ancient).
func publishTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

func newRSSItem(rel model.Release, indexer, link string) rssItem {
	item := rssItem{
		Title:     rel.Title,
		GUID:      rel.GUID,
		Indexer:   rssIndexer{ID: model.IndexerID, Name: indexer},
		Link:      link,
		Comments:  rel.InfoURL,
		Size:      rel.Size,
		PubDate:   rssPubDate(rel.PublishDate),
		Enclosure: rssEnclosure{URL: link, Length: rel.Size, Type: nzbEnclosureMIME},
	}
	for _, id := range rel.Categories {
		item.Attrs = append(item.Attrs, torznabAttr{Name: "category", Value: strconv.Itoa(id)})
	}
	return item
}
