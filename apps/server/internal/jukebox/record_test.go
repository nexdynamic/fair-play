package jukebox

import (
	"fmt"
	"testing"
	"time"

	"github.com/pocketbase/dbx"
)

type seedPlay struct {
	person, title, artist, genre, origin, ending, vibe, vibeBy string
	at                                                         time.Time
	listened                                                   float64
}

func insertPlay(t *testing.T, h *harness, p seedPlay) string {
	t.Helper()
	id := newRecordID()
	if p.origin == "" {
		p.origin = "request"
	}
	if p.ending == "" {
		p.ending = "finished"
	}
	if p.listened == 0 {
		p.listened = 200
	}
	if _, err := h.app.DB().NewQuery(`INSERT INTO plays (id, startedAt, endedAt, listened, duration, ref, trackKey, track, genres, origin, person, vibe, vibeBy, ending, session)
		VALUES ({:id}, {:at}, {:at} + {:listened}, {:listened}, max(200, {:listened}), 'x', {:key}, json_object('title', {:title}, 'artist', {:artist}, 'service', 'tidal'),
		json_array({:genre}), {:origin}, {:person}, {:vibe}, {:vibeBy}, {:ending}, {:day})`).
		Bind(dbx.Params{"id": id, "at": float64(p.at.Unix()), "listened": p.listened, "key": p.artist + "/" + p.title,
			"title": p.title, "artist": p.artist, "genre": p.genre, "origin": p.origin, "person": p.person,
			"vibe": p.vibe, "vibeBy": p.vibeBy, "ending": p.ending, "day": p.at.Format("2006-01-02")}).Execute(); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRecordTellsTheStoryOfARange(t *testing.T) {
	h := newHarness(t)
	alex, alexBody := h.join("Alex")
	_, patBody := h.join("Pat")
	samToken, samBody := h.join("Sam")
	a, p, sam := Str(alexBody, "id"), Str(patBody, "id"), Str(samBody, "id")

	// One play from long before, so the range has a history to compare with.
	insertPlay(t, h, seedPlay{person: a, title: "Teardrop", artist: "Massive Attack", genre: "Trip Hop",
		at: time.Date(2026, 9, 1, 9, 0, 0, 0, officeZone)})

	// Two working weeks from Monday 16 November. Alex and Pat share a taste for
	// Tame Impala and M83; Sam only plays drum and bass; Fridays run long.
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 11, 16+day, hour, minute, 0, 0, officeZone)
	}
	for day := 0; day < 12; day++ {
		if wd := at(day, 9, 0).Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		slots := 6
		if at(day, 9, 0).Weekday() == time.Friday {
			slots = 12
		}
		for i := 0; i < slots; i++ {
			start := at(day, 9+i/2, (i%2)*4)
			switch i % 3 {
			case 0:
				insertPlay(t, h, seedPlay{person: a, title: fmt.Sprintf("Song %d", i%4), artist: "Tame Impala", genre: "Psychedelic Rock", at: start})
			case 1:
				insertPlay(t, h, seedPlay{person: p, title: "Midnight City", artist: "M83", genre: "Synth-Pop", at: start})
			default:
				insertPlay(t, h, seedPlay{person: sam, title: fmt.Sprintf("Roller %d", day), artist: fmt.Sprintf("DnB Act %d", day), genre: "Drum & Bass", at: start, ending: "skipped", listened: 30})
			}
		}
		insertPlay(t, h, seedPlay{person: p, title: "Elephant", artist: "Tame Impala", genre: "Psychedelic Rock", at: at(day, 15, 0)})
		insertPlay(t, h, seedPlay{person: a, title: "Outro", artist: "M83", genre: "Synth-Pop", at: at(day, 15, 5)})
		shared := []string{"Fred again..", "Little Simz", "Floating Points"}[day%3]
		insertPlay(t, h, seedPlay{person: a, title: "Track " + shared, artist: shared, genre: "Electronic", at: at(day, 15, 10)})
		insertPlay(t, h, seedPlay{person: p, title: "B-side " + shared, artist: shared, genre: "Electronic", at: at(day, 15, 15)})
		insertPlay(t, h, seedPlay{origin: "vibe", vibe: "Deep House", vibeBy: sam, title: "Deep " + fmt.Sprint(day), artist: "Kerri Chandler", genre: "Deep House", at: at(day, 16, 0), listened: 1800})
	}
	// The office's first track comes back, and a jinx: Alex and Pat ask for the same song ten minutes apart.
	insertPlay(t, h, seedPlay{person: p, title: "Teardrop", artist: "Massive Attack", genre: "Trip Hop", at: at(2, 17, 0)})
	insertPlay(t, h, seedPlay{person: a, title: "Teardrop", artist: "Massive Attack", genre: "Trip Hop", at: at(2, 17, 10)})
	for i := 0; i < 6; i++ {
		h.server.Plays.Event("skip", sam, nil, false)
	}
	// Events land at the harness clock; move them into the range.
	if _, err := h.app.DB().NewQuery(`UPDATE play_events SET at = {:at}`).Bind(dbx.Params{"at": float64(at(3, 11, 0).Unix())}).Execute(); err != nil {
		t.Fatal(err)
	}

	r := h.get("/api/record?from=2026-11-16&to=2026-11-27", alex)
	if r.Status != 200 {
		t.Fatalf("record: %+v", r)
	}
	cards := map[string]M{}
	order := []string{}
	for _, c := range List(r.Body, "cards") {
		card := c.(M)
		cards[Str(card, "kind")] = Obj(card, "data")
		order = append(order, Str(card, "kind"))
	}
	for _, kind := range []string{"cover", "airtime", "top-artist", "genres", "peak-hour", "weekdays", "busiest-day",
		"finished", "most-skipped", "vibes", "comeback", "coincidences", "you", "you-artist", "you-songs", "you-sound", "you-clock", "you-twin", "you-persona", "wrap"} {
		if cards[kind] == nil {
			t.Errorf("no %s card in %v", kind, order)
		}
	}
	if order[0] != "cover" || order[len(order)-1] != "wrap" {
		t.Fatalf("order = %v", order)
	}
	if Str(cards["top-artist"], "name") != "Tame Impala" {
		t.Errorf("top artist = %v", cards["top-artist"])
	}
	if wd := cards["weekdays"]; wd != nil && Num(wd, "top") != 4 {
		t.Errorf("busiest weekday = %v", wd)
	}
	// Alex and Pat are the closest pair: Alex reads it in their own chapter, Sam in the room's.
	if twin := cards["you-twin"]; cards["twins"] != nil || Str(twin, "b") != "Pat" || twin["closest"] != true {
		t.Errorf("Alex's twin = %v, the room's = %v", twin, cards["twins"])
	}
	told := false
	for _, c := range List(h.get("/api/record?from=2026-11-16&to=2026-11-27", samToken).Body, "cards") {
		if data := Obj(c.(M), "data"); Str(c.(M), "kind") == "twins" {
			if names := Str(data, "a") + "+" + Str(data, "b"); names != "Alex+Pat" && names != "Pat+Alex" {
				t.Errorf("twins = %v", data)
			}
			told = true
		}
	}
	if !told {
		t.Error("the room's twins are missing from Sam's story")
	}
	if cb := cards["comeback"]; cb != nil && (Str(Obj(cb, "track"), "title") != "Teardrop" || cb["everFirst"] != true) {
		t.Errorf("comeback = %v", cb)
	}
	if co := cards["coincidences"]; co != nil {
		jinx := List(co, "items")[0].(M)
		if Str(jinx, "kind") != "jinx" || Num(jinx, "minutes") != 10 {
			t.Errorf("jinx = %v", jinx)
		}
	}
	if sk := cards["most-skipped"]; sk != nil && Str(Obj(sk, "skipper"), "name") != "Sam" {
		t.Errorf("skipper = %v", sk)
	}
	if you := cards["you"]; you != nil && Str(you, "name") != "Alex" {
		t.Errorf("you = %v", you)
	}

	// A single day keeps to a short story.
	day := h.get("/api/record?from=2026-11-20&to=2026-11-20", alex)
	if n := len(List(day.Body, "cards")); day.Status != 200 || n > recordDayCards+recordYouDay || n < 4 {
		t.Fatalf("one day: %d cards, %+v", n, day.Status)
	}
	// An empty day still has a cover and says it was quiet.
	quiet := h.get("/api/record?from=2026-11-21&to=2026-11-21", alex)
	if kinds := List(quiet.Body, "cards"); len(kinds) != 2 || Str(kinds[1].(M), "kind") != "quiet" {
		t.Fatalf("quiet day: %v", quiet.Body)
	}
	for _, bad := range []string{"from=2026-11-30&to=2026-11-01", "from=yesterday", "from=2020-01-01&to=2026-01-01"} {
		if r := h.get("/api/record?"+bad, alex); r.Status != 400 {
			t.Errorf("%s: %+v", bad, r)
		}
	}
	if r := h.get("/api/record", ""); r.Status == 200 {
		t.Fatalf("record without a person: %+v", r)
	}
}
