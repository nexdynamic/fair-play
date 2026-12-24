package jukebox

import "github.com/pocketbase/dbx"

// Volumio can take many seconds to load a track, can't be told to stop
// loading one, and may finish loads out of order. So a track Fair Play gives
// up on can still start later. These are remembered for a while: one that
// starts late is Fair Play's own, not someone else taking the speakers.

const (
	// skipSettle is how long a track picked by skipping a loading one waits
	// before it is sent, so a run of skips sends only the last.
	skipSettle = 0.3
	// lateLoadWindow is how long an abandoned track may still turn up.
	lateLoadWindow = 90.0
	// lateLoadGrace is how long the wanted track has to start once an
	// abandoned one has started in its place.
	lateLoadGrace = 8.0
)

// loads tracks what the player was asked to load. The gate guards it.
type loads struct {
	abandoned []abandonedLoad
	settle    bool    // the next reservation waits skipSettle before it is sent
	sendAt    float64 // when the current reservation is sent (monotonic), or 0
}

type abandonedLoad struct {
	track M
	until float64
}

// loading reports whether the current track has been chosen but isn't heard yet.
func (e *Playback) loading() bool {
	current := e.current()
	return Bool(e.state, "enabled") && current != nil && !Bool(current, "observed")
}

// abandonLoad notes that the current track, if the player was asked for it
// and hasn't started it, may still start.
func (e *Playback) abandonLoad() {
	current := e.current()
	if current != nil && !Bool(current, "observed") && e.loads.sendAt == 0 {
		e.loads.abandoned = append(e.pendingLoads(), abandonedLoad{Obj(current, "track"), e.s.Mono() + lateLoadWindow})
	}
	e.loads.sendAt = 0
}

func (e *Playback) pendingLoads() []abandonedLoad {
	var out []abandonedLoad
	for _, load := range e.loads.abandoned {
		if e.s.Mono() < load.until {
			out = append(out, load)
		}
	}
	return out
}

// lateLoad is the index of the abandoned track now playing, or -1.
func (e *Playback) lateLoad(state M) int {
	if Bool(state, "volatile") || !in(Str(state, "status"), "play", "pause") || Str(e.state, "mode") == "autoplay" ||
		e.s.SameTrack(state, Obj(e.current(), "track")) {
		return -1
	}
	e.loads.abandoned = e.pendingLoads()
	for i, load := range e.loads.abandoned {
		if e.s.SameTrack(state, load.track) {
			return i
		}
	}
	return -1
}

// observeLateLoad keeps control when an abandoned track starts after all: the
// wanted track is sent again, or the speakers stop when there is none.
func (e *Playback) observeLateLoad(state M) (bool, error) {
	i := e.lateLoad(state)
	if i < 0 {
		return false, nil
	}
	current := e.current()
	if current != nil && !Bool(current, "observed") {
		// The wanted track usually follows and replaces it. If the player
		// dropped it, don't wait the whole startup deadline to retry.
		if soon := e.s.Wall() + lateLoadGrace; e.loads.sendAt == 0 && Num(current, "deadline") > soon {
			e.Save("current", With(current, "deadline", soon))
		}
		return false, nil
	}
	e.logf("late_load mono=%.6f track=%q wanted=%q", e.s.Mono(), Str(state, "uri"), Str(Obj(current, "track"), "uri"))
	e.loads.abandoned = append(e.loads.abandoned[:i:i], e.loads.abandoned[i+1:]...)
	if current != nil {
		return true, e.startReserved(With(current, "observed", false, "seek", 0.0, "sampled", nil))
	}
	_, err := e.s.VolumioCommand("stop", nil)
	return true, err
}

// skipLoading moves on from a track that hasn't started, without waiting for
// the player: the next track shows at once.
func (e *Playback) skipLoading() error {
	if e.s.Live != nil {
		if _, err := e.s.Live.Snapshot(); err != nil {
			return volumioErr(err.Error(), "", "")
		}
	}
	current := e.current()
	e.noteVibeSkip()
	e.abandonLoad()
	e.s.mu.Lock()
	_, err := e.s.db().NewQuery(`UPDATE requests SET played = -1, error = 'Skipped before it started.' WHERE number = {:id}`).
		Bind(dbx.Params{"id": ToFloat(current["id"])}).Execute()
	e.s.mu.Unlock()
	if err != nil {
		return err
	}
	e.loads.settle = true
	defer func() { e.loads.settle = false }()
	return e.dispatchNext(true)
}

// CheckSend sends a track once a run of skips has settled on it.
func (e *Playback) CheckSend() error {
	e.gate.Lock()
	defer e.gate.Unlock()
	if e.loads.sendAt == 0 || e.s.Mono() < e.loads.sendAt || !e.loading() {
		return nil
	}
	return e.sendReserved()
}
