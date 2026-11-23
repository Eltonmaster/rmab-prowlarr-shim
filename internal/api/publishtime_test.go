package api

import (
	"testing"
	"time"
)

func TestPublishTimeFallsBackToNow(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	if got := publishTime(time.Time{}); got.Before(before) {
		t.Errorf("zero date gave %v, want about now", got)
	}
	in := time.Date(2026, 11, 14, 13, 13, 38, 0, time.FixedZone("CET", 3600))
	if got := publishTime(in); !got.Equal(in) || got.Location() != time.UTC {
		t.Errorf("publishTime(%v) = %v, want same instant in UTC", in, got)
	}
}
