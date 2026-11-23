package api

import "strconv"

// categoryNames are the Newznab standard names ReadMeABook may see. Audio and
// Books are complete; other groups only have their top-level entry.
var categoryNames = map[int]string{
	1000: "Console",
	2000: "Movies",
	3000: "Audio",
	3010: "Audio/MP3",
	3020: "Audio/Video",
	3030: "Audio/Audiobook",
	3040: "Audio/Lossless",
	3050: "Audio/Other",
	3060: "Audio/Foreign",
	4000: "PC",
	5000: "TV",
	6000: "XXX",
	7000: "Books",
	7010: "Books/Mags",
	7020: "Books/EBook",
	7030: "Books/Comics",
	7040: "Books/Technical",
	7050: "Books/Other",
	7060: "Books/Foreign",
	8000: "Other",
}

// indexerCategories are the categories the virtual indexer advertises.
var indexerCategories = []int{3000, 3030, 7000, 7020}

// category is a Prowlarr category as RMAB reads it.
type category struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// categoryName returns the standard name of id, else its group's name
// (e.g. 3090 -> "Audio"), else the number itself.
func categoryName(id int) string {
	if name, ok := categoryNames[id]; ok {
		return name
	}
	if name, ok := categoryNames[id/1000*1000]; ok && id >= 1000 && id < 10000 {
		return name
	}
	return strconv.Itoa(id)
}

// toCategories maps ids to named categories. Never returns nil.
func toCategories(ids []int) []category {
	out := make([]category, 0, len(ids))
	for _, id := range ids {
		out = append(out, category{ID: id, Name: categoryName(id)})
	}
	return out
}
