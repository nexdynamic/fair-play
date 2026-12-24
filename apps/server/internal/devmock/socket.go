package devmock

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SocketMock is the Engine.IO 3 / Socket.IO 2 mock of Volumio's socket,
// sharing the REST mock's State. The development runner uses HTTP
// long-polling on a separate loopback port; WebSocket works too.
type SocketMock struct {
	*Server
	sio *sioServer

	mu        sync.Mutex
	items     []any // native queue items
	position  int
	manual    bool
	failure   bool
	empty     bool
	settings  map[string]any
	failNext  bool
	monitorWG sync.WaitGroup
}

// DefaultYoutubeSettings are YouTube Music's initial playback settings.
func DefaultYoutubeSettings() map[string]any {
	return map[string]any{"player": map[string]any{"label": "MPD (default)", "value": "mpd"}, "autoplay": false,
		"autoplayClearQueue": false, "addToHistory": true, "prefetch": true, "preferOpus": false}
}

// StartSocket serves the Socket.IO mock on addr and starts its 50ms state
// monitor, which broadcasts pushState whenever anything but seek changes.
func StartSocket(addr string) (*SocketMock, error) {
	m := &SocketMock{sio: newSIOServer(), settings: DefaultYoutubeSettings()}
	for n := 1; n <= 2; n++ {
		uri := "ytmusic/track@id=radio" + strconv.Itoa(n)
		RegisterTrack(Track{uri, "Radio recording " + strconv.Itoa(n), "Mock Radio", "Provider recommendations", "fern-static", 180}, false)
	}
	m.register()
	m.sio.connect = func() bool { return !offline() }
	srv := newServer()
	srv.extra = func() { close(m.sio.closed) }
	m.Server = srv
	if _, err := srv.listen(addr, m.sio); err != nil {
		return nil, err
	}
	m.monitorWG.Add(2)
	go func() { defer m.monitorWG.Done(); m.monitor() }()
	go func() { defer m.monitorWG.Done(); m.sio.reap() }()
	return m, nil
}

// YoutubeSettings returns the mock's current YouTube Music settings.
func (m *SocketMock) YoutubeSettings() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyMap(m.settings)
}

// NativeQueue returns the mock's native queue items and position.
func (m *SocketMock) NativeQueue() ([]any, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]any(nil), m.items...), m.position
}

func (m *SocketMock) currentState() map[string]any {
	value := GetState()
	m.mu.Lock()
	defer m.mu.Unlock()
	value["position"] = m.position
	// Match the real spop/core bridge: native radio changes do not rewrite
	// Volumio's ordinary queue item, so its URI can remain the original seed.
	if value["service"] == "spop" && len(m.items) > 0 {
		item, _ := m.items[0].(map[string]any)
		value["uri"], value["title"], value["artist"] = item["uri"], item["title"], item["artist"]
	}
	return value
}

func (m *SocketMock) publishQueue() {
	m.mu.Lock()
	items := append([]any{}, m.items...)
	m.mu.Unlock()
	m.sio.emit("pushQueue", items, "")
}

func (m *SocketMock) advance() {
	m.mu.Lock()
	if m.failure || m.empty {
		m.mu.Unlock()
		return
	}
	if m.position+1 >= len(m.items) {
		for n := 1; n <= 2; n++ {
			m.items = append(m.items, SongItem(MustTrack("ytmusic/track@id=radio"+strconv.Itoa(n))))
		}
	}
	m.position++
	uri, _ := m.items[m.position].(map[string]any)["uri"].(string)
	m.mu.Unlock()
	SetTrack(MustTrack(uri))
	m.publishQueue()
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

// pyStr is str(value) for decoded JSON scalars.
func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	}
	data, _ := json.Marshal(v)
	return string(data)
}

func (m *SocketMock) register() {
	s := m.sio
	s.on("search", func(sid string, data any) {
		d := asMap(data)
		value, _ := d["value"].(string)
		plugin, _ := d["plugin_name"].(string)
		if !offline() && strings.ToLower(value) != "fail" {
			s.emit("pushBrowseLibrary", SearchResults(value, plugin), sid)
		}
	})
	s.on("getQueue", func(sid string, _ any) {
		Lock.Lock()
		track := State.Track
		Lock.Unlock()
		m.mu.Lock()
		if len(m.items) == 0 && track != nil {
			m.items = []any{SongItem(*track)}
		}
		items := append([]any{}, m.items...)
		m.mu.Unlock()
		s.emit("pushQueue", items, sid)
	})
	s.on("getUiConfig", func(sid string, _ any) {
		m.mu.Lock()
		var content []any
		for _, k := range []string{"player", "autoplay", "autoplayClearQueue", "addToHistory", "prefetch", "preferOpus"} {
			if v, ok := m.settings[k]; ok {
				content = append(content, map[string]any{"id": k, "value": v})
			}
		}
		for k, v := range m.settings {
			if !contains([]string{"player", "autoplay", "autoplayClearQueue", "addToHistory", "prefetch", "preferOpus"}, k) {
				content = append(content, map[string]any{"id": k, "value": v})
			}
		}
		m.mu.Unlock()
		s.emit("pushUiConfig", map[string]any{"sections": []any{map[string]any{"content": content}}}, sid)
	})
	s.on("callMethod", func(sid string, data any) {
		d := asMap(data)
		switch {
		case d["endpoint"] == "music_service/ytmusic" && d["method"] == "configSavePlayback":
			m.mu.Lock()
			m.settings = copyMap(asMap(d["data"]))
			m.mu.Unlock()
		case d["endpoint"] == "music_service/spop" && d["method"] == "next":
			SpotifyAdvance()
			s.emit("pushState", m.currentState(), "")
		}
	})
	s.on("mockRadio", func(sid string, data any) {
		d := asMap(data)
		m.mu.Lock()
		m.failure = d["failure"] == true
		m.empty = d["empty"] == true
		m.mu.Unlock()
	})
	s.on("getState", func(sid string, _ any) {
		if !offline() {
			s.emit("pushState", m.currentState(), sid)
		}
	})
	control := func(name string) func(string, any) {
		return func(sid string, data any) {
			switch name {
			case "setRandom", "setRepeat":
				// Mock always reports both modes disabled.
			case "next":
				m.advance()
			case "stop":
				m.mu.Lock()
				m.manual = true
				m.mu.Unlock()
				Command("stop", url.Values{})
			case "seek":
				seek, err := strconv.ParseFloat(pyStr(data), 64)
				if err == nil {
					Update(func(st *PlayerState) { st.SeekBase, st.Since = max(0, seek), now() })
				}
			default:
				value := data
				cmd := name
				if name == "mute" || name == "unmute" {
					value, cmd = name, "volume"
				} else if name == "volume" {
					cmd = "volume"
				}
				Command(cmd, url.Values{"volume": {pyStr(value)}})
			}
			s.emit("pushState", m.currentState(), "")
		}
	}
	for _, event := range []string{"play", "pause", "stop", "volume", "mute", "unmute", "setRandom", "setRepeat", "seek", "next"} {
		s.on(event, control(event))
	}
	s.on("mockProviderFailure", func(sid string, data any) {
		m.mu.Lock()
		m.failNext = asMap(data)["next"] == true
		m.mu.Unlock()
	})
	s.on("replaceAndPlay", func(sid string, data any) {
		d := asMap(data)
		item := d
		if inner, ok := d["item"]; ok {
			item = asMap(inner)
		}
		uri, _ := item["uri"].(string)
		m.mu.Lock()
		failNext := m.failNext
		m.failNext = false
		m.mu.Unlock()
		if failNext {
			s.emit("pushToastMessage", map[string]any{"type": "error", "title": "TIDAL", "message": "Session does not have streaming privileges (HTTP 401)",
				"uri": uri, "service": item["service"]}, "")
			return
		}
		track, ok := TrackByURI(uri)
		if item["service"] == "webradio" && contains(MergeConflictAudioURLs(), uri) {
			title, _ := item["title"].(string)
			duration, _ := item["duration"].(float64)
			track, ok = Track{URI: uri, Title: title, Artist: "Merge Conflict", Duration: duration}, true
		}
		if !ok || strings.HasPrefix(uri, "soundcloud") {
			state := m.currentState()
			state["status"] = "stop"
			s.emit("pushState", state, sid)
			return
		}
		if loadSlowly(uri, func() {
			SetTrack(track)
			s.emit("pushState", m.currentState(), "")
		}) {
			Update(func(st *PlayerState) { st.Status, st.Pending = "stop", nil })
			s.emit("pushState", m.currentState(), "")
			return
		}
		SpotifySetSeed(uri)
		queued := copyMap(item)
		queued["type"] = "song"
		m.mu.Lock()
		m.items, m.position, m.manual = []any{queued}, 0, false
		m.mu.Unlock()
		m.publishQueue()
		Update(func(st *PlayerState) { st.Status, st.Pending, st.ReadyAt = "stop", &track, now()+0.2 })
		s.emit("pushState", m.currentState(), "")
	})
	// Local development diagnostics only, never exposed by Fair Play.
	s.on("mockEvent", func(sid string, data any) {
		d := asMap(data)
		value, _ := d["state"].(map[string]any)
		if len(value) == 0 {
			value = m.currentState()
		}
		delay, _ := strconv.ParseFloat(pyStr(d["delay"]), 64)
		delay = min(5, max(0, delay))
		count := 1
		if c, ok := d["count"].(float64); ok {
			count = min(8, max(1, int(c)))
		}
		go func() {
			select {
			case <-m.sio.closed:
				return
			case <-time.After(time.Duration(delay * float64(time.Second))):
			}
			for i := 0; i < count; i++ {
				s.emit("pushState", value, "")
			}
		}()
	})
}

func (m *SocketMock) monitor() {
	previous := ""
	wasOffline := false
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-m.sio.closed:
			return
		case <-ticker.C:
		}
		if offline() {
			if !wasOffline {
				m.sio.disconnectAll()
			}
			wasOffline = true
			continue
		}
		wasOffline = false
		value := m.currentState()
		Lock.Lock()
		pending := State.Pending != nil
		Lock.Unlock()
		m.mu.Lock()
		autoplay, _ := m.settings["autoplay"].(bool)
		manual := m.manual
		m.mu.Unlock()
		seek, _ := toFloat(value["seek"])
		duration, _ := toFloat(value["duration"])
		if value["status"] == "stop" && !pending && !manual && autoplay && value["service"] == "ytmusic" && duration != 0 && seek/1000 >= duration {
			m.advance()
			value = m.currentState()
		}
		m.mu.Lock()
		value["position"] = m.position
		m.mu.Unlock()
		signature := map[string]any{}
		for k, v := range value {
			if k != "seek" {
				signature[k] = v
			}
		}
		data, _ := json.Marshal(signature) // map keys marshal sorted
		if string(data) != previous {
			m.sio.emit("pushState", value, "")
			previous = string(data)
		}
	}
}

// Close stops the monitor and the server.
func (m *SocketMock) Close() error {
	err := m.Server.Close()
	m.monitorWG.Wait()
	return err
}
