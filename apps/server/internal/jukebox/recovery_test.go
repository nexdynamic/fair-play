package jukebox

import (
	"slices"
	"testing"
	"time"

	"github.com/nexdynamic/fair-play/internal/devmock"
)

// restartPlayer drops the player and brings it back stopped at zero with the
// same song, without the named sources, as a restarted Volumio does.
func restartPlayer(t *testing.T, h *harness, missing ...string) {
	t.Helper()
	devmock.ApplyScenario("offline")
	eventually(t, func() bool { return !h.server.Engine.Connected() })
	devmock.Update(func(p *devmock.PlayerState) {
		p.Status, p.SeekBase, p.Pending, p.MissingSources = "stop", 0, nil, missing
	})
	devmock.ApplyScenario("online")
	eventually(t, func() bool { return h.server.Engine.Connected() })
}

func playing(h *harness, uri string) func() bool {
	return func() bool { return h.currentURI() == uri && h.playbackMode() == "playing" && speakers() == uri }
}

func TestSongResumesAfterThePlayerRestarts(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA, loadB)
	h.act(alex, "start")
	eventually(t, playing(h, loadA))
	restartPlayer(t, h)
	eventually(t, playing(h, loadA))
	if got := devmock.Loads(); !slices.Equal(got, []string{loadA, loadA}) {
		t.Fatalf("loads = %v", got)
	}
}

func TestPlaybackWaitsForASlowSource(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA, loadB)
	h.act(alex, "start")
	eventually(t, playing(h, loadA))
	restartPlayer(t, h, "tidal")
	eventually(t, func() bool { return Str(Obj(h.server.Engine.Snapshot(), "current"), "waitingFor") == "tidal" })
	time.Sleep(time.Second)
	if got := devmock.Loads(); len(got) != 1 {
		t.Fatalf("asked for a track before its source loaded: %v", got)
	}
	if !slices.Contains(h.server.EnabledSources(nil), "tidal") || len(h.server.lostSources()) != 0 {
		t.Fatal("a source that is still loading was dropped")
	}
	// Open pages are told what it waits for.
	var sent M
	h.server.Events.Bind("", func(changes M) { sent = Merge(sent, changes) })
	h.server.PublishQueue()
	if got := Str(Obj(Obj(Obj(sent, "queue"), "playback"), "current"), "waitingFor"); got != "tidal" {
		t.Fatalf("live update says waiting for %q", got)
	}
	// Skipping works meanwhile, and shows at once.
	h.act(alex, "next")
	if h.currentURI() != loadB {
		t.Fatalf("shown after skip = %s", h.currentURI())
	}
	devmock.Update(func(p *devmock.PlayerState) { p.MissingSources = nil })
	eventually(t, playing(h, loadB))
}

func TestASourceThatNeverReturnsIsReportedAndRecovers(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA)
	h.act(alex, "start")
	eventually(t, playing(h, loadA))
	h.server.prov.mu.Lock()
	h.server.prov.settling.window = 600 * time.Millisecond
	h.server.prov.mu.Unlock()
	restartPlayer(t, h, "tidal")
	eventually(t, func() bool { return slices.Equal(h.server.lostSources(), []string{"tidal"}) })
	if slices.Contains(h.server.EnabledSources(nil), "tidal") {
		t.Fatal("an uninstalled source still counts as playable")
	}
	devmock.Update(func(p *devmock.PlayerState) { p.MissingSources = nil })
	if err := h.server.detectPlugins(); err != nil {
		t.Fatal(err)
	}
	if len(h.server.lostSources()) != 0 || !slices.Contains(h.server.EnabledSources(nil), "tidal") {
		t.Fatal("the source didn't come back")
	}
}

func TestADeliberateStopStillReleases(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA, loadB)
	h.act(alex, "start")
	eventually(t, playing(h, loadA))
	// A brief drop while the music carries on, then someone presses stop.
	devmock.ApplyScenario("offline")
	eventually(t, func() bool { return !h.server.Engine.Connected() })
	devmock.ApplyScenario("online")
	eventually(t, func() bool {
		return h.server.Engine.Connected() && Obj(Obj(h.server.Engine.Snapshot(), "current"), "lost") == nil
	})
	devmock.Command("stop", nil)
	eventually(t, func() bool { return h.playbackMode() == "off" })
}

func TestAPausedSongStaysQuietAfterARestart(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA)
	h.act(alex, "start")
	eventually(t, playing(h, loadA))
	h.act(alex, "pause")
	eventually(t, func() bool { return h.playbackMode() == "paused" })
	restartPlayer(t, h)
	eventually(t, func() bool { return h.playbackMode() == "off" })
	if speakers() != "" {
		t.Fatal("a paused song started by itself")
	}
}

func TestLongAbsenceAndFinishedSongs(t *testing.T) {
	for name, tc := range map[string]struct {
		ago  float64
		want string
	}{"moves on when the song would have ended": {600, loadB}, "stays quiet after a long absence": {3600, ""}} {
		t.Run(name, func(t *testing.T) {
			h, alex := loadingHarness(t, nil, loadA, loadB)
			h.act(alex, "start")
			eventually(t, playing(h, loadA))
			devmock.ApplyScenario("offline")
			eventually(t, func() bool { return Obj(Obj(h.server.Engine.Snapshot(), "current"), "lost") != nil })
			e := h.server.Engine
			e.gate.Lock()
			e.Save("current", With(e.current(), "lost", M{"at": h.server.Wall() - tc.ago, "seek": 1.0}))
			e.gate.Unlock()
			devmock.Update(func(p *devmock.PlayerState) { p.Status, p.SeekBase = "stop", 0 })
			devmock.ApplyScenario("online")
			if tc.want == "" {
				eventually(t, func() bool { return h.playbackMode() == "off" })
				return
			}
			eventually(t, playing(h, tc.want))
		})
	}
}
