package api

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// intList parses every value of the query parameter name, accepting both
// repeated parameters (categories=3030&categories=7020) and comma lists
// (cat=3030,7020). present reports whether the parameter appeared at all.
func intList(q url.Values, name string) (ids []int, present bool, err error) {
	values, present := q[name]
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n, err := strconv.Atoi(part)
			if err != nil {
				return nil, present, fmt.Errorf("invalid %s", name)
			}
			ids = append(ids, n)
		}
	}
	return ids, present, nil
}

// limitParam parses the optional, non-negative "limit" parameter (0 = Hydra's default).
func limitParam(q url.Values) (int, error) {
	raw := strings.TrimSpace(q.Get("limit"))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid limit")
	}
	return n, nil
}

func containsInt(list []int, want int) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
