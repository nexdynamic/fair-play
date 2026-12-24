package devmock

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Track is one catalogue entry (the Python tuple uri, title, artist, album,
// cover key, duration in seconds).
type Track struct {
	URI, Title, Artist, Album, Cover string
	Duration                         float64
}

func t(uri, title, artist, album, cover string, duration float64) Track {
	return Track{uri, title, artist, album, cover, duration}
}

var (
	catalogMu sync.RWMutex
	tracks    = []Track{
		t("tidal://song/1001", "Saltwater Hours", "Marlow Vance", "Low Tide Radio", "low-tide", 248),
		t("tidal://song/1002", "Shoreline Static", "Marlow Vance", "Low Tide Radio", "low-tide", 215),
		t("tidal://song/1003", "Gull Choir", "Marlow Vance", "Low Tide Radio", "low-tide", 192),
		t("tidal://song/1004", "Last Bus to Margate", "Marlow Vance", "Low Tide Radio", "low-tide", 301),
		t("tidal://song/2001", "Night Ferry", "The Halyards", "Blue Hour Crossings", "blue-hour", 274),
		t("tidal://song/2002", "Lantern Signal", "The Halyards", "Blue Hour Crossings", "blue-hour", 233),
		t("tidal://song/3001", "Paper Lanterns", "Ingrid Sólveig", "White Rooms", "white-rooms", 206),
		t("tidal://song/4001", "Concrete Garden", "Theo Marsh", "Monochrome Studies", "monochrome", 287),
		t("ytmusic/track@id=5001", "Fern Static", "Okonkwo & the Lowlands", "Understory", "fern-static", 222),
		t("soundcloud/track@trackId=6001", "Velvet Signal (Extended Mix)", "Rosa Kettle", "Velvet Signal", "velvet-signal", 389),
		t("tidal://song/7001", "Harbour Lights", "Penny Wren", "Harbour Lights", "harbour-lights", 199),
		t("tidal://song/8001", "An Untitled Demo With No Artwork And A Rather Long Title", "Unsigned", "", "", 177),
		t("tidal://song/9001", "The Harbour Theme (feat. Marisol Avery) [Penny Wren & Okonkwo Lowlands Extended Remix]",
			"Rosa Kettle", "The Harbour Theme (feat. Marisol Avery)", "harbour-lights", 440),
	}
	byURI = func() map[string]Track {
		m := map[string]Track{}
		for _, tr := range tracks {
			m[tr.URI] = tr
		}
		return m
	}()
)

// Tracks returns the searchable catalogue (TRACKS).
func Tracks() []Track {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	return append([]Track(nil), tracks...)
}

// TrackByURI looks a track up in BY_URI (which also holds radio and mix tracks).
func TrackByURI(uri string) (Track, bool) {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	tr, ok := byURI[uri]
	return tr, ok
}

// MustTrack is TrackByURI for fixtures that must exist.
func MustTrack(uri string) Track {
	tr, ok := TrackByURI(uri)
	if !ok {
		panic("devmock: unknown track " + uri)
	}
	return tr
}

// RegisterTrack adds tr to BY_URI and, if searchable, to TRACKS (once).
func RegisterTrack(tr Track, searchable bool) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	byURI[tr.URI] = tr
	if searchable {
		for _, existing := range tracks {
			if existing.URI == tr.URI {
				return
			}
		}
		tracks = append(tracks, tr)
	}
}

// Service is the Volumio service name for a URI.
func Service(uri string) string {
	switch {
	case strings.HasPrefix(uri, "spotify:"):
		return "spop"
	case strings.HasPrefix(uri, "tidal"):
		return "tidal"
	}
	return strings.SplitN(uri, "/", 2)[0]
}

type album struct {
	title, artist, cover string
	uris                 []string
}

var albums = map[string]album{
	"tidal://album/100":               {"Low Tide Radio", "Marlow Vance", "low-tide", []string{"tidal://song/1001", "tidal://song/1002", "tidal://song/1003", "tidal://song/1004"}},
	"tidal://album/200":               {"Blue Hour Crossings", "The Halyards", "blue-hour", []string{"tidal://song/2001", "tidal://song/2002"}},
	"tidal://playlist/900":            {"Office Fridays", "Playlist", "harbour-lights", []string{"tidal://song/7001", "tidal://song/3001", "tidal://song/2001", "tidal://song/4001"}},
	"ytmusic/artist@endpoint=okonkwo": {"Okonkwo & the Lowlands", "Artist", "fern-static", []string{"ytmusic/track@id=5001"}},
}

// albumOrder is ALBUMS' insertion order.
var albumOrder = []string{"tidal://album/100", "tidal://album/200", "tidal://playlist/900", "ytmusic/artist@endpoint=okonkwo"}

type playlist struct {
	name, cover string
	uris        []string
}

// Public playlists, shaped like the installed plugins answer them.
var tidalPlaylists = map[string]playlist{
	// One SoundCloud item shows how a disabled source looks.
	"6f1c0b4e-2d1a-4c55-9a51-0a1e5b7c9001": {"Office Fridays", "harbour-lights",
		[]string{"tidal://song/7001", "tidal://song/3001", "tidal://song/2001", "soundcloud/track@trackId=6001", "tidal://song/4001"}},
	// Longer than anyone's 50-request allowance.
	"6f1c0b4e-2d1a-4c55-9a51-0a1e5b7c9002": {"Every Track We Own, Twice Over", "blue-hour", func() []string {
		var tidal []string
		for _, tr := range tracks {
			if strings.HasPrefix(tr.URI, "tidal") {
				tidal = append(tidal, tr.URI)
			}
		}
		var out []string
		for i := 0; i < 7; i++ {
			out = append(out, tidal...)
		}
		return out
	}()},
	"6f1c0b4e-2d1a-4c55-9a51-0a1e5b7c9003": {"Nothing Here Yet", "monochrome", nil},
}

// A shared Tidal mix: no name in Volumio's answer, 130 tracks paged by
// offset/limit (as the real plugin does).
var tidalMixes = map[string]struct {
	name  string
	count int
}{"0011463b020140a34d9d9db2576815": {"", 130}}

var ytPlaylists = map[string]struct {
	name, cover string
	count       int
}{"PLmockFairPlayDemo00001": {"Understory Sessions", "fern-static", 12}}

const ytPage = 5

var (
	artMuState sync.Mutex
	artDelay   = 150 * time.Millisecond
	artCacheID = 1
)

// Art is the albumart path for a cover key ("" for none).
func Art(key string) string {
	if key == "" {
		return ""
	}
	artMuState.Lock()
	defer artMuState.Unlock()
	return fmt.Sprintf("/albumart?cacheid=%d&web=%s/extralarge", artCacheID, key)
}

// SongItem is a Volumio browse/search song item for tr.
func SongItem(tr Track) map[string]any {
	item := map[string]any{"uri": tr.URI, "service": Service(tr.URI), "type": "song", "title": tr.Title,
		"artist": tr.Artist, "album": tr.Album, "duration": tr.Duration}
	if tr.Cover != "" {
		item["albumart"] = Art(tr.Cover)
	}
	return item
}

func folderItem(uri string) map[string]any {
	a := albums[uri]
	return map[string]any{"uri": uri, "service": Service(uri), "type": "folder", "title": a.title, "artist": a.artist,
		"albumart": Art(a.cover)}
}

func mixPage(uri string, offset, limit int) map[string]any {
	key := uri[strings.LastIndex(uri, "/")+1:]
	found, ok := tidalMixes[key]
	if !ok {
		return map[string]any{"error": "No Result"}
	}
	var catalogue []Track
	for _, tr := range Tracks() {
		if strings.HasPrefix(tr.URI, "tidal://song/") {
			catalogue = append(catalogue, tr)
		}
	}
	items := []any{}
	for i := offset; i < min(found.count, offset+min(limit, 100)); i++ {
		original := catalogue[i%len(catalogue)]
		item := SongItem(original)
		item["uri"] = fmt.Sprintf("tidal://song/%d", 500000+i)
		item["trackNumber"] = i + 1
		copyTrack := original
		copyTrack.URI = item["uri"].(string)
		RegisterTrack(copyTrack, false)
		items = append(items, item)
	}
	return map[string]any{"navigation": map[string]any{
		"prev":  map[string]any{"uri": "tidal://mymusic/mixes"},
		"info":  map[string]any{"album": "", "albumart": "", "artist": "", "service": "tidal", "title": found.name, "type": "song", "uri": uri},
		"lists": []any{map[string]any{"availableListViews": []any{"list"}, "kind": "track", "items": items}},
	}}
}

// pyQuote is urllib.parse.quote(s, safe=”).
func pyQuote(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// pyUnquote is urllib.parse.unquote (invalid escapes are kept).
func pyUnquote(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		return v
	}
	return s
}

// pyJSONString encodes s as Python's json.dumps does (ASCII only).
func pyJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func playlistPage(uri string) map[string]any {
	if strings.HasPrefix(uri, "spotify:") {
		return map[string]any{} // spop with no browse source registered, as on the office player
	}
	if strings.HasPrefix(uri, "tidal://playlist/") {
		found, ok := tidalPlaylists[uri[strings.LastIndex(uri, "/")+1:]]
		if !ok {
			return map[string]any{"error": "No Result"}
		}
		items := []any{}
		for _, u := range found.uris {
			items = append(items, SongItem(MustTrack(u)))
		}
		return map[string]any{"navigation": map[string]any{
			"prev":  map[string]any{"uri": "tidal://playlist"},
			"info":  map[string]any{"album": found.name, "albumart": Art(found.cover), "artist": "", "service": "tidal", "type": "song", "uri": uri},
			"lists": []any{map[string]any{"availableListViews": []any{"list"}, "items": items}},
		}}
	}
	head, continuation, _ := strings.Cut(uri, "@continuation:o=")
	noResult := map[string]any{"error": "No Result"}
	_, encoded, ok := strings.Cut(head, "@endpoints:o=")
	if !ok {
		return noResult
	}
	var endpoints map[string]any
	if json.Unmarshal([]byte(pyUnquote(encoded)), &endpoints) != nil {
		return noResult
	}
	browse, _ := endpoints["browse"].(map[string]any)
	payload, _ := browse["payload"].(map[string]any)
	browseID, ok := payload["browseId"].(string)
	if !ok {
		return noResult
	}
	listID := ""
	if len(browseID) > 2 {
		listID = browseID[2:]
	}
	found, ok := ytPlaylists[listID]
	if !ok {
		return map[string]any{"navigation": map[string]any{"lists": []any{}}}
	}
	start := 0
	if continuation != "" {
		var token struct {
			Offset int `json:"offset"`
		}
		if json.Unmarshal([]byte(pyUnquote(continuation)), &token) != nil {
			return noResult
		}
		start = token.Offset
	}
	items := []any{}
	for i := start; i < min(found.count, start+ytPage); i++ {
		title := fmt.Sprintf("Understory Session %d", i+1)
		items = append(items, map[string]any{"service": "ytmusic", "type": "song", "title": title, "artist": "Okonkwo & the Lowlands",
			"albumart": Art(found.cover),
			"uri":      "ytmusic/song@explodeTrackData:o=" + pyQuote(fmt.Sprintf(`{"title": %s, "n": %d}`, pyJSONString(title), i))})
	}
	if start+ytPage < found.count {
		// Real continuations carry JSON with URLs in it, so they only survive double encoding.
		token := pyQuote(fmt.Sprintf(`{"offset": %d, "via": "https://music.youtube.com/x"}`, start+ytPage))
		items = append(items, map[string]any{"service": "ytmusic", "type": "item-no-menu", "title": "More", "icon": "fa fa-arrow-circle-right",
			"uri": head + "@continuation:o=" + token})
	}
	lists := []any{map[string]any{"title": fmt.Sprintf("Showing results %d - %d", start+1, start+len(items)), "items": items}}
	navigation := map[string]any{}
	if continuation == "" {
		navigation["info"] = map[string]any{"service": "ytmusic", "type": "playlist", "title": found.name, "albumart": Art(found.cover),
			"duration": fmt.Sprintf("Playlist • 2026 • %d tracks • 48 minutes", found.count)}
		lists = append(lists, map[string]any{"title": "Related playlists", "items": []any{map[string]any{"service": "ytmusic", "type": "folder", "title": "Elsewhere",
			"uri": "ytmusic/playlist@x"}}})
	}
	navigation["lists"] = lists
	return map[string]any{"navigation": navigation}
}

// ---------------------------------------------------------------- player ----

// PlayerState is the mock player (Python STATE). Times are Unix seconds.
type PlayerState struct {
	Status               string
	Track                *Track
	SeekBase             float64
	Since                float64
	Volume               int
	Mute                 bool
	DisableVolumeControl bool
	Offline              bool
	Connect              bool
	Pending              *Track
	ReadyAt              float64
	// MissingSources are music-source plugins the mock player doesn't have
	// (by plugin name: tidal, spop, ytmusic, soundcloud). Nil has them all.
	MissingSources []string
}

// musicSources is Volumio's REST browse without a URI: its active music
// sources, as the installed player lists them.
func musicSources() map[string]any {
	Lock.Lock()
	missing := append([]string(nil), State.MissingSources...)
	Lock.Unlock()
	all := []map[string]any{
		{"name": "TIDAL", "uri": "tidal://", "plugin_type": "music_service", "plugin_name": "tidal"},
		{"name": "Spotify", "uri": "spotify", "plugin_type": "music_service", "plugin_name": "spop"},
		{"name": "YouTube Music", "uri": "ytmusic", "plugin_type": "music_service", "plugin_name": "ytmusic"},
		{"name": "SoundCloud", "uri": "soundcloud", "plugin_type": "music_service", "plugin_name": "soundcloud"},
		{"name": "Web Radio", "uri": "radio", "plugin_type": "music_service", "plugin_name": "webradio"},
	}
	lists := []any{}
	for _, source := range all {
		if !contains(missing, source["plugin_name"].(string)) {
			lists = append(lists, source)
		}
	}
	return map[string]any{"navigation": map[string]any{"lists": lists}}
}

// Lock guards State (Python LOCK). Hold it for Update-style edits; the
// helper functions below take it themselves.
var Lock sync.Mutex

// State is the shared mock player. Read or write it only with Lock held.
var State = PlayerState{Status: "stop", Since: now(), Volume: 42}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// Update runs fn on State with Lock held.
func Update(fn func(s *PlayerState)) {
	Lock.Lock()
	defer Lock.Unlock()
	fn(&State)
}

// SaveState returns a copy of State, for tests to restore.
func SaveState() PlayerState {
	Lock.Lock()
	defer Lock.Unlock()
	return State
}

// RestoreState replaces State.
func RestoreState(s PlayerState) {
	Lock.Lock()
	defer Lock.Unlock()
	State = s
}

type scenario struct {
	uri, status string
	extras      func(s *PlayerState)
}

// Scenarios are the /__scenario names.
var scenarios = map[string]scenario{
	"colour":          {"tidal://song/1001", "play", nil},
	"dark":            {"tidal://song/2001", "play", nil},
	"light":           {"tidal://song/3001", "play", nil},
	"mono":            {"tidal://song/4001", "play", nil},
	"noart":           {"tidal://song/8001", "play", nil},
	"longtitle":       {"tidal://song/9001", "play", nil},
	"paused":          {"tidal://song/7001", "pause", nil},
	"stopped":         {"", "stop", nil},
	"connect":         {"tidal://song/5001x", "play", func(s *PlayerState) { s.Connect = true }},
	"fixed-volume":    {"", "", func(s *PlayerState) { s.DisableVolumeControl = true }},
	"variable-volume": {"", "", func(s *PlayerState) { s.DisableVolumeControl = false }},
	"offline":         {"", "", func(s *PlayerState) { s.Offline = true }},
	"online":          {"", "", func(s *PlayerState) { s.Offline = false }},
	// A restarted player: stopped at zero, with TIDAL still loading until "sources-ready".
	"restarted": {"", "", func(s *PlayerState) {
		s.Status, s.SeekBase, s.Pending, s.MissingSources = "stop", 0, nil, []string{"tidal"}
	}},
	"sources-ready": {"", "", func(s *PlayerState) { s.MissingSources = nil }},
	// Artwork that takes 1.5s and has never been seen (new cache id), to show the cover skeleton.
	"slow-art":       {"", "", nil},
	"fast-art":       {"", "", nil},
	"stream-failure": {"", "", func(s *PlayerState) { s.Status = "stop"; s.SeekBase = 10 }},
	"stream-end":     {"", "", nil},
}

// ScenarioNames lists the scenarios, sorted.
func ScenarioNames() []string {
	names := make([]string, 0, len(scenarios))
	for n := range scenarios {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ApplyScenario switches the mock player, as GET /__scenario?name= does.
func ApplyScenario(name string) bool {
	sc, ok := scenarios[name]
	if !ok {
		return false
	}
	if name == "slow-art" || name == "fast-art" {
		artMuState.Lock()
		if name == "slow-art" {
			artDelay = 1500 * time.Millisecond
		} else {
			artDelay = 150 * time.Millisecond
		}
		artCacheID++
		artMuState.Unlock()
	}
	Lock.Lock()
	defer Lock.Unlock()
	if sc.status != "" {
		var track *Track
		if tr, ok := TrackByURI(sc.uri); ok {
			track = &tr
		}
		setTrackLocked(track, sc.status)
		if sc.status == "pause" {
			State.SeekBase = 71
		}
	}
	if sc.extras != nil {
		sc.extras(&State)
	}
	if name == "stream-end" && State.Track != nil {
		State.Status, State.SeekBase, State.Since = "stop", State.Track.Duration, now()
	}
	return true
}

// seekNowLocked is seek_now: elapsed seconds, applying a natural end.
func seekNowLocked() float64 {
	elapsed := State.SeekBase
	if State.Status == "play" {
		elapsed += now() - State.Since
	}
	if tr := State.Track; tr != nil && State.Status == "play" && elapsed >= tr.Duration {
		// Natural end: Volumio stops and keeps the last position.
		State.Status, State.SeekBase, State.Since = "stop", tr.Duration, now()
		return tr.Duration
	}
	return elapsed
}

func setTrackLocked(track *Track, status string) {
	if track != nil {
		copyTrack := *track
		track = &copyTrack
	}
	State.Track, State.Status, State.SeekBase, State.Since, State.Connect, State.Pending = track, status, 0, now(), false, nil
}

// SetTrack starts track ("play") with Lock taken; status defaults to "play".
func SetTrack(track Track, status ...string) {
	s := "play"
	if len(status) > 0 {
		s = status[0]
	}
	Lock.Lock()
	defer Lock.Unlock()
	setTrackLocked(&track, s)
}

// MergeConflictFilesPrefix marks a pending Merge Conflict web radio track.
const MergeConflictFilesPrefix = "https://merge-conflict.example.test/api/files/"

// GetState is Volumio's getState for the mock player.
func GetState() map[string]any {
	Lock.Lock()
	defer Lock.Unlock()
	if State.Pending != nil && now() >= State.ReadyAt {
		setTrackLocked(State.Pending, "play")
	}
	seek := seekNowLocked()
	state := map[string]any{"status": State.Status, "position": 0, "title": "", "artist": "", "album": "",
		"albumart": "/albumart", "uri": "", "trackType": "flac", "seek": int(seek * 1000), "duration": 0,
		"samplerate": "44.1 kHz", "bitdepth": "16 bit", "channels": 2, "random": false, "repeat": false,
		"repeatSingle": false, "consume": false, "volume": State.Volume, "mute": State.Mute,
		"disableVolumeControl": State.DisableVolumeControl, "stream": false, "updatedb": false,
		"volatile": false, "service": "mpd"}
	if State.Connect {
		state["title"], state["artist"], state["service"] = "Someone’s Phone Mix", "Various Artists", "tidalconnect"
		state["volatile"], state["albumart"], state["duration"], state["uri"] = true, Art("velvet-signal"), 240, ""
	} else if tr := State.Track; tr != nil {
		item := SongItem(*tr)
		if strings.HasPrefix(tr.URI, MergeConflictFilesPrefix) {
			item["service"], item["title"], item["duration"] = "webradio", tr.URI[strings.LastIndex(tr.URI, "/")+1:], 0
		}
		for _, k := range []string{"title", "artist", "album", "uri", "service", "duration"} {
			state[k] = item[k]
		}
		if art, ok := item["albumart"]; ok {
			state["albumart"] = art
		}
	}
	return state
}

// Command applies a REST command (cmd with parsed query params).
func Command(cmd string, params url.Values) map[string]any {
	Lock.Lock()
	defer Lock.Unlock()
	seek := seekNowLocked()
	stamp := time.Now().UnixMilli()
	switch {
	case cmd == "volume":
		value := params.Get("volume")
		if State.DisableVolumeControl {
			return map[string]any{"time": stamp, "response": "volume Success"} // Volumio ignores it quietly
		}
		switch value {
		case "mute":
			State.Mute = true
		case "unmute":
			State.Mute = false
		default:
			if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
				State.Volume = max(0, min(100, n))
				State.Mute = false
			}
		}
	case cmd == "pause" && State.Status == "play":
		State.Status, State.SeekBase, State.Since = "pause", seek, now()
	case cmd == "play" && State.Track != nil && State.Status != "play":
		base := 0.0
		if State.Status == "pause" {
			base = seek
		}
		State.Status, State.SeekBase, State.Since = "play", base, now()
	case cmd == "stop":
		State.Status, State.SeekBase, State.Since = "stop", 0, now()
	case cmd == "random" || cmd == "repeat":
	default:
		return map[string]any{"Error": "command not recognized"}
	}
	return map[string]any{"time": stamp, "response": cmd + " Success"}
}

// SearchResults is Volumio's search answer; service filters items ("" = all).
func SearchResults(term, service string) map[string]any {
	term = strings.ToLower(term)
	hits := []any{}
	for _, tr := range Tracks() {
		text := strings.ToLower(tr.Title + " " + tr.Artist + " " + tr.Album)
		if (term == "all" || strings.Contains(text, term)) && (service == "" || Service(tr.URI) == service) {
			hits = append(hits, SongItem(tr))
		}
	}
	folders := []any{}
	for _, uri := range albumOrder {
		a := albums[uri]
		if (term == "all" || strings.Contains(strings.ToLower(a.title+" "+a.artist), term)) && (service == "" || Service(uri) == service) {
			folders = append(folders, folderItem(uri))
		}
	}
	return map[string]any{"navigation": map[string]any{"lists": []any{
		map[string]any{"title": "Tracks", "items": hits},
		map[string]any{"title": "Albums", "items": folders},
	}}}
}

func sendJSON(w http.ResponseWriter, data any, status int) {
	body, _ := json.Marshal(data)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func offline() bool {
	Lock.Lock()
	defer Lock.Unlock()
	return State.Offline
}

// VolumioHandler serves the mock REST API:
//
//	GET  /api/v1/getState, /api/v1/commands/?cmd=, /api/v1/search?query=, /api/v1/browse?uri=
//	POST /api/v1/replaceAndPlay
//	GET  /albumart?web=<key>, /__scenario?name=, /__state
func VolumioHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			volumioPost(w, r)
			return
		}
		q := r.URL.Query()
		path := r.URL.Path
		switch {
		case path == "/__scenario":
			name := q.Get("name")
			if !ApplyScenario(name) {
				sendJSON(w, map[string]any{"error": "unknown scenario", "choices": ScenarioNames()}, 400)
				return
			}
			sendJSON(w, map[string]any{"scenario": name}, 200)
			return
		case path == "/__state":
			sendJSON(w, GetState(), 200)
			return
		}
		if offline() && strings.HasPrefix(path, "/api/") {
			sendJSON(w, map[string]any{"error": "offline"}, 503)
			return
		}
		switch {
		case path == "/api/v1/getState":
			sendJSON(w, GetState(), 200)
		case path == "/api/v1/commands" || path == "/api/v1/commands/":
			sendJSON(w, Command(q.Get("cmd"), q), 200)
		case path == "/api/v1/search":
			term := q.Get("query")
			if strings.ToLower(term) == "fail" {
				sendJSON(w, map[string]any{"error": "Provider timed out"}, 500)
				return
			}
			sendJSON(w, SearchResults(term, ""), 200)
		case path == "/api/v1/browse" && q.Get("uri") == "tidal://mymusic/mixes":
			items := []any{}
			for key, mix := range tidalMixes {
				title := mix.name
				if title == "" {
					title = "My Mix 1"
				}
				items = append(items, map[string]any{"uri": "tidal://mymusic/mixes/" + key, "service": "tidal", "type": "folder", "title": title})
			}
			sendJSON(w, map[string]any{"navigation": map[string]any{"lists": []any{map[string]any{"items": items}}}}, 200)
		case path == "/api/v1/browse" && !q.Has("uri"):
			sendJSON(w, musicSources(), 200)
		case path == "/api/v1/browse":
			// Volumio's REST browse runs decodeURIComponent on the already-decoded value.
			uri := pyUnquote(q.Get("uri"))
			intParam := func(name string, fallback int) int {
				if n, err := strconv.Atoi(q.Get(name)); err == nil && n != 0 {
					return n
				}
				return fallback
			}
			switch {
			case strings.HasPrefix(uri, "tidal://mymusic/mixes/"):
				time.Sleep(400 * time.Millisecond)
				sendJSON(w, mixPage(uri, intParam("offset", 0), intParam("limit", 100)), 200)
			case strings.HasPrefix(uri, "tidal://playlist/") || strings.HasPrefix(uri, "ytmusic/playlist@") || strings.HasPrefix(uri, "spotify:playlist:"):
				time.Sleep(400 * time.Millisecond)
				sendJSON(w, playlistPage(uri), 200)
			default:
				a, ok := albums[uri]
				if !ok {
					sendJSON(w, map[string]any{"navigation": map[string]any{"lists": []any{}}}, 200)
					return
				}
				time.Sleep(400 * time.Millisecond) // Let the loading state be seen.
				items := []any{}
				for _, u := range a.uris {
					items = append(items, SongItem(MustTrack(u)))
				}
				sendJSON(w, map[string]any{"navigation": map[string]any{"lists": []any{map[string]any{"items": items}}}}, 200)
			}
		case path == "/albumart":
			key := strings.SplitN(q.Get("web"), "/", 2)[0]
			png := Artwork(key)
			if png == nil {
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(404)
				_, _ = w.Write([]byte("not found"))
				return
			}
			artMuState.Lock()
			delay := artDelay
			artMuState.Unlock()
			time.Sleep(delay)
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Length", strconv.Itoa(len(png)))
			_, _ = w.Write(png)
		default:
			sendJSON(w, map[string]any{"error": "not found"}, 404)
		}
	})
}

func volumioPost(w http.ResponseWriter, r *http.Request) {
	if offline() {
		sendJSON(w, map[string]any{"error": "offline"}, 503)
		return
	}
	if r.URL.Path != "/api/v1/replaceAndPlay" {
		sendJSON(w, map[string]any{"error": "not found"}, 404)
		return
	}
	var body map[string]any
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	item, _ := body["item"].(map[string]any)
	uri, _ := item["uri"].(string)
	if item["service"] == "webradio" && item["type"] == "webradio" {
		if !contains(MergeConflictAudioURLs(), uri) {
			sendJSON(w, map[string]any{"response": "error"}, 200)
			return
		}
		title, _ := item["title"].(string)
		duration, _ := item["duration"].(float64)
		track := Track{URI: uri, Title: title, Artist: "Merge Conflict", Duration: duration}
		Update(func(s *PlayerState) { s.Status, s.Pending, s.ReadyAt = "stop", &track, now()+4 })
		sendJSON(w, map[string]any{"response": "success"}, 200)
		return
	}
	track, ok := TrackByURI(uri)
	if !ok || strings.HasPrefix(track.URI, "soundcloud") {
		sendJSON(w, map[string]any{"response": "error"}, 200) // Mirrors SoundCloud tracks failing to start.
		return
	}
	SetTrack(track)
	sendJSON(w, map[string]any{"response": "success"}, 200)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
