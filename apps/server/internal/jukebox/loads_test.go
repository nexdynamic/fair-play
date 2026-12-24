package jukebox

import (
	"slices"
	"testing"
	"time"

	"github.com/nexdynamic/fair-play/internal/devmock"
)

const (
	loadA = "tidal://song/1001"
	loadB = "tidal://song/1002"
	loadC = "tidal://song/1003"
	loadD = "tidal://song/1004"
)

// loadingHarness starts the jukebox with the given requests on a slow player.
func loadingHarness(t *testing.T, delays map[string]time.Duration, uris ...string) (*harness, string) {
	t.Helper()
	h, _, _ := liveHarness(t, false)
	devmock.SlowLoads(delays)
	t.Cleanup(func() { devmock.SlowLoads(nil) })
	alex, _ := h.join("Alex")
	for _, uri := range uris {
		if r := h.post("/api/request", alex, M{"track": devmock.SongItem(devmock.MustTrack(uri))}); r.Status != 200 {
			t.Fatalf("request %s: %+v", uri, r)
		}
	}
	return h, alex
}

// act sends a playback action that must succeed without waiting for the player.
func (h *harness) act(token, action string) {
	h.t.Helper()
	began := time.Now()
	if r := h.post("/api/playback", token, M{"action": action}); r.Status != 200 {
		h.t.Fatalf("%s: %+v", action, r)
	}
	if took := time.Since(began); took > 800*time.Millisecond {
		h.t.Fatalf("%s waited %v for the player", action, took)
	}
}

// speakers is the track the player is playing, whoever chose it.
func speakers() string {
	state := devmock.GetState()
	if Str(state, "status") != "play" {
		return ""
	}
	return Str(state, "uri")
}

func TestSkipInterruptsALoadingTrack(t *testing.T) {
	h, alex := loadingHarness(t, map[string]time.Duration{loadA: 2 * time.Second}, loadA, loadB)
	h.act(alex, "start")
	h.act(alex, "next")
	if h.currentURI() != loadB {
		t.Fatalf("shown after skip = %s, want %s", h.currentURI(), loadB)
	}
	eventually(t, func() bool { return speakers() == loadB && h.playbackMode() == "playing" })

	// The skipped track finishes loading and cuts in. Fair Play keeps control.
	eventually(t, func() bool { return len(devmock.Loads()) == 3 })
	eventually(t, func() bool { return speakers() == loadB && h.playbackMode() == "playing" })
	if got := devmock.Loads(); !slices.Equal(got, []string{loadA, loadB, loadB}) {
		t.Fatalf("loads = %v", got)
	}
	for _, event := range h.playEvents() {
		if event.Kind == "takeover" {
			t.Fatal("a late load was logged as a takeover")
		}
	}
}

func TestRapidSkipsLoadOnlyTheLastTrack(t *testing.T) {
	h, alex := loadingHarness(t, map[string]time.Duration{loadA: time.Minute}, loadA, loadB, loadC, loadD)
	h.act(alex, "start")
	for range 3 {
		h.act(alex, "next")
	}
	if h.currentURI() != loadD {
		t.Fatalf("shown after three skips = %s, want %s", h.currentURI(), loadD)
	}
	eventually(t, func() bool { return h.currentURI() == loadD && h.playbackMode() == "playing" })
	if got := devmock.Loads(); !slices.Equal(got, []string{loadA, loadD}) {
		t.Fatalf("loads = %v", got)
	}
}

func TestSkippingTheLastLoadingTrackStaysSilent(t *testing.T) {
	h, alex := loadingHarness(t, map[string]time.Duration{loadA: 1500 * time.Millisecond}, loadA)
	h.act(alex, "start")
	h.act(alex, "next")
	if h.playbackMode() != "waiting" {
		t.Fatalf("mode = %s", h.playbackMode())
	}
	// It starts anyway: Fair Play stops it instead of letting go.
	time.Sleep(1600 * time.Millisecond)
	eventually(t, func() bool { return speakers() == "" })
	if h.playbackMode() != "waiting" {
		t.Fatalf("mode after the late start = %s", h.playbackMode())
	}
}

func TestTakeoverWhilePlayingStillReleases(t *testing.T) {
	h, alex := loadingHarness(t, nil, loadA, loadB)
	h.act(alex, "start")
	eventually(t, func() bool { return h.currentURI() == loadA && h.playbackMode() == "playing" })
	devmock.SetTrack(devmock.MustTrack("tidal://song/7001"))
	eventually(t, func() bool { return h.playbackMode() == "off" })
	if speakers() != "tidal://song/7001" {
		t.Fatal("Fair Play took the speakers back")
	}
}
