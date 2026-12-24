package devmock

import (
	"sync"
	"time"
)

// Volumio loads tracks independently: a newer request doesn't cancel an older
// one, and a slow load can finish after a quick one. SlowLoads reproduces that.
var slowLoads struct {
	sync.Mutex
	delays map[string]time.Duration
	sent   []string
	timers []*time.Timer
}

// SlowLoads makes the named tracks take this long to start, each on its own
// timer, and forgets earlier loads, finished or not. Nil restores normal loading.
func SlowLoads(delays map[string]time.Duration) {
	slowLoads.Lock()
	defer slowLoads.Unlock()
	for _, timer := range slowLoads.timers {
		timer.Stop()
	}
	slowLoads.delays, slowLoads.sent, slowLoads.timers = delays, nil, nil
}

// Loads is every track the player was asked to play since SlowLoads.
func Loads() []string {
	slowLoads.Lock()
	defer slowLoads.Unlock()
	return append([]string(nil), slowLoads.sent...)
}

// loadSlowly notes a load and, for a slow track, calls finish once it is due.
func loadSlowly(uri string, finish func()) bool {
	slowLoads.Lock()
	defer slowLoads.Unlock()
	slowLoads.sent = append(slowLoads.sent, uri)
	delay, slow := slowLoads.delays[uri]
	if slow {
		slowLoads.timers = append(slowLoads.timers, time.AfterFunc(delay, finish))
	}
	return slow
}
