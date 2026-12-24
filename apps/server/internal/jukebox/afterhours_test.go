package jukebox

import (
	"testing"
	"time"

	"github.com/pocketbase/dbx"

	"github.com/nexdynamic/fair-play/internal/devmock"
	"github.com/nexdynamic/fair-play/internal/settings"
)

func TestAfterHoursRunsFromTheStopTimeToTheMorning(t *testing.T) {
	stop := 18*time.Hour + 30*time.Minute
	for clock, want := range map[string]bool{"18:29": false, "18:30": true, "23:59": true, "04:29": true, "04:30": false, "09:00": false} {
		at, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-16 "+clock, officeZone)
		if got := afterHours(at, stop); got != want {
			t.Errorf("%s: %v", clock, got)
		}
	}
	// A stop time after midnight belongs to the night before.
	at := time.Date(2026, 12, 16, 3, 0, 0, 0, officeZone)
	if !afterHours(at, 2*time.Hour) {
		t.Error("03:00 isn't after 02:00")
	}
}

func TestMusicLeftOnStopsForTheDay(t *testing.T) {
	h, _, _ := liveHarness(t, false)
	alex, _ := h.join("Alex")
	h.request(alex, "tidal://song/1001")
	if r := h.post("/api/playback", alex, M{"action": "start"}); r.Status != 200 {
		t.Fatalf("start: %+v", r)
	}
	eventually(t, func() bool { row, ok := h.playOf("tidal://song/1001"); return ok && row.EndedAt == 0 })
	stop := func(now time.Time, want bool, why string) {
		t.Helper()
		if got, err := h.server.stopAfterHours(now); err != nil || got != want {
			t.Fatalf("%s: stopped=%v err=%v", why, got, err)
		}
	}
	// What people did, moved to a fixed time to count from.
	used := time.Date(2026, 12, 16, 18, 20, 0, 0, officeZone)
	for _, q := range []string{"UPDATE play_events SET at = {:at}", "UPDATE requests SET created = {:at}"} {
		if _, err := h.app.DB().NewQuery(q).Bind(dbx.Params{"at": float64(used.Unix())}).Execute(); err != nil {
			t.Fatal(err)
		}
	}
	stop(used.Add(5*time.Hour), false, "no stop time set")
	if err := h.server.Settings.Set(settings.PlaybackStopTime, "18:30", ""); err != nil {
		t.Fatal(err)
	}
	stop(used.Add(-2*time.Hour), false, "before the stop time")
	stop(used.Add(15*time.Minute), false, "someone was here a quarter of an hour ago")
	playing := func() (status string) {
		devmock.Update(func(p *devmock.PlayerState) { status = p.Status })
		return status
	}
	stop(used.Add(31*time.Minute), true, "half an hour of quiet")
	eventually(t, func() bool { return playing() != "play" })
	eventually(t, func() bool { row, _ := h.playOf("tidal://song/1001"); return row.EndedAt > 0 })
	if row, _ := h.playOf("tidal://song/1001"); row.Ending != "stopped" || row.EndedBy != "" {
		t.Fatalf("play = %+v", row)
	}
	stop(used.Add(32*time.Minute), false, "already quiet")

	// Somebody's own music from outside is theirs to stop.
	devmock.SetTrack(devmock.MustTrack("tidal://song/2001"))
	eventually(t, func() bool { return h.server.Plays.Outside() })
	stop(used.Add(33*time.Minute), false, "music from outside")
}
