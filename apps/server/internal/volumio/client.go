package volumio

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nexdynamic/fair-play/internal/devtrace"
)

var log = slog.Default().With("logger", "fairplay.transport")

// Socket is the Socket.IO client the Client drives. *SocketIO is the real
// one; tests inject a fake (see fakeSocket in client_test.go).
//
// Handlers receive the event's first argument (nil for none). "connect" and
// "disconnect" are fired by the socket itself. Emit with no data sends the
// bare event, as python-socketio's emit(event) did.
type Socket interface {
	On(event string, handler func(data any))
	Connect(url string, transports []string) error
	Emit(event string, data ...any) error
	Disconnect() error
	Connected() bool
}

// Event is one item on the engine's ordered event channel. Kind and Payload
// follow the Python tuples (kind, revision, payload):
//
//	"connection"     Payload false
//	"state"          Payload StateSample
//	"provider_error" Payload Failure
//	"native_queue"   Payload []any (queue items, each map[string]any)
//
// The engine may Offer its own kinds ("spotify", "queue", "radio_arm",
// "presence") with any payload.
type Event struct {
	Kind     string
	Revision int
	Payload  any
	Trace    string // what caused it, for the developer console
}

// StateSample is the payload of a "state" event: the state copy (with
// "_revision" and "_received") and its monotonic receipt time.
type StateSample struct {
	State    State
	Received float64
}

// Attempt correlates a replaceAndPlay with later provider failures.
type Attempt struct {
	ID       string
	URI      string
	Service  string
	Started  float64 // Monotonic seconds
	Revision int
}

// Failure is the payload of a "provider_error" event.
type Failure struct {
	Attempt
	Reason string
}

// Options configures New. Zero values give the production behaviour.
type Options struct {
	// Transports, default ["websocket"]; dev uses ["polling"].
	Transports []string
	// Socket overrides the main Socket.IO connection (tests).
	Socket Socket
	// NewSearchSocket creates the throwaway connection SearchPlugin uses.
	NewSearchSocket func() Socket
	// EventBuffer is the events channel capacity, default 64.
	EventBuffer int
	// Clock returns monotonic seconds, default Monotonic.
	Clock func() float64
	// DialMPD opens MPD's control port for ConsumedEnd, default net.DialTimeout.
	DialMPD func(network, address string, timeout time.Duration) (net.Conn, error)
}

// Client is the Go port of volumio_client.VolumioClient. Socket callbacks
// never block: they update the latest state and offer events to a bounded
// channel, forcing a reconnect (and a fresh snapshot) on overflow.
type Client struct {
	url        string
	transports []string
	socket     Socket
	newSearch  func() Socket
	clock      func() float64
	dial       func(network, address string, timeout time.Duration) (net.Conn, error)

	events chan Event

	mu       sync.Mutex
	changed  chan struct{} // closed and replaced on every notify
	overflow bool

	connected        bool
	state            State
	revision         int
	received         float64
	requested        float64
	cause            string // trace of the last command or request sent
	causeAt          float64
	rtt              float64
	hasRTT           bool
	queueRevision    int
	latestQueue      []any
	playbackSettings map[string]any
	attempt          *Attempt
	failure          *failureMark

	requestMu sync.Mutex
	emitMu    sync.Mutex

	closed    chan struct{}
	closeOnce sync.Once
	kick      chan struct{}
	done      chan struct{}
	started   bool

	// waitFn is Wait, replaceable in tests (Python patched client.wait).
	waitFn func(after int, predicate func(State) bool, timeout time.Duration, attemptID string) (State, error)
}

type failureMark struct{ id, reason string }

// New creates a client for url (the Socket.IO origin, e.g. http://volumio.local).
// The socket's handlers are registered once here, so reconnects never add
// listeners. Call Start to begin the connection loop.
func New(rawURL string, opts Options) *Client {
	c := &Client{
		url:        rawURL,
		transports: opts.Transports,
		socket:     opts.Socket,
		newSearch:  opts.NewSearchSocket,
		clock:      opts.Clock,
		dial:       opts.DialMPD,
		changed:    make(chan struct{}),
		closed:     make(chan struct{}),
		kick:       make(chan struct{}, 1),
		done:       make(chan struct{}),
	}
	if len(c.transports) == 0 {
		c.transports = []string{"websocket"}
	}
	if c.socket == nil {
		c.socket = NewSocketIO(SocketOptions{RequestTimeout: 5 * time.Second})
	}
	if c.newSearch == nil {
		c.newSearch = func() Socket { return NewSocketIO(SocketOptions{RequestTimeout: 4 * time.Second}) }
	}
	if c.clock == nil {
		c.clock = Monotonic
	}
	if c.dial == nil {
		c.dial = net.DialTimeout
	}
	size := opts.EventBuffer
	if size <= 0 {
		size = 64
	}
	c.events = make(chan Event, size)
	c.waitFn = c.Wait
	c.socket.On("connect", func(any) { c.onConnect() })
	c.socket.On("disconnect", func(any) { c.onDisconnect() })
	c.socket.On("pushState", c.onState)
	c.socket.On("pushQueue", c.onQueue)
	c.socket.On("pushUiConfig", c.onUIConfig)
	c.socket.On("pushToastMessage", c.onToast)
	return c
}

// Events is the ordered event stream the playback engine consumes.
func (c *Client) Events() <-chan Event { return c.events }

// notifyLocked wakes every waiter. Caller holds c.mu.
func (c *Client) notifyLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// waitLocked releases c.mu until a notify or the timeout, then re-locks.
func (c *Client) waitLocked(timeout time.Duration) {
	ch := c.changed
	c.mu.Unlock()
	timer := time.NewTimer(timeout)
	select {
	case <-ch:
	case <-timer.C:
	case <-c.closed:
	}
	timer.Stop()
	c.mu.Lock()
}

func (c *Client) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *Client) wake() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Offer queues an event without blocking. If the channel is full the client
// marks itself disconnected and overflowed so the run loop reconnects and
// forces a fresh authoritative snapshot; ordering-sensitive events are never
// dropped silently.
func (c *Client) Offer(e Event) {
	select {
	case c.events <- e:
	default:
		c.mu.Lock()
		c.connected = false
		c.overflow = true
		c.notifyLocked()
		c.mu.Unlock()
		c.wake()
	}
}

// Revision is the count of accepted pushState events.
func (c *Client) Revision() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revision
}

// Received is the monotonic time of the latest accepted state (or connect).
func (c *Client) Received() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.received
}

// Connected reports whether the socket is connected and not overflowed.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// Overflowed reports whether the events channel overflowed since the last connect attempt.
func (c *Client) Overflowed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.overflow
}

// RTT is the diagnostic getState round trip, if one was measured.
func (c *Client) RTT() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Duration(c.rtt * float64(time.Second)), c.hasRTT
}

// CurrentAttempt returns the replaceAndPlay attempt still awaiting
// correlation, if any.
func (c *Client) CurrentAttempt() (Attempt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attempt == nil {
		return Attempt{}, false
	}
	return *c.attempt, true
}

// PendingFailure returns the failure recorded against the current attempt.
func (c *Client) PendingFailure() (attemptID, reason string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure == nil {
		return "", "", false
	}
	return c.failure.id, c.failure.reason, true
}

// PlaybackSettings returns the last accepted YouTube Music playback settings.
func (c *Client) PlaybackSettings() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.playbackSettings == nil {
		return nil
	}
	return deepCopy(c.playbackSettings).(map[string]any)
}

func (c *Client) onConnect() {
	traceReceived("connect", "socket connected", nil, "")
	c.mu.Lock()
	c.connected = true
	c.state = nil
	c.received = c.clock()
	revision := c.revision
	c.notifyLocked()
	c.mu.Unlock()
	c.Offer(Event{Kind: "connection", Revision: revision, Payload: false})
	_ = c.RequestState()
	_ = c.Emit("getQueue", nil)
}

func (c *Client) onDisconnect() {
	devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindError, From: "volumio", To: "engine", Label: "socket disconnected"})
	c.mu.Lock()
	c.connected = false
	revision := c.revision
	c.notifyLocked()
	c.mu.Unlock()
	c.wake()
	c.Offer(Event{Kind: "connection", Revision: revision, Payload: false})
}

func (c *Client) onState(raw any) {
	data, ok := raw.(map[string]any)
	if !ok {
		return
	}
	status, _ := data["status"].(string)
	if status != "play" && status != "pause" && status != "stop" {
		return
	}
	if pyDumpsLen(data) > 64000 {
		return
	}
	for _, k := range []string{"uri", "service", "title"} {
		if v, present := data[k]; present {
			if _, isString := v.(string); !isString {
				return
			}
		}
	}
	for _, k := range []string{"seek", "duration"} {
		value, ok := pyFloat(data[k])
		if !ok || value < 0 || value > 1e12 || math.IsNaN(value) {
			return
		}
	}
	now := c.clock()
	c.mu.Lock()
	if !c.connected || c.overflow {
		c.mu.Unlock()
		return
	}
	timed := c.requested != 0
	if timed {
		c.rtt, c.hasRTT = now-c.requested, true
		c.requested = 0
	}
	before, rtt := c.state, c.rtt
	cause := c.causeLocked(now)
	c.revision++
	c.received, c.state = now, copyState(data)
	revision := c.revision
	c.notifyLocked()
	c.mu.Unlock()
	log.Debug("state_received", "mono", now, "revision", revision, "status", status)
	traceState(before, data, rtt, timed, cause)
	sample := copyState(data)
	sample["_revision"], sample["_received"] = revision, now
	c.Offer(Event{Kind: "state", Revision: revision, Payload: StateSample{State: sample, Received: now}, Trace: cause})
}

// ProviderFailure correlates a provider's failure report (from a toast or the
// systemd journal) with the current replaceAndPlay attempt. It needs the exact
// URI and service, a start no earlier than the attempt, and is ignored once the
// track has been confirmed playing. A match wakes Wait with a
// ProviderPlaybackError and offers a "provider_error" event.
func (c *Client) ProviderFailure(uri, service, reason string, started, received float64) {
	c.mu.Lock()
	a := c.attempt
	if a == nil || reason == "" || a.URI != uri || !sameProvider(a.Service, service) || started < a.Started || received < started {
		c.mu.Unlock()
		return
	}
	// A delayed failure must not terminate a successfully started track.
	if c.state != nil && c.revision > a.Revision {
		status, _ := c.state["status"].(string)
		if pyEq(c.state["uri"], uri) && (status == "play" || status == "pause") {
			c.mu.Unlock()
			return
		}
	}
	c.failure = &failureMark{a.ID, reason}
	c.notifyLocked()
	failure := Failure{Attempt: *a, Reason: reason}
	revision := c.revision
	c.mu.Unlock()
	log.Info("provider_failure", "mono", received, "service", service, "attempt", a.ID)
	c.Offer(Event{Kind: "provider_error", Revision: revision, Payload: failure})
}

func sameProvider(a, b string) bool {
	return a == b || (a == "spotify" && b == "spop") || (a == "spop" && b == "spotify")
}

func (c *Client) onToast(raw any) {
	data, ok := raw.(map[string]any)
	if !ok || data["type"] != "error" {
		return
	}
	// Volumio broadcasts unrelated search/settings errors too. Only a payload
	// with explicit track identity can fail a pending playback attempt.
	uri, ok1 := data["uri"].(string)
	service, ok2 := data["service"].(string)
	if !ok1 || !ok2 {
		return
	}
	title, text := "", ""
	if v, present := data["title"]; present {
		s, ok := v.(string)
		if !ok {
			return
		}
		title = s
	}
	if v, present := data["message"]; present {
		s, ok := v.(string)
		if !ok {
			return
		}
		text = s
	}
	now := c.clock()
	if text == "" {
		text = title
	}
	label := title
	if label == "" {
		label = service
	}
	reason, _ := ProviderMessage(text, label)
	devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindError, From: "volumio", To: "engine", Label: "pushToastMessage " + label, Detail: map[string]any{"service": service, "message": text}})
	c.ProviderFailure(uri, service, reason, now, now)
}

func (c *Client) onQueue(raw any) {
	items, ok := raw.([]any)
	if !ok || len(items) > 2000 || pyDumpsLen(items) > 2_000_000 {
		return
	}
	for _, item := range items {
		if _, ok := item.(map[string]any); !ok {
			return
		}
	}
	c.mu.Lock()
	cause := c.causeLocked(c.clock())
	c.mu.Unlock()
	traceReceived("pushQueue", fmt.Sprintf("pushQueue %d items", len(items)), map[string]any{"items": len(items)}, cause)
	c.mu.Lock()
	c.latestQueue = deepCopy(items).([]any)
	c.queueRevision++
	revision := c.revision
	c.notifyLocked()
	c.mu.Unlock()
	c.Offer(Event{Kind: "native_queue", Revision: revision, Payload: deepCopy(items), Trace: cause})
}

var playbackKeys = []string{"player", "autoplay", "autoplayClearQueue", "addToHistory", "prefetch", "preferOpus"}

func (c *Client) onUIConfig(raw any) {
	data, ok := raw.(map[string]any)
	if !ok {
		return
	}
	allowed := map[string]bool{}
	for _, k := range playbackKeys {
		allowed[k] = true
	}
	settings := map[string]any{}
	sections, _ := data["sections"].([]any)
	for _, s := range sections {
		section, ok := s.(map[string]any)
		if !ok {
			continue
		}
		content, ok := section["content"].([]any)
		if !ok {
			continue
		}
		for _, i := range content {
			item, ok := i.(map[string]any)
			if !ok {
				continue
			}
			if id, ok := item["id"].(string); ok && allowed[id] {
				settings[id] = deepCopy(item["value"])
			}
		}
	}
	// Never retain account, cookie or other unrelated configuration fields.
	if len(settings) != len(playbackKeys) {
		return
	}
	if _, ok := settings["player"].(map[string]any); !ok {
		return
	}
	for _, k := range playbackKeys[1:] {
		if _, ok := settings[k].(bool); !ok {
			return
		}
	}
	c.mu.Lock()
	c.playbackSettings = settings
	c.notifyLocked()
	c.mu.Unlock()
}

// waitFor waits (holding c.mu on return) until cond or timeout; it reports cond.
func (c *Client) waitFor(cond func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		c.waitLocked(remaining)
	}
	return true
}

// NativeQueue asks Volumio for its own queue (getQueue) and waits up to 4s.
func (c *Client) NativeQueue() ([]any, error) {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	c.mu.Lock()
	revision := c.queueRevision
	c.mu.Unlock()
	if err := c.Emit("getQueue", nil); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.waitFor(func() bool { return c.queueRevision > revision || !c.connected }, 4*time.Second) || !c.connected {
		return nil, transportError("Volumio did not return its queue.")
	}
	return deepCopy(c.latestQueue).([]any), nil
}

// YoutubeSettings reads YouTube Music's playback settings (getUiConfig), up to 5s.
func (c *Client) YoutubeSettings() (map[string]any, error) {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	c.mu.Lock()
	c.playbackSettings = nil
	c.mu.Unlock()
	if err := c.Emit("getUiConfig", map[string]any{"page": "music_service/ytmusic"}); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.waitFor(func() bool { return c.playbackSettings != nil || !c.connected }, 5*time.Second) || !c.connected {
		return nil, transportError("YouTube Music playback settings are unavailable.")
	}
	return deepCopy(c.playbackSettings).(map[string]any), nil
}

// SetYoutubeSettings saves settings and confirms them by reading them back.
func (c *Client) SetYoutubeSettings(settings map[string]any) error {
	if err := c.Emit("callMethod", map[string]any{"endpoint": "music_service/ytmusic", "method": "configSavePlayback", "data": settings}); err != nil {
		return err
	}
	got, err := c.YoutubeSettings()
	if err != nil {
		return err
	}
	if !pyEqDeep(normalizeJSON(got), normalizeJSON(settings)) {
		return transportError("YouTube Music did not confirm its autoplay settings.")
	}
	return nil
}

func pyEqDeep(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !pyEqDeep(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !pyEqDeep(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return pyEq(a, b)
}

// Emit sends one Socket.IO event; data nil sends the bare event. It fails
// with a TransportError while disconnected.
func (c *Client) Emit(event string, data any) error {
	c.emitMu.Lock()
	defer c.emitMu.Unlock()
	if !c.Connected() {
		return transportError("Volumio is disconnected.")
	}
	// Noted before sending: the answer can arrive before Emit returns.
	if cause := devtrace.Default.Ambient().Trace; cause != "" {
		c.mu.Lock()
		c.cause, c.causeAt = cause, c.clock()
		c.mu.Unlock()
	}
	var err error
	if data == nil {
		err = c.socket.Emit(event)
	} else {
		err = c.socket.Emit(event, data)
	}
	if err != nil {
		return transportError("Volumio is disconnected.")
	}
	traceSent("engine", event, data)
	return nil
}

// causeLocked is the trace of the command or request Volumio is answering:
// the last one sent in the past 6 seconds, else a new trace for a push of
// its own.
func (c *Client) causeLocked(now float64) string {
	if c.cause != "" && now-c.causeAt < 6 {
		return c.cause
	}
	return devtrace.NewTrace()
}

// RequestState emits getState. pushState has no request id, so the RTT it
// records is diagnostic only.
func (c *Client) RequestState() error {
	now := c.clock()
	c.mu.Lock()
	c.requested = now
	c.mu.Unlock()
	return c.Emit("getState", nil)
}

func (c *Client) stampedLocked() State {
	out := copyState(c.state)
	out["_revision"], out["_received"] = c.revision, c.received
	return out
}

// Snapshot returns the latest state, failing closed while disconnected or
// when it is more than 30s old.
func (c *Client) Snapshot() (State, error) {
	now := c.clock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connected || c.state == nil || now-c.received > 30 {
		return nil, transportError("Volumio state is unavailable or stale.")
	}
	return c.stampedLocked(), nil
}

// Wait blocks until a state newer than revision after satisfies predicate.
// predicate runs under the client's lock and must not call the client.
// With a non-empty attemptID a correlated provider failure ends the wait
// with a *ProviderPlaybackError.
func (c *Client) Wait(after int, predicate func(State) bool, timeout time.Duration, attemptID string) (State, error) {
	deadline := time.Now().Add(timeout)
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.isClosed() {
		if !c.connected {
			return nil, transportError("Volumio disconnected before confirmation.")
		}
		if c.revision > after && c.state != nil && predicate(c.state) {
			return c.stampedLocked(), nil
		}
		if attemptID != "" && c.failure != nil && c.failure.id == attemptID {
			return nil, providerError(c.failure.reason)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, transportError("Volumio did not confirm the command.")
		}
		c.waitLocked(remaining)
	}
	return nil, transportError("Volumio client stopped.")
}

// Fresh requests and returns a newly pushed state (3s).
func (c *Client) Fresh() (State, error) {
	revision := c.Revision()
	if err := c.RequestState(); err != nil {
		return nil, err
	}
	return c.waitFn(revision, func(State) bool { return true }, 3*time.Second, "")
}

// ConsumedEnd reads MPD's consumed-queue proof on port 6600; a manual stop
// leaves its song queued. No MPD playback commands are sent, and unavailable
// proof fails closed (false).
func (c *Client) ConsumedEnd() bool {
	parsed, err := url.Parse(c.url)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return false
	}
	conn, err := c.dial("tcp", net.JoinHostPort(host, "6600"), time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	readLine := func(limit int) (string, bool) {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		var b strings.Builder
		for b.Len() < limit {
			ch, err := reader.ReadByte()
			if err != nil {
				return b.String(), b.Len() > 0
			}
			b.WriteByte(ch)
			if ch == '\n' {
				break
			}
		}
		return b.String(), true
	}
	greeting, _ := readLine(256)
	if !strings.HasPrefix(greeting, "OK MPD ") {
		return false
	}
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte("status\n")); err != nil {
		return false
	}
	status := map[string]string{}
	size := 0
	for size < 16384 {
		line, _ := readLine(2048)
		size += len(line)
		if line == "OK\n" {
			_, hasError := status["error"]
			_, hasSong := status["song"]
			_, hasSongID := status["songid"]
			return status["state"] == "stop" && status["consume"] == "1" && status["playlistlength"] == "0" &&
				!hasError && !hasSong && !hasSongID
		}
		if line == "" || !strings.Contains(line, ": ") {
			return false
		}
		for i := 0; i < len(line); i++ {
			if line[i] > 0x7f {
				return false
			}
		}
		key, value, _ := strings.Cut(strings.TrimRight(line, "\r\n"), ": ")
		status[key] = value
	}
	return false
}

// SearchPlugin runs a music_service search on a separate socket per call:
// browse replies carry no request id, so concurrent users must not share one.
// SearchPlugin searches one music service on its own connection. It gives up,
// closing the connection, when ctx ends: a search nobody waits for stops.
func (c *Client) SearchPlugin(ctx context.Context, plugin, term string) (map[string]any, error) {
	socket := c.newSearch()
	results := make(chan any, 16)
	socket.On("pushBrowseLibrary", func(data any) {
		select {
		case results <- data:
		default:
		}
	})
	defer func() {
		if socket.Connected() {
			_ = socket.Disconnect()
		}
	}()
	noAnswer := transportError("The music source did not answer.")
	if err := socket.Connect(c.url, c.transports); err != nil {
		return nil, noAnswer
	}
	if err := socket.Emit("search", map[string]any{"value": term, "plugin_name": plugin, "plugin_type": "music_service", "uri": plugin}); err != nil {
		return nil, noAnswer
	}
	start := time.Now()
	traceSearchSent(ctx, plugin, term)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case result := <-results:
		value, ok := result.(map[string]any)
		if !ok {
			traceSearch(ctx, plugin, term, start, 0, noAnswer)
			return nil, transportError("The music source returned an invalid search response.")
		}
		traceSearch(ctx, plugin, term, start, countItems(value), nil)
		return value, nil
	case <-ctx.Done():
		traceSearch(ctx, plugin, term, start, 0, ctx.Err())
		return nil, ctx.Err()
	case <-timer.C:
		traceSearch(ctx, plugin, term, start, 0, noAnswer)
		return nil, noAnswer
	}
}

// SeekTo seeks a confirmed playing request (position in seconds, as
// Volumio's socket expects) and returns the authoritative state once the
// position is within 3s of it.
func (c *Client) SeekTo(position float64, matches func(State) bool) (State, error) {
	before, err := c.Fresh()
	if err != nil {
		return nil, err
	}
	if before["status"] != "play" || truthy(before["volatile"]) || !matches(before) {
		return nil, transportError("Playback changed before the stream could resume.")
	}
	revision := c.Revision()
	if err := c.Emit("seek", int(position)); err != nil {
		return nil, err
	}
	if err := c.RequestState(); err != nil {
		return nil, err
	}
	return c.waitFn(revision, func(s State) bool {
		seek, ok := pyFloat(s["seek"])
		return ok && s["status"] == "play" && !truthy(s["volatile"]) && matches(s) && math.Abs(seek/1000-position) <= 3
	}, 6*time.Second, "")
}

// Success is the response Command returns, matching Volumio's REST reply.
var Success = map[string]any{"response": "success"}

// Command sends a playback command and waits until pushState confirms it.
// Supported: random/repeat (params["value"] "true"/true), volume
// (params["volume"] number or "mute"/"unmute"), next, play, pause, stop.
// random/repeat emit only when the state differs. A non-numeric volume returns
// a plain (non-transport) error, as Python's int() raised ValueError.
func (c *Client) Command(command string, params map[string]any) (map[string]any, error) {
	before, err := c.Snapshot()
	if err != nil {
		return nil, err
	}
	uri := before["uri"]
	revision := c.Revision()
	var predicate func(State) bool
	switch command {
	case "random", "repeat":
		key := command
		v := params["value"]
		value := v == "true" || isBool(v, true)
		if isBool(before[key], value) && (key != "repeat" || !truthy(before["repeatSingle"])) {
			return map[string]any{"response": "success"}, nil
		}
		// A volatile service (a Spotify Connect session Volumio still holds,
		// even stopped) reports no mode and ignores the change, so waiting
		// for it would block a start forever. Nothing reported is nothing to
		// switch off; the next play clears the volatile state.
		if before[key] == nil && !value && (key != "repeat" || before["repeatSingle"] == nil) {
			return map[string]any{"response": "success"}, nil
		}
		event, payload := "setRandom", map[string]any{"value": value}
		if key == "repeat" {
			event = "setRepeat"
			payload["repeatSingle"] = false
		}
		if err := c.Emit(event, payload); err != nil {
			return nil, err
		}
		predicate = func(s State) bool {
			return isBool(s[key], value) && (key != "repeat" || !truthy(s["repeatSingle"]))
		}
	case "volume":
		value := params["volume"]
		if value == "mute" || value == "unmute" {
			name := value.(string)
			if err := c.Emit(name, nil); err != nil {
				return nil, err
			}
			predicate = func(s State) bool { return truthy(s["mute"]) == (name == "mute") }
		} else {
			level, err := pyInt(value)
			if err != nil {
				return nil, err
			}
			if err := c.Emit("volume", level); err != nil {
				return nil, err
			}
			predicate = func(s State) bool { return pyEq(s["volume"], level) }
		}
	case "next":
		if err := c.Emit("next", nil); err != nil {
			return nil, err
		}
		predicate = func(s State) bool { return !pyEq(s["uri"], uri) || s["status"] == "stop" }
	case "play", "pause", "stop":
		if err := c.Emit(command, nil); err != nil {
			return nil, err
		}
		predicate = func(s State) bool {
			return s["status"] == command && (command == "stop" || pyEq(s["uri"], uri))
		}
	default:
		return nil, transportError("Unsupported Socket.IO command.")
	}
	if !predicate(before) {
		if err := c.RequestState(); err != nil {
			return nil, err
		}
		if _, err := c.waitFn(revision, predicate, 6*time.Second, ""); err != nil {
			return nil, err
		}
	}
	return map[string]any{"response": "success"}, nil
}

func newAttemptID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Play sends item with replaceAndPlay and returns without waiting for it to
// start: pushState confirms it, and a correlated provider failure arrives as a
// "provider_error" event. A later attempt replaces this one.
func (c *Client) Play(item map[string]any) error {
	_, err := c.sendReplace(item)
	return err
}

func (c *Client) sendReplace(item map[string]any) (*Attempt, error) {
	revision := c.Revision()
	log.Info("replace_emit", "mono", c.clock(), "revision", revision)
	uri, _ := item["uri"].(string)
	service, _ := item["service"].(string)
	attempt := &Attempt{ID: newAttemptID(), URI: uri, Service: service, Started: c.clock(), Revision: revision}
	c.mu.Lock()
	c.attempt = attempt
	c.failure = nil
	c.mu.Unlock()
	return attempt, c.Emit("replaceAndPlay", map[string]any{"item": item, "list": []any{item}})
}

// Replace starts item with replaceAndPlay and waits (12s) for a matching
// play state. A correlated provider failure returns *ProviderPlaybackError
// and clears the attempt; a plain timeout keeps the attempt so late provider
// failures still correlate until the engine's startup deadline.
func (c *Client) Replace(item map[string]any, matches func(State) bool) error {
	before, err := c.Snapshot()
	if err != nil {
		return err
	}
	sameURI := pyEq(before["uri"], item["uri"])
	attempt, err := c.sendReplace(item)
	if err != nil {
		return err
	}
	_, err = c.waitFn(attempt.Revision, func(s State) bool {
		if s["status"] != "play" || !matches(s) {
			return false
		}
		if !sameURI {
			return true
		}
		seek, ok := pyFloat(s["seek"])
		return ok && seek <= 5000
	}, 12*time.Second, attempt.ID)
	var provider *ProviderPlaybackError
	switch {
	case err == nil:
		log.Info("play_confirmed", "mono", c.clock(), "revision", c.Revision())
	case asProvider(err, &provider):
	default:
		// Keep correlation until the controller's startup deadline. Some
		// providers fail after the command-confirmation timeout.
		return err
	}
	c.mu.Lock()
	c.attempt = nil
	c.failure = nil
	c.mu.Unlock()
	return err
}

func asProvider(err error, target **ProviderPlaybackError) bool {
	p, ok := err.(*ProviderPlaybackError)
	if ok {
		*target = p
	}
	return ok
}

// Start runs the connection loop in the background: connect, refresh state
// every ~15s while idle, reconnect with jittered exponential backoff (1s to 30s).
func (c *Client) Start() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()
	go c.run()
}

func (c *Client) closedWait(d time.Duration, wakeEarly bool) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	var kick chan struct{}
	if wakeEarly {
		kick = c.kick
	}
	select {
	case <-c.closed:
		return true
	case <-timer.C:
	case <-kick:
	}
	return false
}

func (c *Client) run() {
	defer close(c.done)
	delay := 1.0
	for !c.isClosed() {
		c.mu.Lock()
		c.overflow = false
		c.mu.Unlock()
		select { // drain a stale wake-up
		case <-c.kick:
		default:
		}
		err := c.socket.Connect(c.url, c.transports)
		if err == nil {
			delay = 1
			for c.Connected() && !c.Overflowed() && !c.closedWait(5*time.Second, true) {
				if c.clock()-c.Received() > 15 {
					// Low-rate health/clock refresh, not completion polling.
					trace := devtrace.NewTrace()
					devtrace.Default.Emit(devtrace.Event{Kind: devtrace.KindVolumio, From: "engine", To: "engine", Trace: trace, Label: "Health check, no state for 15s"})
					leave := devtrace.Default.Enter(devtrace.Origin{Trace: trace})
					_, err = c.Fresh()
					leave()
					if err != nil {
						break
					}
				}
			}
		}
		if err != nil {
			log.Warn("connection_failed", "kind", errorKind(err))
		}
		_ = c.socket.Disconnect()
		jitter := delay * (0.75 + 0.25*randFloat())
		c.closedWait(time.Duration(jitter*float64(time.Second)), false)
		delay = math.Min(30, delay*2)
	}
}

func errorKind(err error) string {
	switch err.(type) {
	case *TransportError:
		return "TransportError"
	case *ProviderPlaybackError:
		return "ProviderPlaybackError"
	}
	return "ConnectionError"
}

func randFloat() float64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	n := uint64(0)
	for _, x := range b {
		n = n<<8 | uint64(x)
	}
	return float64(n>>11) / (1 << 53)
}

// Close stops the loop, disconnects, wakes all waiters and waits up to 6s
// for the loop to exit.
func (c *Client) Close() {
	c.closeOnce.Do(func() { close(c.closed) })
	if err := c.socket.Disconnect(); err != nil {
		log.Warn("disconnect_failed")
	}
	c.mu.Lock()
	c.notifyLocked()
	started := c.started
	c.mu.Unlock()
	if started {
		select {
		case <-c.done:
		case <-time.After(6 * time.Second):
		}
	}
}
