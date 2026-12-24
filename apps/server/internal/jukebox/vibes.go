package jukebox

import (
	"encoding/json"
	"math/rand/v2"
	"sort"
	"strings"

	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/pocketbase/pocketbase/core"
)

// Pick a vibe: a genre (or the whole office library, Office Mix) that fills
// the gaps between requests. Vibe tracks never enter the request queue or use
// anyone's turn; the engine plays one only when no playable request is
// waiting, and takes over from provider radio at a track boundary.
//
// A track belongs to a genre's vibe when it is tagged with that genre or one
// of its sub-genres (Deep House counts as House). A track's own genres come
// from its recording, then its release, then its artist; only a track with
// none at all takes the genres of a collection it is in. Looked-up genres
// come strongest first, and only the first vibeGenres decide its vibes; the
// genres someone set by hand all count.

const (
	// vibeMinimum is how many playable tracks a genre needs to be offered.
	vibeMinimum = 3
	// maxVibes is how many genre cards the picker shows besides the mix.
	maxVibes = 10
	// vibeWhole is the share of the pool past which a genre is just the mix.
	vibeWhole = 0.8
	// vibeOverlap is how alike two genres' tracks can be (shared tracks over
	// all their tracks) before the smaller is a duplicate card.
	vibeOverlap = 0.6
	// vibeExamples is how many tracks a card previews.
	vibeExamples = 3
	// vibeGenres is how many of a track's looked-up genres place it in vibes.
	vibeGenres = 2
	// vibeMemory is how many recent picks a vibe avoids repeating.
	vibeMemory = 40
)

type vibeTrack struct {
	key       string
	track     M
	genres    map[string]bool // normalised genre names, ancestors included
	likes     int
	downvotes int
	addedAt   float64
}

// vibePool is every playable library track with its genres.
func (s *Server) vibePool() ([]vibeTrack, error) {
	enabled := s.likeSources()
	var rows []libraryTrackRow
	if err := s.db().NewQuery(libraryTrackProjection + ` GROUP BY t.trackKey ORDER BY t.trackKey`).All(&rows); err != nil {
		return nil, err
	}
	var inherited []struct {
		Key    string `db:"trackKey"`
		Genres string `db:"genres"`
	}
	if err := s.db().NewQuery(`SELECT i.trackKey, c.genres FROM library_items i
		JOIN library_collections c ON c.id = i.collection WHERE c.genres <> '[]'`).All(&inherited); err != nil {
		return nil, err
	}
	fromCollections := map[string][]string{}
	for _, row := range inherited {
		fromCollections[row.Key] = append(fromCollections[row.Key], jsonList(row.Genres)...)
	}
	parents, err := s.genreParents()
	if err != nil {
		return nil, err
	}
	stored := make([]M, len(rows))
	var fallbackKeys []string
	for i, row := range rows {
		if err := json.Unmarshal([]byte(row.Track), &stored[i]); err != nil {
			stored[i] = nil
		} else if !enabled[ServiceKey(Str(stored[i], "service"))] {
			fallbackKeys = append(fallbackKeys, row.Key)
		}
	}
	var links map[string]map[string]M
	if len(fallbackKeys) > 0 {
		links, err = s.libraryLinks(fallbackKeys...)
		if err != nil {
			return nil, err
		}
	}
	var counts []struct {
		Key string `db:"trackKey"`
		N   int    `db:"n"`
	}
	if err := s.db().NewQuery("SELECT trackKey, count(*) AS n FROM track_downvotes GROUP BY trackKey").All(&counts); err != nil {
		return nil, err
	}
	downs := map[string]int{}
	for _, c := range counts {
		downs[c.Key] = c.N
	}
	explicit := s.Settings.Bool(settings.QueueExplicit)
	pool := make([]vibeTrack, 0, len(rows))
	for i, row := range rows {
		if stored[i] == nil {
			continue
		}
		// The original if its source is on, otherwise another source's match.
		track := stored[i]
		if !enabled[ServiceKey(Str(track, "service"))] {
			var ok bool
			track, ok = chooseVersion(track, nil, links[row.Key], enabled)
			if !ok {
				continue
			}
		}
		if downs[row.Key] >= len(rotationWeights) || (!explicit && (stored[i]["explicit"] == true || track["explicit"] == true)) {
			continue
		}
		names := jsonList(row.Genres)
		if len(names) > vibeGenres && !row.Edited {
			names = names[:vibeGenres]
		}
		if len(names) == 0 {
			names = fromCollections[row.Key]
		}
		genres := map[string]bool{}
		for _, name := range names {
			// Walk up to the main genre; the depth cap guards a parent loop.
			for norm, depth := normGenre(name), 0; norm != "" && depth < 8 && !genres[norm]; depth++ {
				genres[norm] = true
				norm = parents[norm]
			}
		}
		pool = append(pool, vibeTrack{key: row.Key, track: track, genres: genres, downvotes: downs[row.Key], likes: row.Count, addedAt: row.AddedAt})
	}
	return pool, nil
}

// genreParents maps each normalised genre to its normalised parent.
func (s *Server) genreParents() (map[string]string, error) {
	var rows []struct {
		Name   string `db:"name"`
		Parent string `db:"parent"`
	}
	if err := s.db().NewQuery(`SELECT name, parent FROM genres WHERE parent <> ''`).All(&rows); err != nil {
		return nil, err
	}
	parents := map[string]string{}
	for _, row := range rows {
		parents[normGenre(row.Name)] = normGenre(row.Parent)
	}
	return parents, nil
}

// vibeMembers is the part of the pool a vibe plays from. The mix (named for
// the room, as in "Office Mix") is the whole pool.
func (s *Server) vibeMembers(pool []vibeTrack, name string) []vibeTrack {
	if name == s.MixName() {
		return pool
	}
	norm := normGenre(name)
	var out []vibeTrack
	for _, t := range pool {
		if t.genres[norm] {
			out = append(out, t)
		}
	}
	return out
}

// vibeName is the vibe's display name, or "" when it can't play right now.
func (s *Server) vibeName(raw string) (string, error) {
	pool, err := s.vibePool()
	if err != nil {
		return "", err
	}
	if mix := s.MixName(); normGenre(raw) == normGenre(mix) {
		if len(pool) == 0 {
			return "", nil
		}
		return mix, nil
	}
	name, ok := s.genres.lookup(raw)
	if !ok || len(s.vibeMembers(pool, name)) < vibeMinimum {
		return "", nil
	}
	return name, nil
}

// vibes lists the picker's cards: the mix, then the genres with the most
// playable tracks.
func (s *Server) vibes(e *core.RequestEvent) (any, error) {
	pool, err := s.vibePool()
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, t := range pool {
		for norm := range t.genres {
			counts[norm]++
		}
	}
	var names []string
	if err := s.db().NewQuery(`SELECT name FROM genres`).Column(&names); err != nil {
		return nil, err
	}
	var genres []string
	for _, name := range names {
		if counts[normGenre(name)] >= vibeMinimum {
			genres = append(genres, name)
		}
	}
	parents, err := s.genreParents()
	if err != nil {
		return nil, err
	}
	depth := func(name string) int {
		d := 0
		for norm := parents[normGenre(name)]; norm != "" && d < 8; norm = parents[norm] {
			d++
		}
		return d
	}
	// Largest first; between equals the more specific, so a duplicate drops the broader one.
	sort.SliceStable(genres, func(i, j int) bool {
		a, b := counts[normGenre(genres[i])], counts[normGenre(genres[j])]
		if a != b {
			return a > b
		}
		if da, db := depth(genres[i]), depth(genres[j]); da != db {
			return da > db
		}
		return genres[i] < genres[j]
	})
	out := []M{}
	if len(pool) > 0 {
		out = append(out, With(s.vibeCard(s.MixName(), pool), "mix", true))
	}
	for _, name := range s.distinctVibes(pool, genres, parents) {
		out = append(out, s.vibeCard(name, s.vibeMembers(pool, name)))
	}
	return M{"vibes": out}, nil
}

// distinctVibes keeps the genres (largest first) that would play something
// different: not nearly the whole pool, and not mostly the same tracks as a
// genre already kept. Of two alike, a sub-genre replaces its parent (House
// rather than Electronic), since it says more about what will play.
func (s *Server) distinctVibes(pool []vibeTrack, ranked []string, parents map[string]string) []string {
	ancestor := func(of, name string) bool {
		norm, target := parents[normGenre(of)], normGenre(name)
		for depth := 0; norm != "" && depth < 8; depth++ {
			if norm == target {
				return true
			}
			norm = parents[norm]
		}
		return false
	}
	var kept []string
	var keptSets []map[string]bool
	for _, name := range ranked {
		if len(kept) == maxVibes {
			break
		}
		members := map[string]bool{}
		for _, t := range s.vibeMembers(pool, name) {
			members[t.key] = true
		}
		if len(pool) >= 2*vibeMinimum && float64(len(members)) >= vibeWhole*float64(len(pool)) {
			continue
		}
		duplicate := false
		for i, other := range keptSets {
			shared := 0
			for key := range members {
				if other[key] {
					shared++
				}
			}
			if float64(shared) >= vibeOverlap*float64(len(members)+len(other)-shared) {
				if ancestor(name, kept[i]) {
					kept[i], keptSets[i] = name, members
				}
				duplicate = true
				break
			}
		}
		if !duplicate {
			kept = append(kept, name)
			keptSets = append(keptSets, members)
		}
	}
	return kept
}

func (s *Server) vibeCard(name string, members []vibeTrack) M {
	// The room's favourites explain a vibe best; newest first among equals.
	ranked := append([]vibeTrack(nil), members...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].likes != ranked[j].likes {
			return ranked[i].likes > ranked[j].likes
		}
		return ranked[i].addedAt > ranked[j].addedAt
	})
	examples, artists := []M{}, map[string]bool{}
	for _, t := range ranked {
		artist := strings.ToLower(Str(t.track, "artist"))
		if artists[artist] && len(ranked) > vibeExamples {
			continue
		}
		artists[artist] = true
		examples = append(examples, M{"title": Str(t.track, "title"), "artist": Str(t.track, "artist")})
		if len(examples) == vibeExamples {
			break
		}
	}
	return M{"name": name, "count": len(members), "examples": examples}
}

// Each downvote quarters the weight. Further votes take it out of rotation.
var rotationWeights = [...]int{16, 4, 1}

func (t vibeTrack) weight() int { return rotationWeights[t.downvotes] * (1 + t.likes) }

// pickVibeTrack chooses the vibe's next track: never one played recently or
// by the artist just heard, where the pool allows; likes make a track more
// likely without always choosing the favourite.
func (s *Server) pickVibeTrack(name string, recent []string, lastArtist string) (M, string, error) {
	pool, err := s.vibePool()
	if err != nil {
		return nil, "", err
	}
	members := s.vibeMembers(pool, name)
	played := map[string]bool{}
	// Remember at most half the vibe, so a small one still has a choice.
	if keep := min(len(recent), len(members)/2); keep > 0 {
		for _, key := range recent[len(recent)-keep:] {
			played[key] = true
		}
	}
	lastArtist = strings.ToLower(lastArtist)
	fresh := func(t vibeTrack) bool { return !played[t.key] }
	otherArtist := func(t vibeTrack) bool { return fresh(t) && strings.ToLower(Str(t.track, "artist")) != lastArtist }
	for _, keep := range []func(vibeTrack) bool{otherArtist, fresh, func(vibeTrack) bool { return true }} {
		var choices []vibeTrack
		total := 0
		for _, t := range members {
			if keep(t) {
				choices = append(choices, t)
				total += t.weight()
			}
		}
		if len(choices) == 0 {
			continue
		}
		pick := rand.IntN(total)
		for _, t := range choices {
			if pick -= t.weight(); pick < 0 {
				return s.WithArt(t.track), t.key, nil
			}
		}
	}
	return nil, "", nil
}

// remember adds a pick to a vibe's recent list.
func remember(recent []any, key string) []any {
	out := append(append([]any{}, recent...), key)
	if len(out) > vibeMemory {
		out = out[len(out)-vibeMemory:]
	}
	return out
}

func anyStrings(values []any) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, AnyStr(v))
	}
	return out
}

// dispatchVibe starts the vibe's next track when the queue is empty. A vibe
// track has no request row (its id is 0), so it never uses anyone's turn.
// It reports whether it decided what happens next.
func (e *Playback) dispatchVibe() (bool, error) {
	vibe := e.vibe()
	if vibe == nil {
		return false, nil
	}
	name := Str(vibe, "name")
	recent := List(vibe, "recent")
	var track M
	var key string
	var err error
	next := vibe
	if vibe["config"] != nil {
		// A Vibe Studio vibe: the engine chooses, and keeps its session with the vibe.
		track, key, next, err = e.s.pickStudioTrack(vibe)
	} else {
		track, key, err = e.s.pickVibeTrack(name, anyStrings(recent), Str(vibe, "artist"))
		if track != nil {
			next = With(vibe, "recent", remember(recent, key), "artist", Str(track, "artist"))
		}
	}
	if err != nil {
		return false, err
	}
	if track == nil {
		if Bool(vibe, "default") {
			// The default vibe can't play today: radio or waiting takes over.
			e.Save("vibe", M{"session": Str(vibe, "session"), "off": true})
			return false, nil
		}
		if err := e.stopRadio(); err != nil {
			return false, err
		}
		e.Save("mode", "waiting", "current", nil, "message", "Nothing in "+name+" can play right now.")
		return true, nil
	}
	if err := e.stopRadio(); err != nil {
		return false, err
	}
	e.logf("vibe_select mono=%.6f vibe=%q track=%s", e.s.Mono(), name, key)
	return true, e.startReserved(M{"id": 0.0, "person": "", "name": name, "vibe": name, "vibeBy": Str(vibe, "by"), "track": track,
		"vibeKey": key, "observed": false, "seek": 0.0, "duration": 0.0, "stops": 0.0},
		"vibe", next)
}

// SetVibe chooses the vibe that fills the gaps between requests, or clears it
// with "" (the current track finishes either way). Choosing one when nothing
// plays starts it now; otherwise it waits for the queue to clear, and takes
// over from radio at the next track boundary. Playback from another device is
// left alone.
func (e *Playback) SetVibe(raw, person string) (M, error) {
	if e.s.Cfg.ReadOnly {
		return nil, userErr("Playback is disabled in this read-only instance.")
	}
	name := ""
	if raw != "" {
		var err error
		if name, err = e.s.vibeName(raw); err != nil {
			return nil, err
		}
		if name == "" {
			return nil, userErr("That vibe has nothing to play right now.")
		}
	}
	return e.applyVibe(name, func(previous M) M {
		if previous != nil && Str(previous, "name") == name && previous["config"] == nil {
			return previous
		}
		return M{"name": name, "session": e.s.QueueSession(), "recent": []any{}, "artist": "", "by": person}
	}, person)
}

// applyVibe makes the vibe built by make (given the current one) the room's
// vibe, or clears it when name is "". It starts playback when nothing plays.
func (e *Playback) applyVibe(name string, make func(previous M) M, person string) (M, error) {
	previous := ""
	err := func() error {
		e.gate.Lock()
		defer e.gate.Unlock()
		previous = Str(e.vibe(), "name")
		if name == "" {
			// Off for the rest of the session, default vibe included.
			e.Save("vibe", M{"session": e.s.QueueSession(), "off": true})
			return nil
		}
		// A vibe someone chooses is theirs, not the default vibe any more.
		vibe := With(make(e.vibe()), "default", nil)
		if !Bool(e.state, "enabled") {
			state, err := e.s.FetchVolumio("getState", nil, 0)
			if err != nil {
				return err
			}
			if in(Str(state, "status"), "play", "pause") {
				return userErr("Something else is playing on the speakers.")
			}
			if err := e.Release("Starting " + name + "."); err != nil {
				return err
			}
			e.Save("enabled", true, "error", "", "vibe", vibe)
			return e.dispatch()
		}
		e.Save("vibe", vibe)
		if e.current() == nil && !in(Str(e.autoplay(), "status"), "playing", "paused") {
			return e.dispatch()
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	switch {
	case name == "" && previous != "":
		e.s.Plays.Event("vibe-off", person, M{"vibe": previous}, false)
	case name != "" && name != previous:
		e.s.Plays.Event("vibe-on", person, M{"vibe": name, "replaced": previous}, false)
	}
	return e.s.GetQueue()
}

// skipVibeTrack moves past a vibe track that would not start, unless the
// vibe keeps failing: then the jukebox stops, as it does for requests.
func (e *Playback) skipVibeTrack(reason string) error {
	if current := e.current(); current != nil && !Bool(current, "observed") {
		e.s.Plays.Failed(current, reason)
	}
	vibe := e.vibe()
	failures := Num(vibe, "failures") + 1
	if vibe == nil || failures >= 3 {
		if err := e.Release("Playback paused. Start the jukebox to try again."); err != nil {
			return err
		}
		e.Save("error", reason)
		return nil
	}
	e.Save("vibe", With(vibe, "failures", failures), "current", nil, "mode", "waiting", "error", reason)
	return e.dispatch()
}
