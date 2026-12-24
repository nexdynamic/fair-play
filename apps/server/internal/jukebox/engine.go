package jukebox

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"time"

	"github.com/nexdynamic/fair-play/internal/devtrace"
	"github.com/nexdynamic/fair-play/internal/providers/providererrors"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

var modePhases = map[string]string{"off": "disabled", "waiting": "waiting", "starting": "starting", "playing": "playing", "paused": "paused", "autoplay": "autoplay"}

const lostContact = "Lost contact with Volumio. Requests are saved; reconnecting…"

// Playback drives Volumio from the fair queue: it reserves the next request,
// starts it, watches Volumio's pushed states to tell completion from takeover,
// retries and reconnects, and runs native radio when the queue is empty.
//
// Every entry point (Action, HandleEvent, CheckStartup, CheckRetry) holds the
// gate; the methods they call assume it is held. State reads from elsewhere go
// through Snapshot.
type Playback struct {
	spotifyRecovery *spotifyRecovery

	s         *Server
	gate      sync.Mutex
	stateMu   sync.RWMutex
	state     M
	Closed    chan struct{}
	closeOnce sync.Once
	fence     int
	persisted M
	connected bool
	radioSeed any
	loads     loads
	logf      func(format string, args ...any)
}

func newPlayback(s *Server) *Playback {
	return &Playback{
		s: s, Closed: make(chan struct{}),
		state: M{"enabled": false, "mode": "off", "current": nil, "message": "Start the jukebox to play requests.", "error": ""},
		logf:  log.Printf,
	}
}

// Snapshot is a deep copy of the engine state.
func (e *Playback) Snapshot() M {
	e.stateMu.RLock()
	defer e.stateMu.RUnlock()
	return Clone(e.state)
}

// Connected reports whether the engine has seen Volumio since it last lost contact.
func (e *Playback) Connected() bool {
	e.stateMu.RLock()
	defer e.stateMu.RUnlock()
	return e.connected
}

// Close stops the run loop.
func (e *Playback) Close() { e.closeOnce.Do(func() { close(e.Closed) }) }

func (e *Playback) st() M { return e.state }

func (e *Playback) setState(next M) {
	e.stateMu.Lock()
	e.state = next
	e.stateMu.Unlock()
}

func (e *Playback) current() M  { return Obj(e.state, "current") }
func (e *Playback) autoplay() M { return Obj(e.state, "autoplay") }

// vibe is the chosen vibe, if one is filling the gaps between requests.
func (e *Playback) vibe() M { return e.s.effectiveVibe(e.state) }

// gapFiller reports whether something other than provider radio fills an
// empty queue: a vibe takes over from radio at the next track boundary.
func (e *Playback) gapFiller() bool { return e.vibe() != nil }

// heldVibe is the vibe Start returns to after an outside interruption. Like
// the vibe itself, it lasts only for the session it was chosen in.
func (e *Playback) heldVibe() M {
	return e.s.effectiveVibe(M{"vibe": e.state["heldVibe"]})
}

// Save merges changes into the state, persists lifecycle changes and publishes the queue.
func (e *Playback) Save(kv ...any) {
	changes := M{}
	for i := 0; i+1 < len(kv); i += 2 {
		changes[kv[i].(string)] = Normalise(kv[i+1])
	}
	if mode, ok := changes["mode"].(string); ok {
		if _, has := changes["phase"]; !has {
			changes["phase"] = modePhases[mode]
		}
	}
	before := e.state
	e.setState(Merge(e.state, changes))
	tracePlayback(before, e.state)
	// Seek updates belong in memory: only lifecycle changes are written. Each
	// write records where playback stood and when, so a restart can work out
	// the position without position-only writes (see Load).
	meaningful := Clone(e.state)
	if current := Obj(meaningful, "current"); current != nil {
		for _, k := range []string{"seek", "duration", "stops", "sampled"} {
			delete(current, k)
		}
	}
	if radio := Obj(meaningful, "autoplay"); radio != nil {
		for _, k := range []string{"seek", "duration", "sampled"} {
			delete(radio, k)
		}
	}
	if !reflect.DeepEqual(meaningful, e.persisted) {
		raw, _ := json.Marshal(e.positioned())
		e.s.mu.Lock()
		_, err := e.s.db().NewQuery(`INSERT INTO runtime (id, state) VALUES ({:id}, {:state})
			ON CONFLICT(id) DO UPDATE SET state = excluded.state`).Bind(dbx.Params{"id": runtimeID, "state": string(raw)}).Execute()
		e.s.mu.Unlock()
		if err != nil {
			e.logf("runtime save failed: %v", err)
		}
		devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindData, From: "engine", To: "db", Label: "Save playback state"})
		e.persisted = meaningful
	}
	e.s.PublishQueue()
}

// positioned is the state to persist: each playing position moved on to now
// (its sample plus the monotonic time since), stamped with the wall clock.
func (e *Playback) positioned() M {
	state := Clone(e.state)
	now := e.s.Mono()
	for _, key := range []string{"current", "autoplay"} {
		item := Obj(state, key)
		if item == nil || !Has(item, "seek") {
			continue
		}
		seek := Num(item, "seek")
		if Truthy(item["sampled"]) && e.playingNow(key) {
			seek += now - Num(item, "sampled")
		}
		if total := Num(item, "duration"); total > 0 {
			seek = math.Min(seek, total)
		}
		state[key] = With(item, "seek", seek, "positionAt", e.s.Wall())
	}
	return state
}

// playingNow reports whether the current request (key "current") or radio
// ("autoplay") is the one playing.
func (e *Playback) playingNow(key string) bool {
	mode := Str(e.state, "mode")
	if key == "autoplay" {
		return mode == "autoplay" && Str(e.autoplay(), "status") == "playing"
	}
	return mode == "playing"
}

// Load restores the persisted state after a restart.
func (e *Playback) Load() error {
	var row struct {
		State string `db:"state"`
	}
	err := e.s.db().NewQuery(`SELECT state FROM runtime WHERE id = {:id}`).Bind(dbx.Params{"id": runtimeID}).One(&row)
	if err == nil && row.State != "" {
		var saved M
		if json.Unmarshal([]byte(row.State), &saved) == nil {
			state := Merge(e.state, saved)
			// An older release kept the reauthorisation warning even after a manual reconnect.
			issue := Obj(state, "providerIssue")
			if e.spotifyRecovery != nil && Str(issue, "service") == "spotify" &&
				strings.Contains(strings.ToLower(Str(issue, "message")), "re-authorize") && e.spotifyRecovery.status() == 200 {
				delete(state, "providerIssue")
			}
			delete(state, "tidal_mix")
			if Str(Obj(state, "autoplay"), "kind") == "tidal-mix" {
				state = With(state, "autoplay", nil, "enabled", false, "mode", "off", "phase", "disabled")
			}
			markLoadedLost(state)
			e.s.restorePosition(state)
			if radio := Obj(state, "autoplay"); radio != nil {
				delete(radio, "sampled")
				radio["recovering"] = true
			}
			if current := Obj(state, "current"); current != nil {
				delete(current, "dispatch_started")
				delete(current, "sampled") // Monotonic epochs cannot survive process/reboot recovery.
				if e.s.isCatalogue(Str(Obj(current, "track"), "service")) {
					current["needs_validation"] = true
				}
			}
			e.setState(state)
		}
	}
	// Recover a reservation if the process exited before runtime was saved.
	currentID := NumOr(e.current(), "id", -1)
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	_, err = e.s.db().NewQuery(`UPDATE requests SET played = 0 WHERE played = 2 AND number <> {:id}`).Bind(dbx.Params{"id": currentID}).Execute()
	return err
}

func (e *Playback) setPlayed(id any, played int, where string) (int64, error) {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	result, err := e.s.db().NewQuery(`UPDATE requests SET played = {:played} WHERE number = {:id}` + where).
		Bind(dbx.Params{"played": played, "id": ToFloat(id)}).Execute()
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (e *Playback) playable() (bool, error) {
	queue, err := e.s.PlayableQueue()
	return len(queue) > 0, err
}

func (e *Playback) offer(kind string, payload any) {
	if e.s.Live != nil {
		e.s.Live.Offer(Event{Kind: kind, Revision: e.s.Live.Revision(), Payload: payload, Trace: devtrace.Default.Ambient().Trace})
	}
}

func (e *Playback) fresh() (M, error) {
	state, err := e.s.Live.Fresh()
	if err != nil {
		return nil, err
	}
	e.fence = e.s.Live.Revision()
	return state, nil
}

func isTransport(err error) bool { return errors.Is(err, ErrTransport) || IsVolumioError(err) }

// Release gives Volumio back: the current request (if it never played) waits again.
func (e *Playback) Release(message string) error {
	e.s.Plays.Ending(e, releaseReason(message), "")
	e.abandonLoad()
	current := e.current()
	if current != nil && !Bool(current, "observed") {
		if _, err := e.setPlayed(current["id"], 0, ` AND played = 2`); err != nil {
			return err
		}
	}
	if err := e.stopRadio(); err != nil {
		return err
	}
	// Remember a vibe that something else cut off, so Start can return to it.
	// Stopping the jukebox and choosing or clearing a vibe forget it.
	held := e.state["heldVibe"]
	if vibe := e.vibe(); vibe != nil && !Bool(vibe, "default") {
		held = With(vibe, "failures", 0.0)
	}
	e.Save("enabled", false, "mode", "off", "current", nil, "vibe", nil, "heldVibe", held, "message", message)
	return nil
}

func (e *Playback) stopRadio() error {
	session := e.autoplay()
	if Str(session, "kind") == "spotify-native" && e.s.Spotify != nil {
		e.s.Spotify.Close()
	}
	restored := true
	if e.s.Live != nil && !e.s.Cfg.ReadOnly && session != nil && Bool(session, "changed") {
		if err := e.s.Radio.Restore(e.s.Live, session); err != nil {
			if !errors.Is(err, ErrTransport) {
				return err
			}
			restored = false
		}
	}
	if len(session) > 0 {
		e.Save("autoplay", With(session, "status", "off", "changed", !restored, "current", nil, "tracks", []any{}))
	}
	return nil
}

func (e *Playback) armRadio(track M) error {
	if e.s.Live == nil || !e.s.autoplayOn() || !e.s.ServiceEnabled(Str(track, "service")) {
		return nil
	}
	if waiting, err := e.playable(); err != nil || waiting || e.gapFiller() {
		return err
	}
	session := e.autoplay()
	if session != nil && equalAny(Obj(session, "seed")["uri"], track["uri"]) && !in(Str(session, "status"), "off", "failed") {
		return nil
	}
	err := func() error {
		var err error
		if in(Str(track, "service"), "spop", "spotify") {
			session, err = e.s.Spotify.Prepare(track, func(proof M) { e.offer("spotify", proof) })
		} else {
			session, err = e.s.Radio.Prepare(e.s.Live, track)
		}
		if err != nil {
			return err
		}
		if Str(session, "status") == "armed" {
			e.Save("autoplay", With(session, "status", "preparing"))
		} else {
			e.Save("autoplay", session)
		}
		if Str(session, "kind") != "spotify-native" {
			if err := e.s.Radio.Enable(e.s.Live, session); err != nil {
				return err
			}
		}
		e.Save("autoplay", session)
		if Str(session, "kind") != "spotify-native" {
			items, err := e.s.Live.NativeQueue()
			if err != nil {
				return err
			}
			return e.updateRadioQueue(items)
		}
		return nil
	}()
	var user *UserError
	if err != nil && (isTransport(err) || errors.As(err, &user) || errors.Is(err, ErrSpotifyUnavailable)) {
		status := "failed"
		if errors.Is(err, ErrSpotifyUnavailable) {
			status = "unavailable"
		}
		e.Save("autoplay", With(session, "service", track["service"], "status", status, "message", err.Error()))
		return nil
	}
	return err
}

func (e *Playback) updateRadioQueue(items []M) error {
	session := e.autoplay()
	if session == nil || Str(session, "kind") == "spotify-native" || !in(Str(session, "status"), "armed", "starting", "playing", "paused") {
		return nil
	}
	position := 0
	if e.s.Live != nil {
		snapshot, err := e.s.Live.Snapshot()
		if err != nil {
			return err
		}
		position = int(math.Max(0, math.Trunc(Num(snapshot, "position"))))
	}
	baseline := map[string]bool{}
	for _, uri := range List(session, "baseline") {
		baseline[AnyStr(uri)] = true
	}
	tracks, seen := []any{}, map[string]bool{}
	currentURI := Obj(session, "current")["uri"]
	for i := position; i < len(items); i++ {
		item := items[i]
		if !in(Str(item, "type"), "song", "track") {
			continue
		}
		if !equalAny(item["service"], session["service"]) || baseline[AnyStr(item["uri"])] {
			continue
		}
		track, err := e.s.RequestTrack(item)
		if err != nil {
			var user *UserError
			var source *SourceError
			if errors.As(err, &user) || errors.As(err, &source) {
				continue
			}
			return err
		}
		if equalAny(track["uri"], currentURI) || seen[Str(track, "uri")] {
			continue
		}
		seen[Str(track, "uri")] = true
		tracks = append(tracks, e.s.WithArt(track))
	}
	if len(tracks) > 200 {
		tracks = tracks[:200]
	}
	e.Save("autoplay", With(session, "tracks", tracks))
	return nil
}

func (e *Playback) matches(state, track M) bool {
	return track != nil && e.s.Radio != nil && e.s.Radio.Matches(state, track)
}

func firstMatch(e *Playback, state M, tracks []any) (M, int) {
	for i, t := range tracks {
		if track, ok := t.(M); ok && e.matches(state, track) {
			return track, i
		}
	}
	return nil, -1
}

func (e *Playback) observeRadio(state M, verified bool) (bool, error) {
	session := e.autoplay()
	if session == nil || !in(Str(session, "status"), "armed", "starting", "playing", "paused") {
		return false, nil
	}
	if Bool(state, "volatile") || strings.HasSuffix(AnyStr(state["service"]), "connect") {
		return true, e.Release("Direct Connect took over. Requests are saved.")
	}
	if Str(session, "kind") == "spotify-native" {
		return e.observeSpotifyRadio(state, session)
	}
	current := Obj(session, "current")
	matchesCurrent := e.matches(state, current)
	nextTrack, nextIndex := firstMatch(e, state, List(session, "tracks"))
	status := Str(state, "status")
	if !matchesCurrent && in(status, "play", "pause") {
		// Delayed queue/state events cannot release an active radio track.
		if !verified {
			fresh, err := e.s.Live.Fresh()
			if err != nil {
				return false, err
			}
			return e.observeRadio(fresh, true)
		}
		items, err := e.s.Live.NativeQueue()
		if err != nil {
			return false, err
		}
		if err := e.updateRadioQueue(items); err != nil {
			return false, err
		}
		session = e.autoplay()
		nextTrack, nextIndex = firstMatch(e, state, List(session, "tracks"))
	}
	if in(status, "play", "pause") && (matchesCurrent || nextTrack != nil) {
		if !matchesCurrent && !Bool(session, "recovering") {
			waiting, err := e.playable()
			if err != nil {
				return false, err
			}
			if waiting || e.gapFiller() {
				if err := e.stopRadio(); err != nil {
					return false, err
				}
				return true, e.dispatch()
			}
		}
		track := current
		if !matchesCurrent {
			track = nextTrack
		}
		remaining := List(session, "tracks")
		if nextTrack != nil && nextIndex >= 0 {
			remaining = remaining[nextIndex+1:]
		}
		radioStatus := "playing"
		if status == "pause" {
			radioStatus = "paused"
		}
		duration := Num(state, "duration")
		if duration == 0 {
			duration = Num(track, "duration")
		}
		e.Save("current", nil, "mode", "autoplay", "error", "", "message", "", "autoplay", With(session,
			"status", radioStatus, "current", track, "recovering", false, "tracks", remaining,
			"sampled", e.s.Mono(), "seek", Num(state, "seek")/1000, "duration", duration))
		return true, nil
	}
	if status == "stop" {
		fresh, err := e.fresh()
		if err != nil {
			return false, err
		}
		if Str(fresh, "status") != "stop" {
			return e.observeRadio(fresh, false)
		}
		if current != nil {
			position := math.Max(Num(state, "seek")/1000, Num(session, "seek"))
			if Str(session, "status") == "playing" && Truthy(session["sampled"]) {
				position = math.Max(position, Num(session, "seek")+e.s.Mono()-Num(session, "sampled"))
			}
			if !Truthy(session["duration"]) || position < Num(session, "duration")-2 {
				return true, e.Release("Radio stopped before the track ended. Requests are saved.")
			}
		}
		waiting, err := e.playable()
		if err != nil {
			return false, err
		}
		if waiting || e.gapFiller() {
			if err := e.stopRadio(); err != nil {
				return false, err
			}
			return true, e.dispatch()
		}
		// Native autoplay fetches asynchronously after MPD stops. Give it
		// a bounded window, never restart radio or replay the seed.
		e.Save("current", nil, "mode", "autoplay", "autoplay", With(session, "status", "starting", "current", nil, "deadline", e.deadline(session)))
		return true, nil
	}
	if current != nil || e.current() == nil {
		return true, e.Release("Playback changed outside native radio. Requests are saved.")
	}
	return false, nil
}

// deadline is session.get('deadline') or time.time()+20.
func (e *Playback) deadline(session M) any {
	if Truthy(session["deadline"]) {
		return session["deadline"]
	}
	return e.s.Wall() + 20
}

func (e *Playback) radioIsComplete(state, session M) bool {
	position := math.Max(Num(state, "seek")/1000, Num(session, "seek"))
	if Str(session, "status") == "playing" && Truthy(session["sampled"]) {
		position = math.Max(position, Num(session, "seek")+e.s.Mono()-Num(session, "sampled"))
	}
	total := Num(state, "duration")
	if total == 0 {
		total = Num(session, "duration")
	}
	return total != 0 && position >= total-2
}

func (e *Playback) observeSpotifyRadio(state, session M) (bool, error) {
	if Bool(state, "_spotify_external") {
		return true, e.Release("Spotify Connect took over. Requests are saved.")
	}
	current := Obj(session, "current")
	matches := e.matches(state, current)
	status := Str(state, "status")
	if in(status, "play", "pause") {
		if !matches {
			if !e.s.Spotify.Confirms(AnyStr(state["uri"])) {
				// The seed is still human-owned; ordinary observation handles it.
				if own := e.current(); own != nil && e.s.SameTrack(state, Obj(own, "track")) {
					return false, nil
				}
				if current == nil && equalAny(state["uri"], Obj(session, "seed")["uri"]) {
					e.Save("current", nil, "mode", "autoplay", "autoplay", With(session, "status", "starting", "deadline", e.deadline(session)))
					return true, nil
				}
				return true, e.Release("Spotify playback changed outside native radio. Requests are saved.")
			}
			waiting, err := e.playable()
			if err != nil {
				return false, err
			}
			if (waiting || e.gapFiller()) && e.s.Spotify.AtBoundary(AnyStr(state["uri"])) {
				if err := e.stopRadio(); err != nil {
					return false, err
				}
				return true, e.dispatch()
			}
			track, err := e.s.RequestTrack(With(state, "service", session["service"]))
			if err != nil {
				var user *UserError
				if errors.As(err, &user) {
					return true, e.Release("Spotify returned an invalid radio track.")
				}
				return false, err
			}
			current = e.s.WithArt(track)
		}
		radioStatus := "playing"
		if status == "pause" {
			radioStatus = "paused"
		}
		duration := Num(state, "duration")
		if duration == 0 {
			duration = Num(current, "duration")
		}
		e.Save("current", nil, "mode", "autoplay", "message", "", "error", "", "autoplay", With(session,
			"status", radioStatus, "current", current, "recovering", false, "deadline", nil, "sampled", e.s.Mono(),
			"seek", Num(state, "seek")/1000, "duration", duration))
		return true, nil
	}
	if status == "stop" {
		fresh, err := e.s.Live.Fresh()
		if err != nil {
			return false, err
		}
		confirmed := e.s.SpotifyPlaybackState(fresh)
		e.fence = e.s.Live.Revision()
		if Str(confirmed, "status") != "stop" {
			return e.observeSpotifyRadio(confirmed, session)
		}
		waiting, err := e.playable()
		if err != nil {
			return false, err
		}
		if current != nil && !e.radioIsComplete(state, session) {
			return true, e.Release("Spotify radio stopped before the track ended. Requests are saved.")
		} else if waiting || e.gapFiller() {
			if err := e.stopRadio(); err != nil {
				return false, err
			}
			return true, e.dispatch()
		}
		e.Save("current", nil, "mode", "autoplay", "autoplay", With(session, "status", "starting", "current", nil, "deadline", e.deadline(session)))
		return true, nil
	}
	return false, nil
}

// Fail marks the current request failed; message is the reason shown beside its title.
func (e *Playback) Fail(message string) error {
	e.abandonLoad()
	current := e.current()
	if current != nil && Bool(current, "observed") {
		e.s.Plays.Ending(e, "failed", "")
	} else {
		e.s.Plays.Failed(current, message)
	}
	if current != nil {
		e.s.mu.Lock()
		_, err := e.s.db().NewQuery(`UPDATE requests SET played = -1, error = {:error} WHERE number = {:id}`).
			Bind(dbx.Params{"error": message, "id": ToFloat(current["id"])}).Execute()
		e.s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	e.offer("queue", nil)
	title := Str(Obj(current, "track"), "title")
	if title == "" {
		title = "that request"
	}
	e.Save("current", nil, "mode", "waiting", "phase", "failed", "error", fmt.Sprintf("Couldn’t play %s. Trying the next request.", title), "message", "")
	return nil
}

func (e *Playback) dispatch() error {
	return e.dispatchNext(false)
}

func (e *Playback) dispatchNext(stopIfEmpty bool) error {
	if e.s.Live != nil {
		if _, err := e.s.Live.Snapshot(); err != nil { // A reservation cannot start while disconnected.
			return err
		}
		e.fence = e.s.Live.Revision()
	}
	queue, err := e.s.playableQueue(true)
	if err != nil {
		return err
	}
	if queue, err = e.s.failExplicit(queue); err != nil {
		return err
	}
	if len(queue) == 0 {
		if started, err := e.dispatchVibe(); started || err != nil {
			return err
		}
		if stopIfEmpty {
			if _, err := e.s.VolumioCommand("stop", nil); err != nil {
				return err
			}
			e.Save("mode", "waiting", "current", nil, "message", "", "error", "")
			return nil
		}
		all, err := e.s.waiting()
		if err != nil {
			return err
		}
		message := ""
		if len(all) > 0 {
			message = "Some queued requests are waiting for their music sources."
		}
		e.Save("mode", "waiting", "current", nil, "message", message, "error", "")
		return nil
	}
	if err := e.stopRadio(); err != nil {
		return err
	}
	next := queue[0]
	e.logf("scheduler_select mono=%.6f request=%d", e.s.Mono(), next.ID)
	current := M{"id": float64(next.ID), "person": next.Person, "name": next.Name, "track": e.s.WithArt(next.Track),
		"observed": false, "seek": 0.0, "duration": 0.0, "stops": 0.0}
	changed, err := e.setPlayed(next.ID, 2, ` AND played = 0`)
	if err != nil || changed == 0 {
		return err
	}
	return e.startReserved(current)
}

// A provider issue outlives the loading and retry states. It is cleared when
// that provider confirms playback again.
func (e *Playback) retryProviderStartup(reason string) error {
	service := ServiceKey(Str(Obj(e.current(), "track"), "service"))
	if service == "spotify" && reason == providererrors.SpotifyNoSession && e.spotifyRecovery != nil {
		return e.missingSpotifySession()
	}
	issue := Obj(e.state, "providerIssue")
	if Str(issue, "service") != service || Str(issue, "message") != reason {
		e.Save("providerIssue", M{"service": service, "message": reason})
	}
	return e.retryStartup(reason)
}

// Spotify's plugin can report play optimistically and then stop at zero when
// its startup watchdog expires. Keep the reservation and give a late stream
// time to appear before replaying the URI or moving to another request.
func (e *Playback) retrySpotifyTimeout() error {
	current := e.current()
	if Truthy(current["retry_at"]) {
		return nil
	}
	const reason = "Spotify timed out while starting this track."
	e.logf("spotify_startup_timeout request=%v retried=%t", current["id"], Bool(current, "startup_retried"))
	e.Save("current", With(current, "observed", false, "sampled", nil, "retry_at", e.s.Wall()+12,
		"retry_reason", reason, "spotify_startup_timeout", true), "mode", "starting",
		"error", reason, "message", "Waiting for Spotify to start the same track…",
		"providerIssue", M{"service": "spotify", "message": reason})
	return nil
}

// retryStartup keeps this request reserved for one retry, then stops automatic dispatch.
func (e *Playback) retryStartup(reason string) error {
	current := e.current()
	if Bool(current, "spotify_startup_timeout") {
		return e.retrySpotifyTimeout()
	}
	if Truthy(current["retry_at"]) {
		return nil
	}
	if Bool(current, "startup_retried") {
		if Str(current, "vibe") != "" {
			return e.skipVibeTrack(reason)
		}
		if err := e.Release("Playback paused. Start the jukebox to retry the saved requests."); err != nil {
			return err
		}
		e.Save("error", reason)
		return nil
	}
	e.Save("current", With(current, "retry_at", e.s.Wall()+3, "retry_reason", reason), "mode", "starting",
		"error", reason, "message", "Retrying the same track…")
	return nil
}

func (e *Playback) reconnectStream(position float64) error {
	current := e.current()
	if Num(current, "stream_retries") >= 2 {
		if err := e.Fail("The audio stream kept disconnecting after two reconnection attempts. Retry this request later."); err != nil {
			return err
		}
		return e.dispatch()
	}
	// Resume from confirmed audio position, never the extrapolated UI clock.
	// Rewind slightly to cover a partially played decoder/output buffer.
	resume := math.Max(0, math.Trunc(position)-2)
	e.Save("current", With(current, "resume_position", resume, "resume_retry_at", e.s.Wall(), "sampled", nil),
		"mode", "starting", "phase", "reconnecting", "error", "", "message", "Reconnecting the same song…")
	return nil
}

func (e *Playback) resumeStream() error {
	current := e.current()
	position := Num(current, "resume_position")
	state, err := e.fresh()
	if err != nil {
		return err
	}
	track := Obj(current, "track")
	if Bool(state, "volatile") || (Truthy(state["uri"]) && !e.s.SameTrack(state, track)) {
		return e.Release("Playback changed outside the jukebox. Requests are saved.")
	}
	if Str(state, "status") == "pause" {
		e.Save("current", With(current, "resume_position", nil, "resume_retry_at", nil))
		return e.observe(state)
	}
	attempts := Num(current, "stream_retries") + 1
	current = With(current, "stream_retries", attempts)
	e.Save("current", current, "phase", "reconnecting")
	e.logf("stream_reconnect mono=%.6f request=%v attempt=%d position=%d", e.s.Mono(), current["id"], int(attempts), int(position))
	resumed, err := func() (M, error) {
		if Str(state, "status") != "play" {
			// Resolve the stable provider URI again to obtain a fresh stream.
			if err := e.s.PlayTrack(track); err != nil {
				return nil, err
			}
		}
		resumed, err := e.s.Live.SeekTo(int(position), func(value M) bool { return e.s.SameTrack(value, track) })
		if err != nil {
			return nil, err
		}
		e.fence = e.s.Live.Revision()
		if Str(resumed, "status") != "play" || !e.s.SameTrack(resumed, track) {
			return nil, &KindError{Kind: ErrTransport, Msg: "The player did not confirm the resume position."}
		}
		return resumed, nil
	}()
	if err != nil {
		if !isTransport(err) {
			return err
		}
		// A timed-out replace/seek may have succeeded. Inspect it on the next
		// attempt before sending another command. No following song is reserved.
		e.Save("current", With(current, "resume_retry_at", e.s.Wall()+3), "phase", "reconnecting", "message", "Reconnecting the same song…")
		return nil
	}
	e.logf("stream_resumed mono=%.6f request=%v attempt=%d seek=%.3f", e.s.Mono(), current["id"], int(attempts), Num(resumed, "seek")/1000)
	e.Save("current", With(current, "resume_position", nil, "resume_retry_at", nil), "error", "")
	return e.observe(resumed)
}

func (e *Playback) startReserved(current M, updates ...any) error {
	current = With(current, "dispatch_started", e.s.Mono(), "deadline", e.s.Wall()+40)
	settle := e.loads.settle
	e.loads.settle, e.loads.sendAt = false, 0
	e.Save(append(updates, "current", current, "mode", "starting", "phase", "starting", "error", "", "message", "Loading "+Str(Obj(current, "track"), "title")+"…")...)
	if settle {
		e.loads.sendAt = e.s.Mono() + skipSettle
		return nil
	}
	return e.sendReserved()
}

// sendReserved asks the player for the current track. It doesn't wait for the
// track to start, so the gate is free for a skip while it loads: observe
// confirms it, and CheckStartup retries it at its deadline.
func (e *Playback) sendReserved() error {
	current := e.current()
	e.loads.sendAt = 0
	if e.holdForSource(current) {
		return nil
	}
	current = e.current()
	err := func() error {
		if e.s.isCatalogue(Str(Obj(current, "track"), "service")) {
			prepared, err := e.s.Merge.Prepare(Str(Obj(current, "track"), "uri"))
			if err != nil {
				return err
			}
			current = With(current, "track", prepared)
			e.Save("current", current)
		}
		// Only the current request goes into Volumio. Future requests remain
		// here so a newcomer can change the order without interrupting music.
		if err := e.configure(); err != nil {
			return err
		}
		if e.s.Live != nil {
			e.fence = e.s.Live.Revision() // States from before the request say nothing about it.
		}
		return e.s.SendTrack(Obj(current, "track"))
	}()
	var source *SourceError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrProviderPlayback), errors.As(err, &source):
		return e.retryProviderStartup(err.Error())
	default:
		// A timed-out command may still have started playback. Observe before
		// retrying so it cannot accidentally launch the following song.
		e.Save("message", "Checking whether Volumio started the request.")
		return nil
	}
}

func (e *Playback) configure() error {
	// The transport emits only when the latest authoritative flags differ.
	if _, err := e.s.VolumioCommand("random", M{"value": "false"}); err != nil {
		return err
	}
	_, err := e.s.VolumioCommand("repeat", M{"value": "false"})
	return err
}

func (e *Playback) applyPresence(state M) (bool, error) {
	current := e.current()
	radio := e.autoplay()
	if Str(radio, "status") == "off" {
		radio = nil
	}
	track := Obj(current, "track")
	if track == nil {
		track = Obj(radio, "current")
	}
	if track == nil {
		track = Obj(radio, "seed")
	}
	if track == nil || e.s.ServiceEnabled(Str(track, "service")) {
		return false, nil
	}
	owned := e.s.SameTrack(state, track)
	for _, item := range List(radio, "tracks") {
		if t, ok := item.(M); ok && e.s.SameTrack(state, t) {
			owned = true
		}
	}
	status := Str(state, "status")
	if Bool(state, "volatile") || Bool(state, "_spotify_external") || (in(status, "play", "pause") && !owned) {
		return true, e.Release("Playback changed outside the jukebox. Requests are saved.")
	}
	if in(status, "play", "pause") || (current != nil && !Bool(current, "observed")) {
		if _, err := e.s.VolumioCommand("stop", nil); err != nil {
			return false, err
		}
	}
	if current != nil && !Bool(current, "observed") {
		if _, err := e.setPlayed(current["id"], 0, ` AND played = 2`); err != nil {
			return false, err
		}
	}
	if err := e.stopRadio(); err != nil {
		return false, err
	}
	e.Save("current", nil, "mode", "waiting")
	return true, e.dispatch()
}

func (e *Playback) observe(state M) error {
	state = e.s.SpotifyPlaybackState(state)
	if handled, err := e.observeLateLoad(state); handled || err != nil {
		return err
	}
	if handled, err := e.applyPresence(state); handled || err != nil {
		return err
	}
	if Bool(state, "_spotify_stale") {
		e.Save("phase", "disconnected", "error", "Spotify native state is reconnecting. Requests are saved.")
		return nil
	}
	current := e.current()
	if current != nil && Bool(current, "needs_validation") {
		verified, err := e.s.Merge.Prepare(Str(Obj(current, "track"), "uri"))
		if err != nil {
			var source *SourceError
			if !errors.As(err, &source) {
				return err
			}
			if e.s.SameTrack(state, Obj(current, "track")) {
				if _, err := e.s.VolumioCommand("stop", nil); err != nil {
					return err
				}
			}
			return e.Fail(err.Error())
		}
		current = With(current, "track", verified, "needs_validation", false)
		e.Save("current", current)
	}
	if Bool(state, "volatile") || strings.HasSuffix(AnyStr(state["service"]), "connect") {
		if current != nil && !Bool(current, "observed") && e.s.Wall() < Num(current, "deadline")-30 {
			return nil
		}
		return e.Release("Direct Connect took over. Start the jukebox when you’re ready to return.")
	}
	status := Str(state, "status")
	if current == nil {
		if handled, err := e.observeRadio(state, false); handled || err != nil {
			return err
		}
		if in(status, "play", "pause") {
			return e.Release("Playback changed outside the jukebox. Start it to return to requests.")
		}
		return e.dispatch()
	}
	track := Obj(current, "track")
	matches := e.s.SameTrack(state, track)
	if Has(current, "resume_position") {
		// Ignore old stop/zero-position events while reconnecting. An actual
		// takeover or manual pause still takes precedence over recovery.
		if in(status, "play", "pause") && !matches {
			return e.Release("Playback changed outside the jukebox. Requests are saved.")
		} else if matches && status == "pause" {
			e.Save("current", With(current, "resume_position", nil, "resume_retry_at", nil))
			return e.observe(state)
		}
		return nil
	}
	if Bool(current, "observed") && !matches && in(status, "play", "pause") {
		if handled, err := e.observeRadio(state, false); handled || err != nil {
			return err
		}
	}
	switch {
	case matches && status == "play":
		if !Bool(current, "observed") {
			e.logf("play_confirmed mono=%.6f request=%v waited=%.3f", e.s.Mono(), current["id"], e.s.Mono()-Num(current, "dispatch_started"))
			if err := e.recordTurn(current); err != nil {
				return err
			}
			if vibe := e.vibe(); vibe != nil && Str(current, "vibe") != "" && Num(vibe, "failures") > 0 {
				e.Save("vibe", With(vibe, "failures", 0.0))
			}
		}
		duration := Num(state, "duration")
		if duration == 0 {
			duration = Num(track, "duration")
		}
		current = With(current, "observed", true, "seek", Num(state, "seek")/1000, "duration", duration, "stops", 0.0, "sampled", e.s.Mono(),
			"lost", nil, "waitingFor", nil,
			"retry_at", nil, "retry_reason", nil, "spotify_startup_timeout", nil, "spotify_recovering", nil, "spotify_wait_until", nil)
		issue := Obj(e.state, "providerIssue")
		if issue != nil && Str(issue, "service") == ServiceKey(Str(track, "service")) {
			issue = nil
		}
		e.Save("current", current, "mode", "playing", "message", "", "error", "", "providerIssue", issue)
		if e.s.Live != nil {
			waiting, err := e.playable()
			if err != nil {
				return err
			}
			if !waiting && !e.gapFiller() && e.s.autoplayOn() && !equalAny(e.radioSeed, current["id"]) {
				e.radioSeed = current["id"]
				e.offer("radio_arm", Obj(current, "track"))
			}
		}
	case matches && status == "pause":
		e.Save("current", With(current, "retry_at", nil, "lost", nil, "seek", Num(state, "seek")/1000, "sampled", nil), "mode", "paused", "message", "")
	case !Bool(current, "observed"):
		if !Truthy(current["retry_at"]) && e.s.Wall() >= Num(current, "deadline") {
			if e.s.Live == nil {
				return e.Fail("It didn’t start. Try another source or version.")
			}
			reason := Str(current, "retry_reason")
			if ServiceKey(Str(track, "service")) == "spotify" && (reason == "" || Bool(current, "spotify_startup_timeout")) {
				return e.retrySpotifyTimeout()
			}
			if reason == "" {
				reason = "The player didn’t confirm playback."
			}
			return e.retryStartup(reason)
		}
	case status == "stop":
		return e.observeStop(state, current, track, matches)
	case !matches:
		return e.Release("Playback changed outside the jukebox. Start it to return to requests.")
	}
	return nil
}

func (e *Playback) recordTurn(current M) error {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	return e.s.App.RunInTransaction(func(tx core.App) error {
		db := tx.DB()
		var row struct {
			Played  float64 `db:"played"`
			Session string  `db:"session"`
		}
		if err := db.NewQuery(`SELECT played, session FROM requests WHERE number = {:id}`).Bind(dbx.Params{"id": ToFloat(current["id"])}).One(&row); err != nil {
			return nil // no such request
		}
		if row.Played == 1 {
			return nil
		}
		if _, err := db.NewQuery(`UPDATE requests SET played = 1 WHERE number = {:id}`).Bind(dbx.Params{"id": ToFloat(current["id"])}).Execute(); err != nil {
			return err
		}
		var latest struct {
			Person   string  `db:"person"`
			Sequence float64 `db:"sequence"`
			Streak   float64 `db:"streak"`
		}
		// The latest turn, to count a turn of several tracks (queue.turnSize).
		_ = db.NewQuery(`SELECT person, sequence, streak FROM turns WHERE session = {:session} ORDER BY sequence DESC LIMIT 1`).
			Bind(dbx.Params{"session": row.Session}).One(&latest)
		person, streak := Str(current, "person"), 1.0
		if latest.Person == person {
			streak = max(latest.Streak, 1) + 1
		}
		_, err := db.NewQuery(`INSERT INTO turns (person, session, sequence, streak) VALUES ({:person}, {:session}, {:sequence}, {:streak})
			ON CONFLICT(person, session) DO UPDATE SET sequence = excluded.sequence, streak = excluded.streak`).
			Bind(dbx.Params{"person": person, "session": row.Session, "sequence": latest.Sequence + 1, "streak": streak}).Execute()
		return err
	})
}

func (e *Playback) observeStop(state, current, track M, matches bool) error {
	if Obj(current, "lost") != nil && Str(e.state, "mode") == "playing" {
		return e.resumeLost(current)
	}
	// A stop for another URI is not evidence that our request ended.
	if Truthy(state["uri"]) && !matches {
		return nil
	}
	seek := math.Max(Num(current, "seek"), Num(state, "seek")/1000)
	total := Num(state, "duration")
	if total == 0 {
		total = Num(current, "duration")
	}
	live := e.s.Live != nil
	var confirmed M
	if live {
		// MPD may reset seek to zero on completion. Use the last observed
		// playing position plus monotonic elapsed time, only after stop.
		if Str(e.state, "mode") == "playing" && Truthy(current["sampled"]) {
			seek = math.Max(seek, Num(current, "seek")+e.s.Mono()-Num(current, "sampled"))
		}
		e.Save("phase", "completing")
		var err error
		confirmed, err = e.fresh()
		if err != nil {
			return err
		}
		if Str(confirmed, "status") != "stop" || (Truthy(confirmed["uri"]) && !e.s.SameTrack(confirmed, track)) {
			e.Save("phase", e.state["mode"])
			return nil // Delayed stop, resumed playback or an external takeover.
		}
	}
	// Provider/container durations can exceed the playable stream by several
	// seconds. A freshly confirmed stop near its end should advance, not
	// release control. Cap the allowance for short tracks so an early stop in
	// an interlude is still treated as a stop.
	tolerance := 2.0
	if live {
		tolerance = math.Min(8, total*0.05)
	}
	nearEnd := total != 0 && seek >= total-tolerance
	spotify := ServiceKey(Str(track, "service")) == "spotify"
	// go-librespot can reload the completed item at zero and report stop
	// before the advertised duration. Require a fresh confirmation of that reset.
	resetAllowance := math.Min(12, total*0.03)
	spotifyReset := live && !nearEnd && spotify && Bool(current, "observed") &&
		Str(e.state, "mode") == "playing" && matches && total > 0 &&
		spotifyStopReset(state, confirmed) && seek >= total-resetAllowance
	if live && spotify && !nearEnd && seek > 0.25 {
		decision := "release_control"
		if spotifyReset {
			decision = "advance"
		}
		e.s.App.Logger().Info("spotify_stop_completion_decision",
			"request", current["id"], "decision", decision, "lastSeekSeconds", Num(current, "seek"),
			"estimatedSeekSeconds", seek, "durationSeconds", total, "remainingSeconds", total-seek,
			"stopSeekMs", state["seek"], "confirmedSeekMs", confirmed["seek"],
			"sameReportedURI", Str(state, "uri") == Str(confirmed, "uri"),
			"relinked", Str(state, "uri") != Str(track, "uri"),
			"mode", Str(e.state, "mode"), "allowanceSeconds", resetAllowance)
	}
	if live && !nearEnd && !spotifyReset && spotify &&
		e.s.Wall() <= Num(current, "deadline") &&
		math.Max(Num(current, "seek"), Num(state, "seek")/1000) < 0.25 {
		return e.retrySpotifyTimeout()
	}
	consumedEnd := false
	if live && !nearEnd && Str(track, "service") == "ytmusic" {
		proof, err := e.s.Live.ConsumedEnd()
		if err != nil {
			return err
		}
		consumedEnd = proof != nil && *proof
		if consumedEnd {
			// The MPD read is separate from Socket.IO. Confirm that no
			// external playback started while obtaining the EOF proof.
			confirmed, err := e.fresh()
			if err != nil {
				return err
			}
			if Str(confirmed, "status") != "stop" || (Truthy(confirmed["uri"]) && !e.s.SameTrack(confirmed, track)) {
				e.Save("phase", e.state["mode"])
				return nil
			}
		}
	}
	switch {
	case consumedEnd && total != 0 && !nearEnd:
		e.logf("stream_ended_early mono=%.6f request=%v seek=%.3f duration=%.3f", e.s.Mono(), current["id"], seek, total)
		return e.reconnectStream(math.Max(Num(current, "seek"), Num(state, "seek")/1000))
	case nearEnd || spotifyReset || consumedEnd:
		e.logf("completion mono=%.6f request=%v seek=%.3f duration=%.3f tolerance=%.3f", e.s.Mono(), current["id"], seek, total, tolerance)
		e.Save("current", nil, "mode", "waiting", "message", "Loading the next request…")
		waiting, err := e.playable()
		if err != nil {
			return err
		}
		if waiting {
			return e.dispatch()
		}
		handled, err := e.observeRadio(state, false)
		if err != nil {
			return err
		}
		if !handled {
			return e.dispatch()
		}
	case !live && total != 0 && seek >= total-8:
		// Compatibility for callers without the event transport (unit tools).
		stops := Num(current, "stops") + 1
		e.Save("current", With(current, "stops", stops), "mode", "starting", "message", "Loading the next request…")
		if stops >= 2 {
			e.Save("current", nil, "mode", "waiting")
			return e.dispatch()
		}
	case e.s.isCatalogue(Str(track, "service")):
		return e.Fail("The " + e.s.ServiceName(Str(track, "service")) + " stream ended before the recording finished. Retry it or skip to another request.")
	default:
		e.logf("stop_before_end mono=%.6f request=%v seek=%.3f duration=%.3f tolerance=%.3f", e.s.Mono(), current["id"], seek, total, tolerance)
		return e.Release("Playback stopped before the song ended. Start the jukebox to continue.")
	}
	return nil
}

func spotifyStopReset(state, confirmed M) bool {
	if Str(state, "uri") == "" || Str(state, "uri") != Str(confirmed, "uri") {
		return false
	}
	for _, sample := range []M{state, confirmed} {
		if ServiceKey(Str(sample, "service")) != "spotify" || Str(sample, "status") != "stop" ||
			!Has(sample, "seek") || Num(sample, "seek") < 0 || Num(sample, "seek") > 1000 {
			return false
		}
	}
	return true
}

// releaseReason says how a release ends what was playing: taken over from
// outside Fair Play, or stopped.
func releaseReason(message string) string {
	if strings.Contains(message, "outside") || strings.Contains(message, "took over") {
		return "takeover"
	}
	return "stopped"
}

// Action handles the playback buttons: start, release, next, pause, resume.
// The play log records who pressed them.
func (e *Playback) Action(action any, person string) (M, error) {
	return e.ActionAs(action, person, true)
}

// ActionAs is Action for someone who may skip any track (playback.skip) or,
// without it, only their own request.
func (e *Playback) ActionAs(action any, person string, skipAny bool) (M, error) {
	if e.s.Cfg.ReadOnly {
		return nil, userErr("Playback is disabled in this read-only instance.")
	}
	name, _ := action.(string)
	if name == "next" {
		e.logf("skip_requested mono=%.6f", e.s.Mono())
	}
	err := func() error {
		e.gate.Lock()
		defer e.gate.Unlock()
		if name == "next" && !skipAny {
			current := e.current()
			if Str(e.state, "mode") == "autoplay" || current == nil || Num(current, "id") == 0 || Str(current, "person") != person {
				return policyErr(http.StatusForbidden, "skip_own", "You can skip only your own requests.")
			}
		}
		if in(name, "start", "resume") {
			track := Obj(e.current(), "track")
			if track == nil {
				track = Obj(e.autoplay(), "current")
			}
			if track != nil && !e.s.ServiceEnabled(Str(track, "service")) {
				return nil
			}
		}
		switch name {
		case "start":
			state, err := e.s.FetchVolumio("getState", nil, 0)
			if err != nil {
				return err
			}
			current := e.current()
			if current != nil && e.s.SameTrack(state, Obj(current, "track")) && in(Str(state, "status"), "play", "pause") {
				e.Save("enabled", true, "error", "")
				if Str(state, "status") == "pause" {
					_, err := e.s.VolumioCommand("play", nil)
					return err
				}
				return nil
			}
			// Starting would only hand straight back to whatever is playing.
			if in(Str(state, "status"), "play", "pause") && e.vibe() == nil && e.heldVibe() == nil {
				if waiting, err := e.playable(); err != nil {
					return err
				} else if !waiting {
					return userErr("Nothing is queued. Add a track first.")
				}
			}
			if err := e.Release("Starting jukebox."); err != nil {
				return err
			}
			e.Save("enabled", true, "error", "")
			if held := e.heldVibe(); held != nil {
				e.Save("vibe", held, "heldVibe", nil)
			}
			return e.dispatch()
		case "release":
			e.s.Plays.Ending(e, "stopped", person)
			if err := e.Release("Jukebox released. The current song can finish; requests are saved."); err != nil {
				return err
			}
			e.Save("heldVibe", nil)
			return nil
		case "next", "pause", "resume":
			if name == "next" && e.loading() {
				return e.skipLoading()
			}
			if name == "next" {
				e.s.Plays.Ending(e, "skipped", person)
				e.noteVibeSkip()
			}
			session := e.autoplay()
			if Bool(e.state, "enabled") && Str(e.state, "mode") == "autoplay" {
				raw, err := e.s.FetchVolumio("getState", nil, 0)
				if err != nil {
					return err
				}
				state := e.s.SpotifyPlaybackState(raw)
				if Bool(state, "_spotify_stale") {
					return userErr("Spotify state is reconnecting. Try again in a moment.")
				}
				if Obj(session, "current") == nil || !e.s.SameTrack(state, Obj(session, "current")) {
					return userErr("Radio is changing tracks. Try again in a moment.")
				}
				if name == "next" {
					waiting, err := e.playable()
					if err != nil {
						return err
					}
					switch {
					case waiting || e.gapFiller():
						if err := e.stopRadio(); err != nil {
							return err
						}
						return e.dispatch()
					case Str(session, "kind") == "spotify-native":
						return e.s.Spotify.NextTrack(e.s.Live)
					default:
						_, err := e.s.VolumioCommand("next", nil)
						return err
					}
				}
				command := "play"
				if name == "pause" {
					command = "pause"
				}
				_, err = e.s.VolumioCommand(command, nil)
				return err
			}
			if !Bool(e.state, "enabled") {
				return userErr("Start the jukebox first.")
			}
			state, err := e.s.FetchVolumio("getState", nil, 0)
			if err != nil {
				return err
			}
			current := e.current()
			matches := current != nil && e.s.SameTrack(state, Obj(current, "track"))
			if !matches && in(Str(state, "status"), "play", "pause") && e.lateLoad(state) < 0 && !e.loading() {
				if err := e.Release("Playback changed outside the jukebox."); err != nil {
					return err
				}
				return userErr("The jukebox no longer controls this track.")
			}
			if name == "next" {
				return e.dispatchNext(true)
			}
			if !matches {
				// Between tracks nobody else has the speakers: keep control.
				return userErr("The next track is still loading.")
			}
			command, mode := "play", "playing"
			if name == "pause" {
				command, mode = "pause", "paused"
			}
			if _, err := e.s.VolumioCommand(command, nil); err != nil {
				return err
			}
			e.Save("mode", mode)
			return nil
		default:
			return userErr("Unknown playback action.")
		}
	}()
	if err != nil {
		if name == "next" {
			e.s.Plays.Forget("skipped")
		}
		return nil, err
	}
	if in(name, "start", "release", "pause", "resume") {
		e.s.Plays.Event(name, person, nil, name != "start")
	} else if name == "next" {
		e.s.Plays.Event("skip", person, nil, true)
	}
	return e.s.GetQueue()
}

// HandleEvent applies one event from the live transport.
func (e *Playback) HandleEvent(event Event) error {
	e.gate.Lock()
	defer e.gate.Unlock()
	defer devtrace.Default.Enter(devtrace.Origin{Trace: event.Trace})()
	live := e.s.Live
	switch event.Kind {
	case "state":
		if payload, ok := event.Payload.(StateEvent); ok {
			e.s.enforceVolume(payload.State)
		}
		if event.Revision <= e.fence {
			return nil
		}
		payload, _ := event.Payload.(StateEvent)
		state := payload.State
		e.s.Plays.Sample(state)
		e.stateMu.Lock()
		e.connected = true
		e.stateMu.Unlock()
		if Str(e.state, "error") == lostContact {
			e.Save("error", "")
		}
		session := e.autoplay()
		if !e.s.Cfg.ReadOnly && Bool(e.state, "enabled") && Str(session, "kind") == "spotify-native" &&
			in(Str(session, "status"), "armed", "starting", "playing", "paused") && !e.s.Spotify.Connected() {
			if err := e.s.Spotify.Start(func(proof M) { e.offer("spotify", proof) }); err != nil {
				if !errors.Is(err, ErrSpotifyUnavailable) {
					return err
				}
				e.Save("phase", "disconnected", "error", err.Error())
			} else {
				e.Save("autoplay", With(session, "observerEpoch", e.s.Spotify.Epoch()))
			}
		}
		if !e.s.Cfg.ReadOnly && Str(session, "status") == "off" && Bool(session, "changed") {
			if err := e.stopRadio(); err != nil {
				return err
			}
		}
		if Bool(e.state, "enabled") {
			current := e.current()
			if current != nil && (Bool(current, "observed") || Bool(state, "volatile")) &&
				in(Str(state, "status"), "play", "pause") && !e.s.SameTrack(state, Obj(current, "track")) {
				// A queued old event must not release a newer reservation.
				fresh, err := e.fresh()
				if err != nil {
					return err
				}
				state = fresh
			}
			if current != nil && e.s.SameTrack(state, Obj(current, "track")) && !Bool(state, "volatile") &&
				(Bool(state, "random") || Bool(state, "repeat") || Bool(state, "repeatSingle")) {
				if err := e.configure(); err != nil {
					return err
				}
			}
			if err := e.observe(state); err != nil {
				return err
			}
		}
		snapshot, err := live.Snapshot()
		if err != nil {
			return err
		}
		e.s.Plays.Observe(e, snapshot)
		e.s.Events.Update(M{"player": e.s.PlayerPayload(snapshot), "connection": M{"connected": true}})
	case "provider_error":
		payload, _ := event.Payload.(M)
		current := e.current()
		track := Obj(current, "track")
		started, dispatched := Num(payload, "started"), math.Inf(1)
		if Has(current, "dispatch_started") {
			dispatched = Num(current, "dispatch_started")
		}
		if Bool(e.state, "enabled") && current != nil && !Bool(current, "observed") && equalAny(payload["uri"], track["uri"]) &&
			equalAny(payload["service"], track["service"]) && started >= dispatched {
			confirmed, err := e.fresh()
			if err != nil {
				return err
			}
			switch {
			case Bool(confirmed, "volatile") || strings.HasSuffix(AnyStr(confirmed["service"]), "connect"):
				return e.Release("Direct Connect took over. Requests are saved.")
			case e.s.SameTrack(confirmed, track) && in(Str(confirmed, "status"), "play", "pause"):
				return e.observe(confirmed)
			default:
				return e.retryProviderStartup(Str(payload, "reason"))
			}
		}
	case "spotify":
		payload, _ := event.Payload.(M)
		session := e.autoplay()
		if Bool(e.state, "enabled") && Str(session, "kind") == "spotify-native" && in(Str(session, "status"), "armed", "starting", "playing", "paused") &&
			equalAny(payload["epoch"], session["observerEpoch"]) {
			if Str(payload, "type") == "inactive" || Str(payload, "origin") != "go-librespot" {
				return e.Release("Spotify Connect took over. Requests are saved.")
			}
			snapshot, err := live.Snapshot()
			if err != nil {
				return err
			}
			if err := e.observe(snapshot); err != nil {
				return err
			}
			if snapshot, err = live.Snapshot(); err != nil {
				return err
			}
			e.s.Plays.Observe(e, snapshot)
			e.s.Events.Update(M{"player": e.s.PlayerPayload(snapshot)})
		}
	case "native_queue":
		items, _ := event.Payload.([]M)
		return e.updateRadioQueue(items)
	case "radio_arm":
		payload, _ := event.Payload.(M)
		if Bool(e.state, "enabled") && e.current() != nil && equalAny(Obj(e.current(), "track")["uri"], payload["uri"]) {
			return e.armRadio(payload)
		}
	case "connection":
		e.s.awaitSources(ServiceKey(Str(Obj(e.current(), "track"), "service")))
		e.stateMu.Lock()
		e.connected = false
		state := e.state
		if current := Obj(state, "current"); current != nil {
			state = With(state, "current", With(e.markLost(current), "sampled", nil))
		}
		if radio := Obj(state, "autoplay"); radio != nil {
			state = With(state, "autoplay", With(radio, "sampled", nil, "recovering", true))
		}
		e.state = state
		e.stateMu.Unlock()
		e.s.Events.Update(M{"connection": M{"connected": false}})
		if Bool(e.state, "enabled") {
			e.Save("phase", "disconnected", "error", lostContact)
		}
	case "presence":
		if Bool(e.state, "enabled") && e.connected {
			fresh, err := live.Fresh()
			if err != nil {
				return err
			}
			return e.observe(fresh)
		}
	case "queue":
		if Bool(e.state, "enabled") && e.current() == nil && e.connected {
			snapshot, err := live.Snapshot()
			if err != nil {
				return err
			}
			return e.observe(snapshot)
		}
	}
	return nil
}

// CheckStartup ends a radio start that never produced a track, and re-checks an unconfirmed request.
func (e *Playback) CheckStartup() error {
	e.gate.Lock()
	defer e.gate.Unlock()
	session := e.autoplay()
	deadline := math.Inf(1)
	if Has(session, "deadline") {
		deadline = Num(session, "deadline")
	}
	if Bool(e.state, "enabled") && e.connected && Str(session, "status") == "starting" && e.s.Wall() >= deadline {
		if err := e.stopRadio(); err != nil {
			return err
		}
		e.Save("mode", "waiting", "message", "The provider returned no radio tracks. Add a request to continue.")
	}
	current := e.current()
	if Bool(e.state, "enabled") && e.connected && current != nil && !Bool(current, "observed") && !Truthy(current["retry_at"]) && e.s.Wall() >= Num(current, "deadline") {
		fresh, err := e.s.Live.Fresh()
		if err != nil {
			return err
		}
		return e.observe(fresh)
	}
	return nil
}

// CheckRetry runs a due startup retry or stream reconnection.
func (e *Playback) CheckRetry() error {
	e.gate.Lock()
	defer e.gate.Unlock()
	current := e.current()
	if !Bool(e.state, "enabled") || !e.connected {
		return nil
	}
	track := Obj(current, "track")
	resuming := Has(current, "resume_position")
	if (resuming || Truthy(current["retry_at"])) && !e.s.ServiceEnabled(Str(track, "service")) {
		fresh, err := e.s.Live.Fresh()
		if err != nil {
			return err
		}
		_, err = e.applyPresence(e.s.SpotifyPlaybackState(fresh))
		return err
	}
	if resuming {
		if e.s.Wall() < NumOr(current, "resume_retry_at", 0) {
			return nil
		}
		if Num(current, "stream_retries") < 2 {
			return e.resumeStream()
		}
		// Recheck ownership before abandoning a failed recovery.
		state, err := e.fresh()
		if err != nil {
			return err
		}
		status := Str(state, "status")
		switch {
		case status == "pause" || Bool(state, "volatile") || (status == "play" && !e.s.SameTrack(state, track)):
			return e.observe(state)
		case status == "play" && e.s.SameTrack(state, track) && math.Abs(Num(state, "seek")/1000-Num(current, "resume_position")) <= 3:
			// The last seek can finish after its command timeout.
			e.Save("current", With(current, "resume_position", nil, "resume_retry_at", nil), "error", "")
			return e.observe(state)
		default:
			if err := e.Fail("The audio stream could not resume after two reconnection attempts. Retry this request later."); err != nil {
				return err
			}
			return e.dispatch()
		}
	}
	if Bool(current, "observed") {
		return nil
	}
	retryAt := Num(current, "retry_at")
	if retryAt == 0 || e.s.Wall() < retryAt || Str(e.state, "mode") != "starting" {
		return nil
	}
	state, err := e.fresh()
	if err != nil {
		return err
	}
	switch {
	case Bool(state, "volatile") || strings.HasSuffix(AnyStr(state["service"]), "connect"):
		return e.Release("Direct Connect took over. Requests are saved.")
	case in(Str(state, "status"), "play", "pause") && e.s.SameTrack(state, track):
		return e.observe(state)
	case in(Str(state, "status"), "play", "pause") && (Bool(current, "spotify_startup_timeout") || Bool(current, "spotify_recovering")):
		return e.Release("Playback changed outside the jukebox. Requests are saved.")
	case Bool(current, "spotify_recovering"):
		return e.checkSpotifySession()
	case Bool(current, "spotify_startup_timeout") && Bool(current, "startup_retried"):
		const reason = "Spotify timed out again after retrying. You can retry this request later."
		if Str(current, "vibe") != "" {
			return e.skipVibeTrack(reason)
		}
		if err := e.Fail(reason); err != nil {
			return err
		}
		return e.dispatch()
	default:
		return e.startReserved(With(current, "retry_at", nil, "startup_retried", true))
	}
}

// Run is the playback controller loop: events from Volumio, startup checks and retries.
func (e *Playback) Run() {
	for {
		select {
		case <-e.Closed:
			return
		default:
		}
		err := e.step()
		if err == nil {
			continue
		}
		e.gate.Lock()
		if isTransport(err) {
			e.stateMu.Lock()
			e.connected = false
			e.stateMu.Unlock()
			e.s.Events.Update(M{"connection": M{"connected": false}})
			e.Save("phase", "disconnected", "error", lostContact)
		} else {
			e.logf("playback controller: %v", err)
			e.Save("error", "The jukebox hit a problem and is retrying. Requests are saved.")
		}
		e.gate.Unlock()
	}
}

func (e *Playback) step() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	select {
	case <-e.Closed:
		return nil
	case event := <-e.s.Live.Events():
		err = e.HandleEvent(event)
	case <-timeAfter(250):
		err = e.CheckStartup()
	}
	if err != nil {
		return err
	}
	if err := e.CheckSend(); err != nil {
		return err
	}
	return e.CheckRetry()
}

func timeAfter(ms int) <-chan time.Time { return time.After(time.Duration(ms) * time.Millisecond) }
