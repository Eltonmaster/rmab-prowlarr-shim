package hydra

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// xmlItem is one RSS <item> of a Newznab search response.
type xmlItem struct {
	Title     string   `xml:"title"`
	GUID      string   `xml:"guid"`
	Link      string   `xml:"link"`
	Comments  string   `xml:"comments"`
	PubDate   string   `xml:"pubDate"`
	Size      string   `xml:"size"`
	Category  []string `xml:"category"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length string `xml:"length,attr"`
	} `xml:"enclosure"`
	// Attrs are <newznab:attr name=".." value=".."/> elements. The tag has no
	// namespace so it also matches torznab:attr and documents that use the
	// prefix without declaring it.
	Attrs []xmlAttr `xml:"attr"`
}

type xmlAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// xmlError is a Newznab <error code=".." description=".."/> document.
type xmlError struct {
	Code        string `xml:"code,attr"`
	Description string `xml:"description,attr"`
}

// newDecoder returns a decoder that tolerates HTML entities in titles.
func newDecoder(r io.Reader) *xml.Decoder {
	d := xml.NewDecoder(r)
	d.Entity = xml.HTMLEntity
	return d
}

// rootElement returns the document's first start element.
func rootElement(d *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return xml.StartElement{}, errors.New("empty document")
			}
			return xml.StartElement{}, err
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se, nil
		}
	}
}

// decodeError reads a Newznab <error> element into an *Error (StatusCode unset).
func decodeError(d *xml.Decoder, se xml.StartElement) *Error {
	var xe xmlError
	_ = d.DecodeElement(&xe, &se) // the attributes are all we need
	e := &Error{Code: strings.TrimSpace(xe.Code), Message: strings.TrimSpace(xe.Description)}
	if e.Message == "" {
		e.Message = "newznab error"
	}
	return e
}

// sniffError reports whether r holds a Newznab error document.
func sniffError(r io.Reader) (code, description string, ok bool) {
	d := newDecoder(r)
	se, err := rootElement(d)
	if err != nil || se.Name.Local != "error" {
		return "", "", false
	}
	e := decodeError(d, se)
	return e.Code, e.Message, true
}

// checkNotError fails only when r is a Newznab error document (Ping).
func checkNotError(r io.Reader) error {
	d := newDecoder(r)
	se, err := rootElement(d)
	if err != nil || se.Name.Local != "error" {
		return nil
	}
	return decodeError(d, se)
}

// parseSearch parses a Newznab search response. It returns an *Error for a
// Newznab error document and a plain error for anything unparsable. Items are
// decoded one at a time so only the releases are held in memory.
func parseSearch(r io.Reader) ([]model.Release, error) {
	d := newDecoder(r)
	root, err := rootElement(d)
	if err != nil {
		return nil, err
	}
	switch root.Name.Local {
	case "error":
		return nil, decodeError(d, root)
	case "rss":
	default:
		return nil, fmt.Errorf("unexpected root element <%s>", root.Name.Local)
	}

	releases := []model.Release{}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "item" {
			continue
		}
		var it xmlItem
		if err := d.DecodeElement(&it, &se); err != nil {
			return nil, err
		}
		if rel, ok := it.release(); ok {
			releases = append(releases, rel)
		}
	}
	return releases, nil
}

// release maps an item to a Release; ok is false for items without a title
// or download link.
func (it *xmlItem) release() (model.Release, bool) {
	rel := model.Release{
		Title:       strings.TrimSpace(it.Title),
		DownloadURL: firstNonEmpty(it.Enclosure.URL, it.Link),
	}
	if rel.Title == "" || rel.DownloadURL == "" {
		return model.Release{}, false
	}

	var sizeAttr, grabsAttr, usenetDate string
	seen := map[int]bool{}
	for _, a := range it.Attrs {
		value := strings.TrimSpace(a.Value)
		switch strings.ToLower(strings.TrimSpace(a.Name)) {
		case "size":
			sizeAttr = value
		case "grabs":
			grabsAttr = value
		case "hydraindexername":
			rel.SourceIndexer = value
		case "usenetdate":
			usenetDate = value
		case "category":
			if id, err := strconv.Atoi(value); err == nil && id > 0 && !seen[id] {
				seen[id] = true
				rel.Categories = append(rel.Categories, id)
			}
		}
	}
	if len(rel.Categories) == 0 {
		// Fall back to numeric <category> elements.
		for _, c := range it.Category {
			if id, err := strconv.Atoi(strings.TrimSpace(c)); err == nil && id > 0 && !seen[id] {
				seen[id] = true
				rel.Categories = append(rel.Categories, id)
			}
		}
	}

	rel.Size = firstSize(sizeAttr, it.Enclosure.Length, it.Size)
	if n, err := strconv.Atoi(grabsAttr); err == nil && n > 0 {
		rel.Grabs = n
	}
	if t, ok := parseDate(it.PubDate); ok {
		rel.PublishDate = t
	} else if t, ok := parseDate(usenetDate); ok {
		rel.PublishDate = t
	}

	if info := strings.TrimSpace(it.Comments); info != "" && !containsAPIKey(info) {
		rel.InfoURL = info
	}

	rel.GUID = strings.TrimSpace(it.GUID)
	if rel.GUID == "" || containsAPIKey(rel.GUID) {
		// Never publish a key-bearing GUID; derive a stable one instead.
		sum := sha256.Sum256([]byte(firstNonEmpty(rel.GUID, rel.DownloadURL)))
		rel.GUID = "rmab-prowlarr-shim:" + hex.EncodeToString(sum[:16])
	}
	return rel, true
}

// dateLayouts are tried in order: RFC 1123 with numeric zone (what Hydra
// sends), then named zones, single-digit days, no weekday, and RFC 3339.
var dateLayouts = []string{
	time.RFC1123Z,
	time.RFC1123,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 -0700",
	"2 Jan 2006 15:04:05 MST",
	time.RFC3339,
}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// firstSize returns the first positive integer among values.
func firstSize(values ...string) int64 {
	for _, v := range values {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func containsAPIKey(s string) bool {
	return strings.Contains(strings.ToLower(s), "apikey")
}
