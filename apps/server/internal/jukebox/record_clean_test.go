package jukebox

import (
	"math"
	"testing"
	"time"
)

// logged builds plays the way the log holds them, minutes after nine o'clock.
func loggedPlay(minute float64, origin, title, artist, service, ending string, listened, duration float64) *ledgerPlay {
	at := float64(time.Date(2026, 12, 22, 9, 0, 0, 0, officeZone).Unix()) + minute*60
	return &ledgerPlay{StartedAt: at, EndedAt: at + listened, Listened: listened, Duration: duration, Origin: origin, Ending: ending,
		track: M{"title": title, "artist": artist, "service": service}, artist: artist, song: songKey(title, artist)}
}

func TestAServicesOwnRadioIsNotATakeover(t *testing.T) {
	plays := []*ledgerPlay{
		loggedPlay(0, "request", "Saltwater Hours", "marlow vance", "ytmusic", "finished", 218, 218),
		loggedPlay(4, "outside", "Harbour Lights", "marlow vance", "ytmusic", "finished", 227, 227),
		loggedPlay(8, "outside", "Paper Tides", "marlow vance", "ytmusic", "finished", 240, 240),
		// Hours later, and nobody has touched a thing.
		loggedPlay(300, "outside", "Slow Lantern", "marlow vance", "ytmusic", "finished", 198, 198),
		// Somebody plays from their phone, for three tracks.
		loggedPlay(304, "outside", "Teardrop", "massive attack", "spop", "finished", 330, 330),
		loggedPlay(310, "outside", "Angel", "massive attack", "spop", "finished", 379, 379),
		loggedPlay(317, "outside", "Protection", "massive attack", "spop", "finished", 471, 471),
	}
	out := settle(plays, nil)
	for i, want := range []string{"request", "autoplay", "autoplay", "autoplay", "outside", "outside", "outside"} {
		if out[i].Origin != want {
			t.Errorf("play %d is %s, want %s", i, out[i].Origin, want)
		}
	}
	if n := len(takeovers(out)); n != 1 {
		t.Errorf("%d takeovers, want 1", n)
	}
}

func TestATrackCutOffHalfwayWasTakenOver(t *testing.T) {
	out := settle([]*ledgerPlay{
		loggedPlay(0, "request", "One", "a", "tidal", "takeover", 60, 200),
		loggedPlay(1, "outside", "Two", "b", "tidal", "finished", 200, 200),
	}, nil)
	if out[1].Origin != "outside" || len(takeovers(out)) != 1 {
		t.Fatalf("second play = %+v", out[1])
	}
}

func TestAStalledPlayerIsHeldToTheTrack(t *testing.T) {
	stalled := loggedPlay(0, "vibe", "Walking By", "x", "ytmusic", "finished", 30585, 271)
	restarted := loggedPlay(10, "outside", "Views", "mild minds", "spop", "finished", 34616, 288)
	out := settle([]*ledgerPlay{stalled, loggedPlay(6, "vibe", "Views", "mild minds", "spop", "stopped", 128, 288), restarted}, nil)
	if len(out) != 2 {
		t.Fatalf("the restarted track is its own play: %d", len(out))
	}
	if out[0].Listened != 271 || out[0].EndedAt != out[0].StartedAt+271 {
		t.Errorf("stalled = %+v", out[0])
	}
	if out[1].Listened != 288 || out[1].Ending != "finished" {
		t.Errorf("carried on = %+v", out[1])
	}
}

func TestMusicNobodyIsThereForIsLeftOut(t *testing.T) {
	at := func(day, hour, minute int) float64 {
		return float64(time.Date(2026, 12, day, hour, minute, 0, 0, officeZone).Unix())
	}
	signs := []float64{at(16, 9, 30), at(16, 14, 30), at(16, 17, 9), at(17, 9, 28)}
	for name, c := range map[string]struct {
		at     float64
		origin string
		want   bool
	}{
		"a quiet stretch of a working day": {at(16, 12, 0), "vibe", true},
		"soon after the last person":       {at(16, 18, 0), "vibe", true},
		"the evening":                      {at(16, 19, 0), "vibe", false},
		"a queue somebody left":            {at(16, 20, 0), "request", true},
		"the small hours":                  {at(17, 3, 0), "vibe", false},
		"just before the first person":     {at(17, 9, 5), "vibe", true},
		"radio nobody chose":               {at(16, 17, 45), "autoplay", false},
	} {
		if got := attended(&ledgerPlay{StartedAt: c.at, Origin: c.origin}, signs, 0); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestNamesFromServicesAreGrouped(t *testing.T) {
	for in, want := range map[string]string{
		"Song • Luther Vandross • 3:51":        "Luther Vandross",
		"Video • KREAM • 3.4M views • 1:00:57": "KREAM",
		"Stella Bossi • 53K views":             "Stella Bossi",
		"Tyler, The Creator":                   "Tyler, The Creator",
	} {
		if got := cleanArtist(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
	key := artistKeys([]string{"Naeleck", "Naeleck, Vini Vici", "Tyler, The Creator"})
	if key("Naeleck, Vini Vici") != "naeleck" || key("Tyler, The Creator") != "tyler, the creator" {
		t.Error("lists of artists are grouped wrongly")
	}
	if songKey("Space Oddity - 2015 Remaster", "x") != songKey("Space Oddity", "x") || songKey("Glue (Remix)", "x") == songKey("Glue", "x") {
		t.Error("editions are grouped wrongly")
	}
}

func TestTasteMatchesWeighWhatIsRare(t *testing.T) {
	l := &ledger{}
	add := func(person, artist, genre string, times int) {
		for i := range times {
			title := artist + string(rune('a'+i)) + person
			l.tastes = append(l.tastes, &ledgerPlay{Person: person, artist: artist, song: songKey(title, artist), key: title, genres: []string{genre}, track: M{}})
		}
	}
	// Everybody plays the same act; only Ana and Bo share the rare ones.
	for _, person := range []string{"ana", "bo", "cy", "di"} {
		add(person, "everyone's favourite", "Pop", 5)
	}
	for _, person := range []string{"ana", "bo"} {
		add(person, "rare one", "Dub Techno", 6)
		add(person, "rare two", "Dub Techno", 4)
	}
	add("cy", "metal act", "Metal", 10)
	add("di", "folk act", "Folk", 3) // too few requests to compare
	var best *match
	tastes := l.allTastes()
	for i, a := range tastes {
		for _, b := range tastes[i+1:] {
			m := matchOf(a, b)
			if (a.id == "di" || b.id == "di") && m != nil {
				t.Error("someone with a few requests was compared")
			}
			if m != nil && (best == nil || m.score > best.score) {
				best = m
			}
		}
	}
	if best == nil || best.a.id != "ana" || best.b.id != "bo" || !best.enough() || best.artists[0] != "rare one" || best.genre != "dub techno" {
		t.Fatalf("best = %+v", best)
	}
	if best.score <= 0 || best.score > 1 || math.IsNaN(best.score) {
		t.Errorf("score = %v", best.score)
	}
}

func TestPreviousRangeComparesLikeWithLike(t *testing.T) {
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, officeZone) }
	for _, c := range []struct{ from, to, before, until time.Time }{
		{day(12, 1), time.Date(2027, 1, 1, 0, 0, 0, 0, officeZone), day(11, 1), day(12, 1)},
		{day(12, 1), day(12, 25), day(11, 1), day(11, 25)},
		{day(3, 1), day(4, 1), day(2, 1), day(3, 1)},
		{day(11, 9), day(11, 16), day(11, 2), day(11, 9)},
	} {
		if before, until, ok := previousRange(c.from, c.to); !ok || !before.Equal(c.before) || !until.Equal(c.until) {
			t.Errorf("%v–%v: %v–%v", c.from, c.to, before, until)
		}
	}
}

func TestRecordPeriodsListFinishedMonths(t *testing.T) {
	h := newHarness(t) // Friday 4 December
	alex, body := h.join("Alex")
	me := Str(body, "id")
	put := func(month time.Month, n int) {
		for i := range n {
			insertPlay(t, h, seedPlay{person: me, title: string(rune('a' + i)), artist: "M83", genre: "Synth-Pop",
				at: time.Date(2026, month, 2, 9+i/12, (i%12)*5, 0, 0, officeZone)})
		}
	}
	put(time.October, 20)
	put(time.November, 5) // too little for a story
	put(time.December, 20)
	r := h.get("/api/record/periods", alex)
	if r.Status != 200 || Str(r.Body, "today") != "2026-12-04" {
		t.Fatalf("periods: %+v", r)
	}
	var got []string
	for _, p := range List(r.Body, "periods") {
		period := p.(M)
		state := "running"
		if period["complete"] == true {
			state = "complete"
		}
		got = append(got, Str(period, "id")+" "+Str(period, "from")+" "+Str(period, "to")+" "+state)
	}
	want := []string{"2026 2026-01-01 2026-12-04 running", "2026-12 2026-12-01 2026-12-04 running", "2026-10 2026-10-01 2026-10-31 complete"}
	if len(got) != len(want) {
		t.Fatalf("periods = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("period %d = %s, want %s", i, got[i], want[i])
		}
	}
	if r := h.get("/api/record/periods", ""); r.Status == 200 {
		t.Fatalf("periods without a person: %+v", r)
	}
}
