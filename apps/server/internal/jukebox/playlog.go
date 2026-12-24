package jukebox

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/security"
)

// The play log: what actually came out of the speakers, and what people did
// around it. Track Record and the stats are built from it.
//
//   - plays: one row per track heard. `origin` says who chose it (request,
//     vibe, autoplay, outside; a service's own radio carrying on after a Fair
//     Play track is autoplay, like the radio Fair Play starts); `ending` says
//     how it stopped (finished, skipped, stopped, failed, takeover; "" while
//     it plays) and `endedBy` who stopped it. `listened` is seconds heard, pauses excluded. Times are Unix
//     seconds, like the rest of the database. Rows rebuilt from requests made
//     before the log existed are `estimated`.
//   - play_events: start, release, skip, pause, resume, volume, like, unlike,
//     vibe-on, vibe-off, takeover and auto-stop, with who did it and the play
//     it touched.
const (
	Plays      = "plays"
	PlayEvents = "play_events"
)

// A play that ends this close to its end counts as finished.
const finishSlack = 10.0

// How long the volume has to stay still before a change is logged.
const volumeQuiet = 2 * time.Second

type playLog struct {
	s     *Server
	mu    sync.Mutex
	quiet time.Duration

	loaded bool
	stale  *openPlay // left open by the previous run, adopted if it is still playing
	open   *openPlay
	last   lastPlay
	ending *playEnding
	volume *volumeBurst
}

type openPlay struct {
	id, ref, trackKey string
	origin            string
	track             M
	startedAt         float64
	duration          float64
	listened          float64
	seek, seekAt      float64 // last reported position, and when (monotonic)
	playing           bool
	tickAt, savedAt   float64
	peak              float64
}

// lastPlay is the play before the open one: whose it was tells a music
// service carrying on by itself from somebody playing from their phone.
type lastPlay struct {
	origin, service, ending string
	endedAt                 float64 // monotonic
}

// playEnding is why the play `ref` is about to end, when someone or something said so.
type playEnding struct{ ref, reason, person string }

type volumeBurst struct {
	person   string
	from, to float64
	action   string
	timer    *time.Timer
}

// heard is what the speakers are playing, as far as the play log is concerned.
type heard struct {
	ref, origin, person, vibe, vibeBy string
	request                           float64
	track                             M
}

func newPlayLog(s *Server) *playLog { return &playLog{s: s, quiet: volumeQuiet} }

func (l *playLog) off() bool { return l == nil || l.s.Cfg.ReadOnly }

// Sample takes the player's position from a raw event before the engine acts
// on it, so a track that just ended is measured at its last position.
func (l *playLog) Sample(state M) {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sample(l.s.Mono(), state)
}

// Observe reconciles the log with what is playing now. The engine's gate is held.
func (l *playLog) Observe(e *Playback, state M) {
	if l.off() {
		return
	}
	state = l.s.SpotifyPlaybackState(state)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load()
	now := l.s.Mono()
	l.sample(now, state)
	next := l.resolve(e, state)
	if l.open != nil && (next == nil || next.ref != l.open.ref) {
		l.close(now, next)
	}
	if l.stale != nil && (next == nil || next.ref != l.stale.ref) {
		l.closeStale()
	}
	if next != nil && l.open == nil {
		l.start(now, next)
		l.sample(now, state)
	}
	if o := l.open; o != nil && now-o.savedAt >= 30 {
		o.savedAt = now
		l.exec(`UPDATE plays SET listened = {:listened}, duration = {:duration}, peakVolume = {:peak} WHERE id = {:id}`,
			dbx.Params{"listened": round1(o.listened), "duration": o.duration, "peak": o.peak, "id": o.id})
	}
}

// resolve says which play the speakers belong to: the engine's request or
// vibe track, the play already open, native radio, or (when the jukebox is
// off) something played from outside Fair Play.
func (l *playLog) resolve(e *Playback, state M) *heard {
	active := in(Str(state, "status"), "play", "pause") && (Truthy(state["uri"]) || Truthy(state["title"]))
	if current := e.current(); current != nil && Bool(current, "observed") {
		return currentHeard(current)
	}
	if l.open != nil && active && l.s.SameTrack(state, l.open.track) {
		return &heard{ref: l.open.ref}
	}
	if l.stale != nil && active && l.s.SameTrack(state, l.stale.track) {
		return &heard{ref: l.stale.ref}
	}
	if radio := Obj(e.autoplay(), "current"); radio != nil && Str(e.state, "mode") == "autoplay" && active && l.s.SameTrack(state, radio) {
		return &heard{ref: "autoplay:" + trackID(radio), origin: "autoplay", track: radio}
	}
	if active && !Bool(e.state, "enabled") {
		track := M{"title": state["title"], "artist": state["artist"], "album": state["album"], "uri": state["uri"],
			"service": state["service"], "duration": state["duration"], "albumart": state["albumart"]}
		return &heard{ref: "outside:" + trackID(track), origin: "outside", track: track}
	}
	return nil
}

// currentHeard identifies the engine's current track: a request by its
// number, a vibe track by the moment it was dispatched.
func currentHeard(current M) *heard {
	track := Obj(current, "track")
	if vibe := Str(current, "vibe"); vibe != "" {
		return &heard{ref: fmt.Sprintf("vibe:%s:%v", trackID(track), current["dispatch_started"]), origin: "vibe",
			vibe: vibe, vibeBy: Str(current, "vibeBy"), track: track}
	}
	id := Num(current, "id")
	return &heard{ref: fmt.Sprintf("request:%d", int64(id)), origin: "request", request: id, person: Str(current, "person"), track: track}
}

func trackID(track M) string {
	if uri := Str(track, "uri"); uri != "" {
		return uri
	}
	return Str(track, "service") + ":" + Str(track, "title")
}

// sample moves listening time on and reads the position, length and volume
// of the open play from a player state.
func (l *playLog) sample(now float64, state M) {
	o := l.open
	if o == nil {
		return
	}
	l.advance(now)
	same := l.s.SameTrack(state, o.track)
	o.playing = same && Str(state, "status") == "play"
	if !same {
		return
	}
	if Has(state, "seek") {
		o.seek, o.seekAt = Num(state, "seek")/1000, now
	}
	if duration := Num(state, "duration"); duration > 0 {
		o.duration = duration
	}
	if o.playing && !Bool(state, "mute") {
		o.peak = math.Max(o.peak, Num(state, "volume"))
	}
}

func (l *playLog) advance(now float64) {
	o := l.open
	if o.playing {
		o.listened += math.Max(0, now-o.tickAt)
		// A stalled player can say "play" for hours: nobody hears more of a track than there is.
		if o.duration > 0 {
			o.listened = math.Min(o.listened, o.duration)
		}
	}
	o.tickAt = now
}

func (l *playLog) position(now float64) float64 {
	o := l.open
	if o.playing {
		return o.seek + now - o.seekAt
	}
	return o.seek
}

func (l *playLog) start(now float64, h *heard) {
	if l.stale != nil && l.stale.ref == h.ref {
		l.open, l.stale = l.stale, nil
		l.open.tickAt, l.open.savedAt, l.open.seekAt = now, now, now
		return
	}
	track := playTrack(h.track)
	key, _ := likeIdentity(Str(track, "uri"), Str(track, "service"))
	genres := l.genres(key)
	taken := false
	if h.origin == "outside" {
		if l.carriesOn(now, h) {
			h.origin = "autoplay"
		} else {
			// One takeover for a stretch from outside, however many tracks it runs to.
			taken = l.last.origin != "outside"
		}
	}
	o := &openPlay{id: newRecordID(), ref: h.ref, origin: h.origin, trackKey: key, track: h.track, startedAt: l.s.Wall(),
		duration: Num(track, "duration"), tickAt: now, savedAt: now, seekAt: now}
	raw, _ := json.Marshal(track)
	tags, _ := json.Marshal(genres)
	l.exec(`INSERT INTO plays (id, startedAt, endedAt, listened, duration, ref, trackKey, track, genres, origin, request,
		person, vibe, vibeBy, ending, endedBy, peakVolume, session, estimated)
		VALUES ({:id}, {:started}, 0, 0, {:duration}, {:ref}, {:key}, {:track}, {:genres}, {:origin}, {:request},
		{:person}, {:vibe}, {:vibeBy}, '', '', 0, {:session}, 0)`,
		dbx.Params{"id": o.id, "started": o.startedAt, "duration": o.duration, "ref": h.ref, "key": key, "track": string(raw),
			"genres": string(tags), "origin": h.origin, "request": int64(h.request), "person": h.person, "vibe": h.vibe,
			"vibeBy": h.vibeBy, "session": l.s.SessionKey()})
	l.open = o
	if taken {
		l.event("takeover", "", M{"title": track["title"], "artist": track["artist"]}, true)
	}
}

// carriesOn reports whether music Fair Play didn't start is the service's own
// radio following its last track: the same service, straight after a track
// that played out.
func (l *playLog) carriesOn(now float64, h *heard) bool {
	played := l.last.origin == "autoplay" || (in(l.last.origin, "request", "vibe") && l.last.ending == "finished")
	return played && l.last.ending != "takeover" &&
		serviceOf(h.track) == l.last.service && now-l.last.endedAt <= carryGap
}

// serviceOf is a track's service; Spotify goes by two names.
func serviceOf(track M) string {
	if service := Str(track, "service"); service != "spotify" {
		return service
	}
	return "spop"
}

// Outside reports whether what plays was put on from outside Fair Play.
func (l *playLog) Outside() bool {
	if l.off() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open != nil && l.open.origin == "outside"
}

// Playing reports whether the log is following a play.
func (l *playLog) Playing() bool {
	if l.off() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open != nil
}

// close ends the open play. A reason given beforehand wins unless the track
// played out anyway; otherwise it finished, was taken over, stopped, or was
// skipped from outside Fair Play.
func (l *playLog) close(now float64, next *heard) {
	o := l.open
	l.advance(now)
	reason, by := "", ""
	if l.ending != nil && l.ending.ref == o.ref {
		reason, by = l.ending.reason, l.ending.person
		l.ending = nil
	}
	finished := o.duration > 0 && (l.position(now) >= o.duration-finishSlack || o.listened >= o.duration-finishSlack)
	switch {
	case finished && (reason == "" || reason == "stopped" || reason == "takeover"):
		reason, by = "finished", ""
	case reason != "":
	case next != nil && next.origin == "outside":
		reason = "takeover"
	case next == nil:
		reason = "stopped"
	default:
		reason = "skipped"
	}
	l.exec(`UPDATE plays SET endedAt = {:ended}, listened = {:listened}, duration = {:duration}, peakVolume = {:peak},
		ending = {:ending}, endedBy = {:by} WHERE id = {:id}`,
		dbx.Params{"ended": l.s.Wall(), "listened": round1(o.listened), "duration": o.duration, "peak": o.peak,
			"ending": reason, "by": by, "id": o.id})
	l.last = lastPlay{origin: o.origin, service: serviceOf(o.track), ending: reason, endedAt: now}
	l.open = nil
}

// load picks up a play the previous run left open; any older ones end where their listening did.
func (l *playLog) load() {
	if l.loaded {
		return
	}
	l.loaded = true
	var rows []struct {
		ID        string  `db:"id"`
		Ref       string  `db:"ref"`
		Origin    string  `db:"origin"`
		TrackKey  string  `db:"trackKey"`
		Track     string  `db:"track"`
		StartedAt float64 `db:"startedAt"`
		Listened  float64 `db:"listened"`
		Duration  float64 `db:"duration"`
		Peak      float64 `db:"peakVolume"`
	}
	l.s.mu.RLock()
	err := l.s.db().NewQuery(`SELECT id, ref, origin, trackKey, track, startedAt, listened, duration, peakVolume FROM plays
		WHERE endedAt = 0 ORDER BY startedAt DESC`).All(&rows)
	l.s.mu.RUnlock()
	if err != nil {
		l.s.App.Logger().Warn("play log", "error", err)
		return
	}
	for i, row := range rows {
		track := M{}
		_ = json.Unmarshal([]byte(row.Track), &track)
		o := &openPlay{id: row.ID, ref: row.Ref, origin: row.Origin, trackKey: row.TrackKey, track: track, startedAt: row.StartedAt,
			listened: row.Listened, duration: row.Duration, peak: row.Peak}
		if i == 0 {
			l.stale = o
			continue
		}
		l.endStale(o)
	}
}

func (l *playLog) closeStale() {
	l.endStale(l.stale)
	l.last = lastPlay{origin: l.stale.origin, service: serviceOf(l.stale.track), endedAt: l.s.Mono()}
	l.stale = nil
}

func (l *playLog) endStale(o *openPlay) {
	reason := "stopped"
	if o.duration > 0 && o.listened >= o.duration-finishSlack {
		reason = "finished"
	}
	l.exec(`UPDATE plays SET endedAt = {:ended}, ending = {:ending} WHERE id = {:id}`,
		dbx.Params{"ended": o.startedAt + o.listened, "ending": reason, "id": o.id})
}

// ref names what an action is about to end: the open play, or else the
// engine's current track before it is heard.
func (l *playLog) ref(e *Playback) string {
	if l.open != nil {
		return l.open.ref
	}
	if current := e.current(); current != nil {
		return currentHeard(current).ref
	}
	return ""
}

// Ending records why the current play is about to end, unless a reason was already given.
func (l *playLog) Ending(e *Playback, reason, person string) {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ref := l.ref(e)
	if ref == "" || (l.ending != nil && l.ending.ref == ref) {
		return
	}
	l.ending = &playEnding{ref: ref, reason: reason, person: person}
}

// Forget drops a reason that turned out not to apply (the action failed).
func (l *playLog) Forget(reason string) {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ending != nil && l.ending.reason == reason {
		l.ending = nil
	}
}

// Failed logs a request or vibe track that never started. One skipped before
// it started was never heard, so it is not a play.
func (l *playLog) Failed(current M, message string) {
	if l.off() || current == nil {
		return
	}
	h := currentHeard(current)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ending != nil && l.ending.ref == h.ref {
		l.ending = nil
		return
	}
	track := playTrack(h.track)
	key, _ := likeIdentity(Str(track, "uri"), Str(track, "service"))
	raw, _ := json.Marshal(With(track, "error", Clean(message, 300)))
	tags, _ := json.Marshal(l.genres(key))
	now := l.s.Wall()
	l.exec(`INSERT INTO plays (id, startedAt, endedAt, listened, duration, ref, trackKey, track, genres, origin, request,
		person, vibe, vibeBy, ending, endedBy, peakVolume, session, estimated)
		VALUES ({:id}, {:now}, {:now}, 0, {:duration}, {:ref}, {:key}, {:track}, {:genres}, {:origin}, {:request},
		{:person}, {:vibe}, {:vibeBy}, 'failed', '', 0, {:session}, 0)`,
		dbx.Params{"id": newRecordID(), "now": now, "duration": Num(track, "duration"), "ref": h.ref, "key": key,
			"track": string(raw), "genres": string(tags), "origin": h.origin, "request": int64(h.request), "person": h.person,
			"vibe": h.vibe, "vibeBy": h.vibeBy, "session": l.s.SessionKey()})
}

// Event logs something someone did. `onPlay` ties it to the open play.
func (l *playLog) Event(kind, person string, data M, onPlay bool) {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.event(kind, person, data, onPlay)
}

// Liked logs a like or unlike, tied to the open play when it is that track.
func (l *playLog) Liked(key, person string, liked bool) {
	if l.off() {
		return
	}
	kind := "unlike"
	if liked {
		kind = "like"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.event(kind, person, M{"trackKey": key}, l.open != nil && l.open.trackKey == key)
}

func (l *playLog) event(kind, person string, data M, onPlay bool) {
	play := ""
	if onPlay && l.open != nil {
		play = l.open.id
	}
	raw, _ := json.Marshal(data)
	if data == nil {
		raw = []byte("{}")
	}
	l.exec(`INSERT INTO play_events (id, at, kind, person, play, session, data)
		VALUES ({:id}, {:at}, {:kind}, {:person}, {:play}, {:session}, {:data})`,
		dbx.Params{"id": newRecordID(), "at": l.s.Wall(), "kind": kind, "person": person, "play": play,
			"session": l.s.SessionKey(), "data": string(raw)})
}

// Volume logs a volume change once it settles: a run of changes by one
// person becomes a single event from where it started to where it stopped.
func (l *playLog) Volume(person string, from, to float64, action string) {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.volume; b != nil && b.person == person && b.action == action {
		b.to = to
		b.timer.Reset(l.quiet)
		return
	}
	l.flushVolume()
	b := &volumeBurst{person: person, from: from, to: to, action: action}
	b.timer = time.AfterFunc(l.quiet, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.volume == b {
			l.flushVolume()
		}
	})
	l.volume = b
}

// Flush writes a volume change still settling, before the database closes.
func (l *playLog) Flush() {
	if l.off() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.flushVolume()
}

func (l *playLog) flushVolume() {
	b := l.volume
	if b == nil {
		return
	}
	b.timer.Stop()
	l.volume = nil
	if b.action == "set" && b.from == b.to {
		return
	}
	l.event("volume", b.person, M{"from": b.from, "to": b.to, "action": b.action}, true)
}

func (l *playLog) genres(key string) []string {
	if key == "" {
		return []string{}
	}
	var row struct {
		Genres string `db:"genres"`
	}
	l.s.mu.RLock()
	err := l.s.db().NewQuery(`SELECT genres FROM library_tracks WHERE trackKey = {:key}`).Bind(dbx.Params{"key": key}).One(&row)
	l.s.mu.RUnlock()
	genres := []string{}
	if err == nil {
		_ = json.Unmarshal([]byte(row.Genres), &genres)
	}
	return genres
}

func (l *playLog) exec(query string, params dbx.Params) {
	l.s.mu.Lock()
	_, err := l.s.db().NewQuery(query).Bind(params).Execute()
	l.s.mu.Unlock()
	if err != nil {
		l.s.App.Logger().Warn("play log", "error", err)
	}
}

// playTrack is the part of a track worth keeping with its play.
func playTrack(track M) M {
	out := M{}
	for _, k := range []string{"title", "artist", "album", "service", "uri", "duration"} {
		if v, ok := track[k]; ok && v != nil {
			out[k] = v
		}
	}
	art := Str(track, "albumart")
	if art == "" {
		art = Str(track, "art")
	}
	if art != "" {
		out["art"] = art // a raw source; WithArt serves it through the artwork proxy
	}
	return out
}

func newRecordID() string {
	return security.RandomStringWithAlphabet(15, "abcdefghijklmnopqrstuvwxyz0123456789")
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// backfillPlays rebuilds the plays of requests made before the log existed,
// once, while the log is empty: a played request becomes a finished play of
// its full length starting when it was requested, a failed one a failed play.
// All are marked estimated.
func backfillPlays(app core.App) error {
	var count struct {
		N int `db:"n"`
	}
	if err := app.DB().NewQuery(`SELECT count(*) AS n FROM plays`).One(&count); err != nil || count.N > 0 {
		return err
	}
	current := -1.0
	var runtime struct {
		State string `db:"state"`
	}
	if app.DB().NewQuery(`SELECT state FROM runtime WHERE id = {:id}`).Bind(dbx.Params{"id": runtimeID}).One(&runtime) == nil {
		state := M{}
		if json.Unmarshal([]byte(runtime.State), &state) == nil {
			current = NumOr(Obj(state, "current"), "id", -1)
		}
	}
	genres := map[string]string{}
	var tagged []struct {
		Key    string `db:"trackKey"`
		Genres string `db:"genres"`
	}
	if err := app.DB().NewQuery(`SELECT trackKey, genres FROM library_tracks`).All(&tagged); err != nil {
		return err
	}
	for _, row := range tagged {
		genres[row.Key] = row.Genres
	}
	var requests []struct {
		Number  float64 `db:"number"`
		Person  string  `db:"person"`
		Session string  `db:"session"`
		Track   string  `db:"track"`
		Created float64 `db:"created"`
		Played  float64 `db:"played"`
		Error   string  `db:"error"`
	}
	if err := app.DB().NewQuery(`SELECT number, person, session, track, created, played, error FROM requests
		WHERE played IN (1, -1) AND number <> {:current} ORDER BY created`).Bind(dbx.Params{"current": current}).All(&requests); err != nil {
		return err
	}
	return app.RunInTransaction(func(tx core.App) error {
		for _, r := range requests {
			track := M{}
			_ = json.Unmarshal([]byte(r.Track), &track)
			track = playTrack(track)
			key, _ := likeIdentity(Str(track, "uri"), Str(track, "service"))
			tags := genres[key]
			if tags == "" {
				tags = "[]"
			}
			duration := Num(track, "duration")
			ended, listened, ending := r.Created+duration, duration, "finished"
			if r.Played == -1 {
				ended, listened, ending = r.Created, 0, "failed"
				if r.Error != "" {
					track["error"] = r.Error
				}
			}
			raw, _ := json.Marshal(track)
			if _, err := tx.DB().NewQuery(`INSERT INTO plays (id, startedAt, endedAt, listened, duration, ref, trackKey, track,
				genres, origin, request, person, vibe, vibeBy, ending, endedBy, peakVolume, session, estimated)
				VALUES ({:id}, {:started}, {:ended}, {:listened}, {:duration}, {:ref}, {:key}, {:track}, {:genres}, 'request',
				{:request}, {:person}, '', '', {:ending}, '', 0, {:session}, 1)`).
				Bind(dbx.Params{"id": newRecordID(), "started": r.Created, "ended": ended, "listened": listened, "duration": duration,
					"ref": fmt.Sprintf("request:%d", int64(r.Number)), "key": key, "track": string(raw), "genres": tags,
					"request": int64(r.Number), "person": r.Person, "ending": ending, "session": r.Session}).Execute(); err != nil {
				return err
			}
		}
		return nil
	})
}
