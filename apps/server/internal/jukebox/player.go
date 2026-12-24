package jukebox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var playerFields = []string{"status", "title", "artist", "album", "service", "duration", "seek", "volatile", "trackType", "uri"}

// PlayerPayload is the browser-safe playback view, including proven native Spotify continuation.
func (s *Server) PlayerPayload(state M) M {
	state = s.SpotifyPlaybackState(state)
	data := M{}
	for _, k := range playerFields {
		data[k] = state[k]
	}
	data["albumart"] = nullable(ArtURL(s.ArtSource(state["albumart"])))
	var volume any
	if f, ok := strictFloat(state["volume"]); ok {
		volume = math.Max(0, math.Min(100, math.Trunc(f)))
	}
	data["volume"] = volume
	if s.Live != nil {
		revision := float64(s.Live.Revision())
		if r, ok := state["_revision"]; ok {
			revision = ToFloat(r)
		}
		received := s.Live.Received()
		if r, ok := state["_received"]; ok {
			received = ToFloat(r)
		}
		data["sequence"] = revision
		data["sampleAgeMs"] = math.Max(0, (s.Mono()-received)*1000)
		data["streamId"] = s.Events.Instance
		if r, ok := state["_spotify_revision"]; ok {
			data["sequence"] = r
			data["streamId"] = s.Events.Instance + ":spotify:" + AnyStr(state["_spotify_epoch"])
		}
	}
	data["mute"] = Bool(state, "mute")
	data["disableVolumeControl"] = Bool(state, "disableVolumeControl")
	engine := s.Engine.Snapshot()
	current := Obj(engine, "current")
	if current != nil {
		track := Obj(current, "track")
		if s.isCatalogue(Str(track, "service")) && !Bool(state, "volatile") &&
			!strings.HasSuffix(AnyStr(state["service"]), "connect") && s.SameTrack(state, track) {
			for _, k := range []string{"title", "artist", "album", "service", "uri", "duration"} {
				if v, ok := track[k]; ok {
					data[k] = v
				} else {
					data[k] = ""
				}
			}
			data["albumart"] = nullable(ArtURL(s.ArtSource(track["albumart"])))
		}
	}
	radio := Obj(engine, "autoplay")
	radioTrack := Obj(radio, "current")
	if Str(engine, "mode") == "autoplay" && radioTrack != nil && s.Radio != nil && s.Radio.Matches(state, radioTrack) &&
		!Bool(state, "volatile") && !strings.HasSuffix(AnyStr(state["service"]), "connect") {
		data["service"] = radioTrack["service"]
		for _, key := range []string{"title", "artist", "album"} {
			if Truthy(state[key]) {
				data[key] = state[key]
			} else if v, ok := radioTrack[key]; ok {
				data[key] = v
			} else {
				data[key] = ""
			}
		}
		if !Truthy(data["albumart"]) {
			data["albumart"] = nullable(ArtURL(s.ArtSource(radioTrack["albumart"])))
		}
	}
	if key := s.rememberLikeTrack(data, state, Obj(current, "track"), radioTrack); key != "" {
		data["likeKey"] = key
	}
	return data
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SetVolume applies a validated volume action through Volumio's command API.
// A level above playback.maxVolume is set to the cap, and an unmute that
// brings back a louder level is turned down to it.
//
// Volumio replies {"response": "volume Success"} even when the mixer rejects
// it, so the real level is always re-read from getState afterwards.
func (s *Server) SetVolume(body M, person string) (M, error) {
	action, _ := body["action"].(string)
	if action != "set" && action != "mute" && action != "unmute" {
		return nil, userErr("Choose a volume action: set, mute or unmute.")
	}
	var value any = action
	if action == "set" {
		level, isNum := body["volume"].(float64)
		if !isNum {
			return nil, userErr("Volume must be a number from 0 to 100.")
		}
		if level != math.Trunc(level) && !isJSONInt(body["volume"]) {
			return nil, userErr("Volume must be a whole number from 0 to 100.")
		}
		if level < 0 || level > 100 {
			return nil, userErr("Volume must be between 0 and 100.")
		}
		value = s.clampVolume(int(level))
	}
	state, err := s.FetchVolumio("getState", nil, 0)
	if err != nil {
		return nil, volumioErr("Volumio isn’t answering, so the volume wasn’t changed.", "", "")
	}
	if Bool(state, "disableVolumeControl") {
		return nil, playerErr("Volume is fixed for this output in Volumio.", 409, "volume_fixed")
	}
	result, err := s.VolumioCommand("volume", M{"volume": value})
	if err != nil {
		return nil, volumioErr("Volumio didn’t respond to the volume change.", "", "")
	}
	if result == nil || Truthy(result["Error"]) || !strings.Contains(strings.ToLower(AnyStr(result["response"])), "success") {
		return nil, volumioErr("Volumio couldn’t change the volume.", "volumio_rejected", "")
	}
	s.ForgetPlayerState()
	from := Num(state, "volume")
	if fresh, err := s.FetchVolumio("getState", nil, 0); err == nil {
		state = fresh // The command was accepted; otherwise the next poll reconciles.
	}
	if action == "unmute" && s.overCap(state) {
		if _, err := s.VolumioCommand("volume", M{"volume": s.MaxVolume()}); err == nil {
			s.ForgetPlayerState()
			if fresh, err := s.FetchVolumio("getState", nil, 0); err == nil {
				state = fresh
			}
		}
	}
	s.Plays.Volume(person, from, Num(state, "volume"), action)
	requested := M{"action": action, "volume": nil}
	if action == "set" {
		requested["volume"] = value
	}
	return With(s.PlayerPayload(state), "requested", requested), nil
}

func isJSONInt(v any) bool { _, ok := v.(int); return ok }

// PlayTrack replaces Volumio's queue with this one track and starts it.
func (s *Server) PlayTrack(track M) error { return s.playTrack(track, true) }

// SendTrack is PlayTrack without waiting for the player to start the track.
func (s *Server) SendTrack(track M) error { return s.playTrack(track, false) }

func (s *Server) playTrack(track M, wait bool) error {
	if s.Cfg.ReadOnly {
		return playerErr("Playback is disabled in this read-only instance.", 0, "")
	}
	if !s.ServiceEnabled(Str(track, "service")) {
		return playerErr("This music source is unavailable.", 409, "source_disabled")
	}
	item := M{}
	for _, k := range []string{"uri", "service", "title", "artist"} {
		if v, ok := track[k]; ok {
			item[k] = v
		}
	}
	item["type"] = "song"
	if s.isCatalogue(Str(track, "service")) {
		// The installed webradio explodeUri accepts the whole descriptor unchanged.
		// Its HTTP item is played by MPD; the fair queue retains the stable record URI.
		item = M{"uri": track["streamUri"], "service": "webradio", "type": "webradio",
			"title": track["title"], "name": track["title"], "artist": s.ServiceName(Str(track, "service")), "duration": track["duration"]}
	}
	if s.Live != nil {
		var err error
		if wait {
			_, err = s.Live.Replace(item, func(state M) bool { return s.SameTrack(state, track) })
		} else {
			err = s.Live.Play(item)
		}
		if err != nil && !errors.Is(err, ErrProviderPlayback) && errors.Is(err, ErrTransport) {
			return volumioErr(err.Error(), "", "")
		}
		return err
	}
	if s.Cfg.Volumio == "" {
		return errNoPlayer
	}
	payload, _ := json.Marshal(M{"item": item, "list": []any{item}})
	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Post(s.Cfg.Volumio+"/api/v1/replaceAndPlay", "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var result M
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || Str(result, "response") != "success" {
		return errors.New("Volumio did not accept the track.")
	}
	return nil
}

var (
	soundcloudID = regexp.MustCompile(`trackId=(\d+)`)
	youtubeID    = regexp.MustCompile(`"videoId":"([A-Za-z0-9_-]{11})"`)
)

// SameTrack decides whether a Volumio state is playing this request's track.
func (s *Server) SameTrack(state, track M) bool {
	uri := AnyStr(state["uri"])
	wanted := AnyStr(track["streamUri"])
	if wanted == "" {
		wanted = AnyStr(track["uri"])
	}
	// Volumio 4 reports service=mpd when pausing a native Tidal song.
	// The exact nonempty track URI still identifies the same request.
	if uri != "" && uri == wanted {
		return true
	}
	if strings.HasPrefix(uri, "tidal://song/") && strings.HasPrefix(wanted, "tidal://song/") {
		return false // Stable provider IDs override a coincidentally equal title.
	}
	if s.isCatalogue(Str(track, "service")) {
		return false // A matching title cannot identify a remote recording.
	}
	if !equalAny(state["service"], track["service"]) {
		return false
	}
	// SoundCloud and YouTube Music return canonical URIs after browsing/search.
	switch Str(track, "service") {
	case "soundcloud":
		a, b := soundcloudID.FindStringSubmatch(uri), soundcloudID.FindStringSubmatch(wanted)
		return a != nil && b != nil && a[1] == b[1]
	case "ytmusic":
		ua, ub := pyUnquote(uri), pyUnquote(wanted)
		a, b := youtubeID.FindStringSubmatch(ua), youtubeID.FindStringSubmatch(ub)
		if a != nil && b != nil {
			return a[1] == b[1]
		}
	}
	// Exact URI wins; title is a fallback for plugins that rewrite opaque URIs.
	return uri != "" && strings.EqualFold(Clean(state["title"], 300), Clean(track["title"], 300))
}

func equalAny(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

// SpotifyPlaybackState overlays proven native Spotify continuation on a Volumio state.
func (s *Server) SpotifyPlaybackState(state M) M {
	session := Obj(s.Engine.Snapshot(), "autoplay")
	if Str(session, "kind") != "spotify-native" || !in(Str(session, "status"), "armed", "starting", "playing", "paused") || s.Spotify == nil {
		return state
	}
	current := Obj(session, "current")
	result, err := s.Spotify.PlaybackState(state, Str(current, "uri"))
	if err != nil || result == nil {
		result = state
	}
	// The non-consume Volumio bridge can keep the old seed URI throughout
	// native autoplay. It is neither a new recommendation nor takeover proof.
	if current != nil && equalAny(result["uri"], Obj(session, "seed")["uri"]) && !Bool(result, "volatile") &&
		!Bool(result, "_spotify_external") && in(AnyStr(result["service"]), "spop", "spotify") {
		status := "play"
		if Str(session, "status") == "paused" {
			status = "pause"
		}
		received := any(session["sampled"])
		if !Truthy(received) {
			received = s.Mono()
		}
		result = With(result, "uri", current["uri"], "title", current["title"], "artist", current["artist"],
			"album", current["album"], "albumart", current["albumart"],
			"seek", Num(session, "seek")*1000, "duration", NumOr(session, "duration", 0), "status", status,
			"_received", received, "_spotify_revision", s.Spotify.StatusRevision(), "_spotify_epoch", s.Spotify.Epoch(),
			"_spotify_stale", true)
	}
	return result
}

func in(v string, options ...string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

// strictFloat is float(value) for a JSON number or numeric string; booleans and null are not numbers.
func strictFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

// pyUnquote is urllib.parse.unquote: invalid escapes are left as they are.
func pyUnquote(s string) string {
	if out, err := url.PathUnescape(s); err == nil {
		return out
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
