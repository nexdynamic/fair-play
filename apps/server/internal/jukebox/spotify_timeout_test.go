package jukebox

import (
	"testing"
	"time"

	"github.com/nexdynamic/fair-play/internal/devmock"
)

type spotifyTimeoutTransport struct {
	Transport
	state   M
	started []string
}

func (t *spotifyTimeoutTransport) Fresh() (M, error)            { return t.state, nil }
func (t *spotifyTimeoutTransport) Snapshot() (M, error)         { return t.state, nil }
func (t *spotifyTimeoutTransport) Revision() int                { return len(t.started) }
func (t *spotifyTimeoutTransport) Offer(Event)                  {}
func (t *spotifyTimeoutTransport) Command(string, M) (M, error) { return nil, nil }
func (t *spotifyTimeoutTransport) Play(item M) error {
	_, err := t.Replace(item, nil)
	return err
}
func (t *spotifyTimeoutTransport) Replace(item M, _ func(M) bool) (M, error) {
	t.started = append(t.started, Str(item, "uri"))
	return nil, nil
}

func TestSpotifyStartupTimeoutRecovery(t *testing.T) {
	for _, outcome := range []string{"late start", "retry succeeds", "retry times out", "outside playback", "mid-track stop", "near-end reset", "near-end without reset", "outside reset window"} {
		t.Run(outcome, func(t *testing.T) {
			now := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
			h := newHarness(t, func(c *Config) { c.Now = func() time.Time { return now } })
			token, _ := h.join("Listener")
			next := devmock.SpotifyRadio[0]
			for _, uri := range []string{devmock.SpotifySeed, next} {
				item := M{"uri": uri, "service": "spop", "title": "Spotify test track"}
				if response := h.post("/api/request", token, M{"track": item}); response.Status != 200 {
					t.Fatalf("add %s: %+v", uri, response)
				}
			}
			engine := h.server.Engine
			live := &spotifyTimeoutTransport{state: M{"status": "stop"}}
			h.server.Live = live
			engine.connected = true
			engine.Save("enabled", true)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(engine.dispatch())
			reservation := engine.current()["id"]
			seek := 1
			if outcome == "mid-track stop" {
				seek = 45000
			}
			duration := 180
			switch outcome {
			case "near-end reset", "near-end without reset":
				seek, duration = 423000, 433
			case "outside reset window":
				seek, duration = 415000, 433
			}
			playing := M{"status": "play", "service": "spop", "uri": devmock.SpotifySeed, "seek": seek, "duration": duration}
			check(engine.observe(playing)) // Includes Volumio's optimistic play at 1 ms.
			now = now.Add(10 * time.Second)
			live.state = With(playing, "status", "stop", "seek", 0)
			if outcome == "near-end without reset" {
				live.state["seek"] = 423000
			}
			check(engine.observe(live.state))
			if outcome == "near-end reset" {
				if !Bool(engine.state, "enabled") || len(live.started) != 2 || live.started[1] != next {
					t.Fatalf("near-end reset did not advance: %v, started %v", engine.Snapshot(), live.started)
				}
				return
			}
			if outcome == "mid-track stop" || outcome == "near-end without reset" || outcome == "outside reset window" {
				if Bool(engine.state, "enabled") || len(live.started) != 1 {
					t.Fatal("a mid-track stop should release control without retrying")
				}
				return
			}
			if !Bool(engine.state, "enabled") || engine.current()["id"] != reservation || !Truthy(engine.current()["retry_at"]) {
				t.Fatalf("timeout lost its reservation: %v", engine.Snapshot())
			}
			check(engine.CheckRetry())
			if len(live.started) != 1 {
				t.Fatalf("retried before grace period: %v", live.started)
			}
			now = now.Add(12 * time.Second)
			switch outcome {
			case "late start":
				live.state = With(playing, "seek", 4000)
				check(engine.CheckRetry())
				if len(live.started) != 1 || Str(engine.state, "mode") != "playing" || Truthy(engine.current()["retry_at"]) {
					t.Fatalf("late start wasn’t adopted: %v; starts %v", engine.Snapshot(), live.started)
				}
			case "outside playback":
				live.state = With(playing, "uri", devmock.SpotifyRadio[1])
				check(engine.CheckRetry())
				if len(live.started) != 1 || Bool(engine.state, "enabled") {
					t.Fatal("retry overrode outside playback")
				}
			default:
				check(engine.CheckRetry())
				if len(live.started) != 2 || live.started[1] != devmock.SpotifySeed || engine.current()["id"] != reservation {
					t.Fatalf("retry did not keep the request: %v; starts %v", engine.Snapshot(), live.started)
				}
				check(engine.observe(playing))
				if outcome == "retry succeeds" {
					if Str(engine.state, "mode") != "playing" || !Bool(engine.state, "enabled") {
						t.Fatal("retry didn’t resume playback")
					}
					return
				}
				now = now.Add(10 * time.Second)
				check(engine.observe(live.state))
				now = now.Add(12 * time.Second)
				check(engine.CheckRetry())
				if !Bool(engine.state, "enabled") || len(live.started) != 3 || live.started[2] != next {
					t.Fatalf("exhausted retry didn’t advance: %v; starts %v", engine.Snapshot(), live.started)
				}
				var failed float64
				check(h.server.db().NewQuery("SELECT played FROM requests WHERE number = {:id}").
					Bind(map[string]any{"id": reservation}).Row(&failed))
				if failed != -1 {
					t.Fatalf("exhausted request status = %v", failed)
				}
			}
		})
	}
}
