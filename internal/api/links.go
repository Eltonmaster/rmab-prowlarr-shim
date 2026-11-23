package api

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/model"
)

// linkBase returns the base of download links: PublicURL when set, else
// http(s)://<request Host>. Never ends in "/".
func (h *Handler) linkBase(r *http.Request) string {
	if h.opts.PublicURL != nil {
		return strings.TrimRight(h.opts.PublicURL.String(), "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

// downloadLink builds <base>/1/download?link=<token>&file=<escaped title>.nzb.
// "file" is the last parameter so the link ends in ".nzb", which is how RMAB
// recognises a Usenet result in the RSS feed. No API key goes into the link.
func downloadLink(base, token, title string) string {
	return base + "/" + strconv.Itoa(model.IndexerID) + "/download?link=" +
		url.QueryEscape(token) + "&file=" + url.QueryEscape(nzbBaseName(title)) + ".nzb"
}

// nzbBaseName is the file name (without ".nzb") offered for a release.
func nzbBaseName(title string) string {
	name := strings.TrimSpace(title)
	if len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".nzb") {
		name = strings.TrimSpace(name[:len(name)-4])
	}
	if name == "" {
		name = "release"
	}
	return name
}

// encodeLink turns a release's Hydra link into a shim download link. ok is
// false when the release must be skipped.
func (h *Handler) encodeLink(base string, rel model.Release) (link string, ok bool) {
	if rel.DownloadURL == "" {
		h.opts.Logger.Debug("skipping release without download link", "title", rel.Title)
		return "", false
	}
	token, err := h.opts.Links.Encode(rel.DownloadURL)
	if err != nil || token == "" {
		// Only the title: the error may quote the Hydra link (and its key).
		h.opts.Logger.Debug("skipping release whose link cannot be encoded", "title", rel.Title)
		return "", false
	}
	return downloadLink(base, token, rel.Title), true
}
