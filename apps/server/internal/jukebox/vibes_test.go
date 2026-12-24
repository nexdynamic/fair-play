package jukebox

import (
	"testing"
	"time"

	"github.com/nexdynamic/fair-play/internal/devmock"
	"github.com/pocketbase/dbx"
)

// shelve puts a mock catalogue track in the office library with genres, and returns its key.
func (h *harness) shelve(uri string, genres ...string) string {
	h.t.Helper()
	keys, err := h.server.addTracks(h.app, []M{devmock.SongItem(devmock.MustTrack(uri))}, "", true)
	if err != nil || len(keys) != 1 {
		h.t.Fatalf("shelve %s: %v %v", uri, keys, err)
	}
	if genres == nil {
		genres = []string{}
	}
	if _, err := h.app.DB().NewQuery(`UPDATE library_tracks SET genres = {:genres} WHERE trackKey = {:key}`).
		Bind(dbx.Params{"genres": jsonText(genres), "key": keys[0]}).Execute(); err != nil {
		h.t.Fatal(err)
	}
	return keys[0]
}

func vibeCounts(r response) map[string]int {
	counts := map[string]int{}
	for _, raw := range List(r.Body, "vibes") {
		vibe, _ := raw.(M)
		counts[Str(vibe, "name")] = int(Num(vibe, "count"))
	}
	return counts
}

func TestVibesListTheMixAndGenresWithEnoughTracks(t *testing.T) {
	h := newHarness(t)
	h.shelve("tidal://song/1001", "Deep House")
	h.shelve("tidal://song/1002", "Jazz House")
	h.shelve("tidal://song/1003", "House")
	h.shelve("tidal://song/2001", "Soul")
	h.shelve("tidal://song/2002", "Soul")
	h.shelve("tidal://song/3001")
	r := h.get("/api/vibes", "")
	if r.Status != 200 {
		t.Fatalf("vibes: %+v", r)
	}
	counts := vibeCounts(r)
	// Sub-genres count toward their parents; Soul has too few tracks; untagged tracks are only in Office Mix;
	// Electronic would play exactly what House does, so only the more specific card shows.
	if counts[h.server.MixName()] != 6 || counts["House"] != 3 || counts["Electronic"] != 0 || counts["Soul"] != 0 || counts["Deep House"] != 0 {
		t.Fatalf("counts = %v", counts)
	}
	if Str(List(r.Body, "vibes")[0].(M), "name") != h.server.MixName() {
		t.Fatalf("Office Mix should lead: %v", r.Body)
	}
	examples := List(List(r.Body, "vibes")[1].(M), "examples")
	if len(examples) != 3 || Str(examples[0].(M), "title") == "" {
		t.Fatalf("examples = %v", examples)
	}
}

func TestVibesSkipDuplicateAndWholeLibraryGenres(t *testing.T) {
	h := newHarness(t)
	// Rock and Alternative Rock share four of five tracks; Drum & Bass is its own thing.
	h.shelve("tidal://song/1001", "Alternative Rock")
	h.shelve("tidal://song/1002", "Alternative Rock")
	h.shelve("tidal://song/1003", "Alternative Rock")
	h.shelve("tidal://song/1004", "Alternative Rock")
	h.shelve("tidal://song/2001", "Rock")
	h.shelve("tidal://song/2002", "Drum & Bass")
	h.shelve("tidal://song/3001", "Drum & Bass")
	h.shelve("tidal://song/4001", "Drum & Bass")
	counts := vibeCounts(h.get("/api/vibes", ""))
	// Of the two alike, the sub-genre stays.
	if counts["Rock"] != 0 || counts["Alternative Rock"] != 4 || counts["Drum & Bass"] != 3 {
		t.Fatalf("counts = %v", counts)
	}

	// A genre covering nearly the whole library is just Office Mix.
	h2 := newHarness(t)
	for _, uri := range []string{"tidal://song/1001", "tidal://song/1002", "tidal://song/1003", "tidal://song/1004", "tidal://song/2001"} {
		h2.shelve(uri, "House")
	}
	h2.shelve("tidal://song/2002", "Soul")
	if counts := vibeCounts(h2.get("/api/vibes", "")); counts[h.server.MixName()] != 6 || counts["House"] != 0 || counts["Electronic"] != 0 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestPlaylistGenresOnlyFillUntaggedTracks(t *testing.T) {
	h := newHarness(t)
	h.server.Playlist = &stubResolver{M{"provider": "tidal", "kind": "playlist", "id": "p1", "title": "Boppers", "service": "tidal",
		"tracks": []M{song(1, "A"), song(2, "B"), song(3, "C"), song(4, "D")}}}
	priya := Str(h.signIn("", "dev-priya").Body, "token")
	if got := h.post("/api/library/import", priya, M{"url": "https://tidal.com/playlist/p1", "genres": []any{"Dance-Pop"}}); got.Status != 200 {
		t.Fatalf("import: %v", got.Body)
	}
	// Three tracks have their own genre; only the untagged one takes the playlist's.
	if _, err := h.app.DB().NewQuery(`UPDATE library_tracks SET genres = '["Drum & Bass"]' WHERE json_extract(track, '$.artist') <> 'D'`).Execute(); err != nil {
		t.Fatal(err)
	}
	pool, err := h.server.vibePool()
	if err != nil || len(pool) != 4 {
		t.Fatalf("pool: %v %v", pool, err)
	}
	if got := len(h.server.vibeMembers(pool, "Dance-Pop")); got != 1 {
		t.Fatalf("Dance-Pop members = %d", got)
	}
	if got := len(h.server.vibeMembers(pool, "Drum & Bass")); got != 3 {
		t.Fatalf("Drum & Bass members = %d", got)
	}
}

func TestVibesUseATracksStrongestGenres(t *testing.T) {
	h := newHarness(t)
	for _, uri := range []string{"tidal://song/1001", "tidal://song/1002", "tidal://song/1003"} {
		h.shelve(uri, "Downtempo", "Trip Hop", "Jazz")
	}
	pool, err := h.server.vibePool()
	if err != nil || len(h.server.vibeMembers(pool, "Trip Hop")) != 3 || len(h.server.vibeMembers(pool, "Jazz")) != 0 {
		t.Fatalf("looked-up genres: %v", err)
	}
	// Genres set by hand all count.
	if _, err := h.app.DB().NewQuery(`UPDATE library_tracks SET genreEdited = 1`).Execute(); err != nil {
		t.Fatal(err)
	}
	if pool, _ = h.server.vibePool(); len(h.server.vibeMembers(pool, "Jazz")) != 3 {
		t.Fatal("edited genres should all count")
	}
}

func TestVibesLeaveOutSwitchedOffSources(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.DisabledServices = map[string]bool{"ytmusic": true} })
	h.shelve("tidal://song/1001", "Folk")
	h.shelve("tidal://song/1002", "Folk")
	h.shelve("ytmusic/track@id=5001", "Folk")
	if counts := vibeCounts(h.get("/api/vibes", "")); counts[h.server.MixName()] != 2 || counts["Folk"] != 0 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestVibePickAvoidsRecentTracksAndTheLastArtist(t *testing.T) {
	h := newHarness(t)
	h.shelve("tidal://song/1001", "Soul")
	h.shelve("tidal://song/1002", "Soul")
	halyards := h.shelve("tidal://song/2001", "Soul")
	h.shelve("tidal://song/3001", "Soul")
	for range 30 {
		track, key, err := h.server.pickVibeTrack("Soul", []string{halyards}, "Marlow Vance")
		if err != nil || track == nil {
			t.Fatalf("pick: %v %v", track, err)
		}
		if key == halyards || Str(track, "artist") == "Marlow Vance" {
			t.Fatalf("picked %s (%s)", key, Str(track, "artist"))
		}
	}
	// With nothing else left, a vibe repeats rather than going silent.
	h2 := newHarness(t)
	only := h2.shelve("tidal://song/1001", "Jazz")
	if _, key, _ := h2.server.pickVibeTrack("Jazz", []string{only}, "Marlow Vance"); key != only {
		t.Fatalf("single-track vibe picked %q", key)
	}
}

func TestChoosingAVibeNeedsAPlayablePool(t *testing.T) {
	h := newHarness(t)
	token, _ := h.join("Alex")
	h.shelve("tidal://song/1001", "Soul")
	if r := h.post("/api/vibe", token, M{"vibe": "Soul"}); r.Status != 400 {
		t.Fatalf("thin vibe accepted: %+v", r)
	}
	if r := h.post("/api/vibe", "", M{"vibe": h.server.MixName()}); r.Status == 200 {
		t.Fatalf("vibe without a browser identity: %+v", r)
	}
	if r := h.do("POST", "/api/vibe", token, M{"vibe": h.server.MixName()}, "Origin", "https://elsewhere.example"); r.Status != 403 {
		t.Fatalf("cross-origin vibe: %+v", r)
	}
}

func (h *harness) vibeName() string { return Str(Obj(h.server.Engine.Snapshot(), "vibe"), "name") }

// finish runs the mock player to the end of its track.
func finish() {
	devmock.Update(func(p *devmock.PlayerState) {
		if p.Track != nil && p.Status == "play" {
			p.SeekBase, p.Since = p.Track.Duration-0.05, float64(time.Now().UnixNano())/1e9
		}
	})
}

func TestVibeFillsTheGapsWithoutUsingTurns(t *testing.T) {
	h, _, _ := liveHarness(t, false)
	alex, _ := h.join("Alex")
	soul := map[string]bool{"tidal://song/1001": true, "tidal://song/1002": true, "tidal://song/1003": true}
	for uri := range soul {
		h.shelve(uri, "Soul")
	}
	h.shelve("tidal://song/2001", "Jazz")

	// Idle speakers: choosing a vibe starts it now.
	if r := h.post("/api/vibe", alex, M{"vibe": "soul"}); r.Status != 200 || Str(Obj(Obj(r.Body, "playback"), "vibe"), "name") != "Soul" {
		t.Fatalf("choose vibe: %+v", r)
	}
	eventually(t, func() bool { return soul[h.currentURI()] && h.playbackMode() == "playing" })
	current := Obj(h.server.Engine.Snapshot(), "current")
	if Str(current, "vibe") != "Soul" || Num(current, "id") != 0 {
		t.Fatalf("vibe track = %v", current)
	}
	var turns int
	if err := h.app.DB().NewQuery(`SELECT count(*) FROM turns`).Row(&turns); err != nil || turns != 0 {
		t.Fatalf("a vibe track used a turn: %d %v", turns, err)
	}
	queue := h.get("/api/queue", "")
	if vibe := Obj(Obj(queue.Body, "playback"), "vibe"); Str(vibe, "name") != "Soul" || Has(vibe, "recent") {
		t.Fatalf("public vibe = %v", vibe)
	}

	// A request waits for the track boundary, then plays before the vibe resumes.
	playing := h.currentURI()
	if r := h.post("/api/request", alex, M{"track": devmock.SongItem(devmock.MustTrack("tidal://song/4001"))}); r.Status != 200 {
		t.Fatalf("request: %+v", r)
	}
	if h.currentURI() != playing {
		t.Fatal("a request interrupted the vibe track")
	}
	finish()
	eventually(t, func() bool { return h.currentURI() == "tidal://song/4001" && h.playbackMode() == "playing" })
	finish()
	eventually(t, func() bool { return soul[h.currentURI()] && h.playbackMode() == "playing" })

	// Skipping a vibe track plays another from the vibe.
	before := h.currentURI()
	if r := h.post("/api/playback", alex, M{"action": "next"}); r.Status != 200 {
		t.Fatalf("next: %+v", r)
	}
	eventually(t, func() bool { return soul[h.currentURI()] && h.currentURI() != before && h.playbackMode() == "playing" })

	// Clearing the vibe lets the current track finish, then the jukebox waits.
	if r := h.post("/api/vibe", alex, M{"vibe": nil}); r.Status != 200 || h.vibeName() != "" {
		t.Fatalf("clear: %+v", r)
	}
	if !soul[h.currentURI()] {
		t.Fatal("clearing the vibe stopped the track")
	}
	finish()
	eventually(t, func() bool { return h.currentURI() == "" && h.playbackMode() == "waiting" })
}

func TestVibeLeavesAnotherDeviceInControl(t *testing.T) {
	h, _, _ := liveHarness(t, false)
	alex, _ := h.join("Alex")
	for _, uri := range []string{"tidal://song/1001", "tidal://song/1002", "tidal://song/1003"} {
		h.shelve(uri, "Soul")
	}
	devmock.SetTrack(devmock.MustTrack("tidal://song/7001"))
	if r := h.post("/api/vibe", alex, M{"vibe": "Soul"}); r.Status != 400 {
		t.Fatalf("vibe took over external playback: %+v", r)
	}
	if devmock.GetState()["uri"] != "tidal://song/7001" || h.vibeName() != "" {
		t.Fatal("external playback changed")
	}
}

func TestStoppingTheJukeboxClearsTheVibe(t *testing.T) {
	h, _, _ := liveHarness(t, false)
	alex, _ := h.join("Alex")
	for _, uri := range []string{"tidal://song/1001", "tidal://song/1002", "tidal://song/1003"} {
		h.shelve(uri, "Soul")
	}
	if r := h.post("/api/vibe", alex, M{"vibe": h.server.MixName()}); r.Status != 200 {
		t.Fatalf("choose: %+v", r)
	}
	eventually(t, func() bool { return h.playbackMode() == "playing" })
	if r := h.post("/api/playback", alex, M{"action": "release"}); r.Status != 200 || h.vibeName() != "" {
		t.Fatalf("release kept the vibe: %+v %q", r, h.vibeName())
	}
}

func TestStartReturnsToAnInterruptedVibe(t *testing.T) {
	h, _, _ := liveHarness(t, false)
	alex, _ := h.join("Alex")
	soul := map[string]bool{"tidal://song/1001": true, "tidal://song/1002": true, "tidal://song/1003": true}
	for uri := range soul {
		h.shelve(uri, "Soul")
	}
	if r := h.post("/api/vibe", alex, M{"vibe": "Soul"}); r.Status != 200 {
		t.Fatalf("choose: %+v", r)
	}
	eventually(t, func() bool { return h.playbackMode() == "playing" })

	// Something outside Fair Play takes the speakers, as Volumio's own
	// plugins can when it restarts.
	devmock.SetTrack(devmock.MustTrack("tidal://song/7001"))
	eventually(t, func() bool { return h.playbackMode() == "off" })
	if h.vibeName() != "" {
		t.Fatal("the vibe is still on after a takeover")
	}
	if r := h.post("/api/playback", alex, M{"action": "start"}); r.Status != 200 {
		t.Fatalf("start: %+v", r)
	}
	eventually(t, func() bool { return h.vibeName() == "Soul" && soul[h.currentURI()] && h.playbackMode() == "playing" })

	// Stopping it on purpose forgets it: Start then has nothing to play.
	if r := h.post("/api/playback", alex, M{"action": "release"}); r.Status != 200 {
		t.Fatalf("release: %+v", r)
	}
	if r := h.post("/api/playback", alex, M{"action": "start"}); r.Status != 400 || Str(r.Body, "error") != "Nothing is queued. Add a track first." {
		t.Fatalf("start with nothing to play: %+v", r)
	}
	if h.playbackMode() != "off" || h.vibeName() != "" {
		t.Fatal("a refused start changed the jukebox")
	}
}
