package jukebox

import (
	"testing"

	"github.com/pocketbase/dbx"
)

func TestMyStatsCountOnlyMyOwnPlays(t *testing.T) {
	h := newHarness(t)
	alex, alexBody := h.join("Alex")
	_, patBody := h.join("Pat")
	me, them := Str(alexBody, "id"), Str(patBody, "id")
	// Friday 4 December 2026, 10:00 and 11:00 UK time; then Pat's play.
	for _, p := range []struct {
		person, ending, title, artist string
		started, listened             float64
		genres                        string
	}{
		{me, "finished", "Let It Happen", "Tame Impala", 1796378400, 467, `["Psychedelic Rock"]`},
		{me, "skipped", "Let It Happen", "Tame Impala", 1796382000, 40, `["Psychedelic Rock"]`},
		{me, "finished", "Midnight City", "M83", 1796382300, 243, `["Synth-Pop"]`},
		{me, "failed", "Broken", "Nobody", 1796382600, 0, `[]`},
		{them, "finished", "Teardrop", "Massive Attack", 1796382900, 330, `["Trip Hop"]`},
	} {
		if _, err := h.app.DB().NewQuery(`INSERT INTO plays (id, startedAt, endedAt, listened, duration, ref, trackKey, track, genres, origin, person, ending, session)
			VALUES ({:id}, {:started}, {:started} + {:listened}, {:listened}, 500, 'x', {:key}, json_object('title', {:title}, 'artist', {:artist}), {:genres}, 'request', {:person}, {:ending}, '2026-12-04')`).
			Bind(dbx.Params{"id": newRecordID(), "started": p.started, "listened": p.listened, "key": p.title, "title": p.title,
				"artist": p.artist, "genres": p.genres, "person": p.person, "ending": p.ending}).Execute(); err != nil {
			t.Fatal(err)
		}
	}
	h.server.Plays.Event("skip", me, nil, false)
	h.server.Plays.Event("skip", them, nil, false)

	r := h.get("/api/me/stats?period=all", alex)
	if r.Status != 200 {
		t.Fatalf("stats: %+v", r)
	}
	b := r.Body
	if Num(b, "requests") != 3 || Num(b, "finished") != 2 || Num(b, "skipped") != 1 || Num(b, "failed") != 1 || Num(b, "heard") != 750 {
		t.Fatalf("totals = %v", b)
	}
	if share := Num(b, "share"); share < 0.69 || share > 0.7 {
		t.Fatalf("share = %v", share)
	}
	top := List(b, "topArtists")[0].(M)
	if Str(top, "name") != "Tame Impala" || Num(top, "plays") != 2 || Num(b, "artists") != 2 || Num(b, "tracks") != 2 {
		t.Fatalf("top artists = %v", List(b, "topArtists"))
	}
	hours := List(b, "hours")
	if Num(M{"n": hours[10]}, "n") != 1 || Num(M{"n": hours[11]}, "n") != 2 {
		t.Fatalf("hours = %v", hours)
	}
	if Num(M{"n": List(b, "weekdays")[4]}, "n") != 3 || Num(b, "skipsMade") != 1 || Num(b, "streak") != 1 {
		t.Fatalf("weekdays/skips/streak = %v %v %v", b["weekdays"], b["skipsMade"], b["streak"])
	}
	if Str(Obj(b, "first"), "title") != "Let It Happen" {
		t.Fatalf("first = %v", b["first"])
	}
	if r := h.get("/api/me/stats", ""); r.Status == 200 {
		t.Fatalf("stats without a person: %+v", r)
	}
}
