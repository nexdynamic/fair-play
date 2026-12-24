package jukebox

import (
	"math"
	"slices"
	"sort"
	"time"
)

// A restarted Volumio comes back stopped, and its music sources load one by
// one after it answers: TIDAL can take a minute. So a song cut off by a lost
// connection starts again by itself, and a source that hasn't loaded yet is
// waited for instead of being treated as uninstalled.

const (
	// sourceSettle is how long after a reconnection a source may take to load.
	sourceSettle = 3 * time.Minute
	// lostLimit is how old an interruption may be and still be undone, in
	// seconds. Past it, music doesn't start in a room that has moved on.
	lostLimit = 15 * 60.0
	// holdRetry is how often a held track checks for its source, in seconds.
	holdRetry = 0.5
)

// ---- Sources ----

// sourceSettling tracks sources that were there and aren't listed now.
// providerState's lock guards the maps.
type sourceSettling struct {
	awaited map[string]bool // not listed yet since the last reconnection
	until   time.Time       // when awaited sources are given up on
	lost    map[string]bool // gone: removed from the player, as far as we can tell
	window  time.Duration
	kick    chan struct{}
}

func newSourceSettling() sourceSettling {
	return sourceSettling{awaited: map[string]bool{}, lost: map[string]bool{}, window: sourceSettle, kick: make(chan struct{}, 1)}
}

// awaitSources notes that the player's connection dropped or came back: every
// source it had, and the one playing, may need a while to load again.
func (s *Server) awaitSources(playing string) {
	p := s.prov
	p.mu.Lock()
	for service := range p.plugins {
		p.settling.awaited[service] = true
	}
	for service := range p.observed {
		p.settling.awaited[service] = true
	}
	if _, ok := streamService(playing); ok {
		p.settling.awaited[playing] = true
	}
	p.settling.until = time.Now().Add(p.settling.window)
	p.mu.Unlock()
	select {
	case p.settling.kick <- struct{}{}:
	default:
	}
}

// settleLocked takes the player's list of sources. One still loading counts
// as there until its time is up. The caller holds the lock.
func (p *providerState) settleLocked(found map[string]bool) {
	settling := time.Now().Before(p.settling.until)
	known := map[string]bool{}
	for service := range p.plugins {
		known[service] = true
	}
	for service := range p.settling.awaited {
		known[service] = true
	}
	for service := range known {
		switch {
		case found[service]:
			delete(p.settling.awaited, service)
		case settling && p.settling.awaited[service]:
			found[service] = true
		default:
			delete(p.settling.awaited, service)
			delete(p.observed, service)
			p.settling.lost[service] = true
		}
	}
	for service := range found {
		delete(p.settling.lost, service)
	}
	p.plugins = found
}

// recheckAfter is how long until the sources are listed again.
func (p *providerState) recheckAfter() time.Duration {
	p.mu.RLock()
	defer p.mu.RUnlock()
	switch {
	case len(p.settling.awaited) > 0:
		return min(2*time.Second, max(p.settling.window/4, 10*time.Millisecond))
	case len(p.settling.lost) > 0:
		return 20 * time.Second
	}
	return pluginRecheck
}

// sourceStarting reports a source the player hasn't listed since it came back.
func (s *Server) sourceStarting(service string) bool {
	s.prov.mu.RLock()
	defer s.prov.mu.RUnlock()
	return s.prov.settling.awaited[service] && time.Now().Before(s.prov.settling.until)
}

// lostSources are the sources in use that have gone from the player.
func (s *Server) lostSources() []string {
	s.prov.mu.RLock()
	out := []string{}
	for service := range s.prov.settling.lost {
		out = append(out, service)
	}
	s.prov.mu.RUnlock()
	out = slices.DeleteFunc(out, func(service string) bool { return !s.serviceOn(service) })
	sort.Strings(out)
	return out
}

// ---- Playback ----

// holdForSource keeps the current track back while its source is still
// loading. CheckSend asks again; a skip or a stop works as usual meanwhile.
func (e *Playback) holdForSource(current M) bool {
	service := ServiceKey(Str(Obj(current, "track"), "service"))
	if e.s.Live != nil && e.s.sourceStarting(service) {
		if Str(current, "waitingFor") == "" {
			e.logf("source_wait mono=%.6f service=%s", e.s.Mono(), service)
			e.Save("current", With(current, "waitingFor", service, "deadline", e.s.Wall()+sourceSettle.Seconds()+40))
		}
		e.loads.sendAt = e.s.Mono() + holdRetry
		return true
	}
	if Str(current, "waitingFor") != "" {
		e.Save("current", With(current, "waitingFor", nil, "dispatch_started", e.s.Mono(), "deadline", e.s.Wall()+40))
	}
	return false
}

// markLost remembers where a playing song was when the connection dropped.
func (e *Playback) markLost(current M) M {
	if Str(e.state, "mode") != "playing" || !Bool(current, "observed") || Obj(current, "lost") != nil {
		return current
	}
	seek := Num(current, "seek")
	if Truthy(current["sampled"]) {
		seek += e.s.Mono() - Num(current, "sampled")
	}
	return With(current, "lost", M{"at": e.s.Wall(), "seek": seek})
}

// markLoadedLost does the same for a song Fair Play itself lost by stopping:
// both restart when the machine does.
func markLoadedLost(state M) {
	current := Obj(state, "current")
	if Str(state, "mode") == "playing" && Bool(current, "observed") && Obj(current, "lost") == nil && Num(current, "positionAt") > 0 {
		current["lost"] = M{"at": Num(current, "positionAt"), "seek": Num(current, "seek")}
	}
}

// resumeLost carries on after the player came back stopped: with the song it
// cut off, or the next one if that would have finished by now.
func (e *Playback) resumeLost(current M) error {
	confirmed, err := e.fresh()
	if err != nil {
		return err
	}
	if Str(confirmed, "status") != "stop" {
		e.Save("phase", e.state["mode"])
		return nil // It is playing after all; the next state says what.
	}
	lost := Obj(current, "lost")
	away := math.Max(0, e.s.Wall()-Num(lost, "at"))
	total := NumOr(current, "duration", 0)
	if total == 0 {
		total = Num(Obj(current, "track"), "duration")
	}
	e.logf("player_returned mono=%.6f request=%v away=%.1f seek=%.1f duration=%.1f", e.s.Mono(), current["id"], away, Num(lost, "seek"), total)
	if away > lostLimit {
		return e.Release("Playback stopped while Volumio was away. Start the jukebox to continue.")
	}
	if total > 0 && Num(lost, "seek")+away >= total-2 {
		e.Save("current", nil, "mode", "waiting", "message", "")
		return e.dispatch()
	}
	return e.startReserved(With(current, "observed", false, "lost", nil, "seek", 0.0, "sampled", nil, "stops", 0.0))
}
