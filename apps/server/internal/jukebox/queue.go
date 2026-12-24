package jukebox

import (
	"encoding/json"
	"html"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/pocketbase/dbx"
)

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// Clean strips markup and entities and limits length (Python clean()).
func Clean(value any, limit int) string {
	if limit <= 0 {
		limit = 300
	}
	text := html.UnescapeString(tagPattern.ReplaceAllString(AnyStr(value), ""))
	if runes := []rune(text); len(runes) > limit {
		text = string(runes[:limit])
	}
	return strings.TrimSpace(text)
}

// ServiceKey folds Volumio's Spotify plugin key into Fair Play's.
func ServiceKey(service string) string {
	if service == "spop" {
		return "spotify"
	}
	return service
}

// Request is one queued request as the scheduler and the browser see it.
type Request struct {
	ID       int64  `json:"id"`
	Person   string `json:"person"`
	Name     string `json:"name"`
	Track    M      `json:"track"`
	Slot     float64
	Played   int
	Error    string
	Position float64
}

type requestRow struct {
	Number   float64 `db:"number"`
	Person   string  `db:"person"`
	Name     string  `db:"name"`
	Track    string  `db:"track"`
	Error    string  `db:"error"`
	Position float64 `db:"position"`
	Played   float64 `db:"played"`
}

func (r requestRow) request() Request {
	var track M
	_ = json.Unmarshal([]byte(r.Track), &track)
	slot := r.Position
	if slot == 0 {
		slot = r.Number
	}
	return Request{ID: int64(r.Number), Person: r.Person, Name: r.Name, Track: track, Slot: slot, Played: int(r.Played), Error: r.Error, Position: r.Position}
}

// Schedule interleaves requests fairly: FIFO per person; first-timers first,
// then least recently served. It simulates turns to produce the whole queue
// without recording a play (the engine records a turn when a track starts).
func Schedule(requests []Request, turns map[string]int) []Request {
	return ScheduleTurns(requests, TurnState{Last: turns, Size: 1})
}

// TurnState is where a session's turns stand.
type TurnState struct {
	// Last is each person's latest turn number; higher is more recent.
	Last map[string]int
	// Person had the latest turn, and Streak tracks of it so far.
	Person string
	Streak int
	// Size is how many tracks a turn may play (queue.turnSize); 1 or less is one.
	Size int
}

// ScheduleTurns is Schedule with turns of up to Size tracks: whoever is
// mid-turn plays on until their turn is full or their requests run out, then
// the least recently served goes next. Every guarantee of Schedule holds with
// turns in place of tracks: FIFO per person, first-timers first, and nobody
// waits more than one turn of each other person. Size 1 is Schedule exactly.
func ScheduleTurns(requests []Request, state TurnState) []Request {
	turns := state.Last
	size := max(state.Size, 1)
	sorted := append([]Request(nil), requests...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Slot != sorted[j].Slot {
			return sorted[i].Slot < sorted[j].Slot
		}
		return sorted[i].ID < sorted[j].ID
	})
	var order []string
	buckets := map[string][]Request{}
	for _, r := range sorted {
		if _, ok := buckets[r.Person]; !ok {
			order = append(order, r.Person)
		}
		buckets[r.Person] = append(buckets[r.Person], r)
	}
	last := map[string]int{}
	sequence := 0
	for p, n := range turns {
		last[p] = n
		if n > sequence {
			sequence = n
		}
	}
	lastOf := func(p string) int {
		if n, ok := last[p]; ok {
			return n
		}
		return -1
	}
	var result []Request
	running, streak := state.Person, state.Streak
	for len(order) > 0 {
		best := -1
		if size > 1 && streak < size && len(buckets[running]) > 0 {
			for i, p := range order {
				if p == running {
					best = i
				}
			}
		}
		if best < 0 {
			best = 0
			for i := 1; i < len(order); i++ {
				a, b := order[i], order[best]
				if lastOf(a) < lastOf(b) || (lastOf(a) == lastOf(b) && buckets[a][0].Slot < buckets[b][0].Slot) {
					best = i
				}
			}
		}
		person := order[best]
		if person == running {
			streak++
		} else {
			running, streak = person, 1
		}
		result = append(result, buckets[person][0])
		buckets[person] = buckets[person][1:]
		sequence++
		last[person] = sequence
		if len(buckets[person]) == 0 {
			order = append(order[:best], order[best+1:]...)
		}
	}
	return result
}

func (s *Server) requests(where string, params dbx.Params, order string) ([]Request, error) {
	var rows []requestRow
	err := s.db().NewQuery(`SELECT r.number, r.person, COALESCE(p.name, '') AS name, r.track, r.error, r.position, r.played
		FROM requests r LEFT JOIN people p ON p.id = r.person WHERE ` + where + ` ORDER BY ` + order).Bind(params).All(&rows)
	out := make([]Request, len(rows))
	for i, row := range rows {
		out[i] = row.request()
	}
	return out, err
}

func (s *Server) turns(session string) (TurnState, error) {
	var rows []struct {
		Person   string  `db:"person"`
		Sequence float64 `db:"sequence"`
		Streak   float64 `db:"streak"`
	}
	err := s.App.RecordQuery("turns").Select("person", "sequence", "streak").Where(dbx.HashExp{"session": session}).All(&rows)
	turns := TurnState{Last: map[string]int{}, Size: s.Settings.Int(settings.QueueTurnSize)}
	top := -1
	for _, r := range rows {
		turns.Last[r.Person] = int(r.Sequence)
		if int(r.Sequence) > top {
			top, turns.Person, turns.Streak = int(r.Sequence), r.Person, max(int(r.Streak), 1)
		}
	}
	return turns, err
}

// waiting is today's unplayed requests in fair order.
func (s *Server) waiting() ([]Request, error) {
	session := s.QueueSession()
	requests, err := s.requests(`r.session = {:session} AND r.played = 0`, dbx.Params{"session": session},
		`CASE WHEN r.position = 0 THEN r.number ELSE r.position END, r.number`)
	if err != nil {
		return nil, err
	}
	turns, err := s.turns(session)
	if err != nil {
		return nil, err
	}
	return ScheduleTurns(requests, turns), nil
}

func entryJSON(r Request, s *Server) M {
	return M{"id": r.ID, "person": r.Person, "name": r.Name, "track": s.WithArt(r.Track)}
}

// GetQueue is the whole shared state the browser shows: queue, failed requests,
// playback, music accounts and who's who.
func (s *Server) GetQueue() (M, error) {
	session := s.QueueSession()
	waiting, err := s.waiting()
	if err != nil {
		return nil, err
	}
	failed, err := s.requests(`r.session = {:session} AND r.played = -1`, dbx.Params{"session": session}, `r.number DESC LIMIT 10`)
	if err != nil {
		return nil, err
	}
	playback := s.Engine.Snapshot()
	shown := []string{}
	for _, r := range waiting {
		shown = append(shown, r.Person)
	}
	for _, r := range failed {
		shown = append(shown, r.Person)
	}
	if current := Obj(playback, "current"); current != nil {
		shown = append(shown, Str(current, "person"))
		playback["current"] = With(current, "track", s.WithArt(Obj(current, "track")))
	}
	people, err := s.Who(shown)
	if err != nil {
		return nil, err
	}
	vibe := s.effectiveVibe(playback)
	delete(playback, "vibe")
	delete(playback, "heldVibe")
	if vibe != nil {
		playback["vibe"] = M{"name": vibe["name"]} // What it has played stays private.
	}
	radio := Clone(Obj(playback, "autoplay"))
	delete(playback, "autoplay")
	for _, private := range []string{"baseline", "original", "changed", "sampled", "deadline", "seek", "duration"} {
		delete(radio, private)
	}
	var autoplay any
	if len(radio) > 0 {
		autoplay = radio
	}
	capabilities := M{}
	if s.Radio != nil {
		capabilities = Clone(s.Radio.Capabilities())
	}
	if capabilities == nil {
		capabilities = M{}
	}
	native := M{"supported": true, "conditional": true, "kind": "spotify-native"}
	capabilities["spop"], capabilities["spotify"] = native, native
	accounts, err := s.MusicAccounts()
	if err != nil {
		return nil, err
	}
	enabled, rows, links, err := s.queueVersionContext(waiting)
	if err != nil {
		return nil, err
	}
	queue := make([]any, len(waiting))
	for i, r := range waiting {
		entry := entryJSON(r, s)
		// A request that cannot play now names the account it waits for.
		if _, ok := s.requestVersion(r, enabled, rows, links); !ok {
			entry["waitingFor"] = ServiceKey(Str(r.Track, "service"))
		}
		queue[i] = entry
	}
	failedJSON := make([]any, len(failed))
	for i, r := range failed {
		failedJSON[i] = With(entryJSON(r, s), "error", r.Error)
	}
	return M{
		"autoplay": autoplay, "radioCapabilities": capabilities, "session": session,
		"playbackEnabled": Bool(playback, "enabled"), "sources": s.EnabledSources(accounts), "catalogue": s.CatalogueSources(), "accounts": accounts,
		"missingSources": s.lostSources(),
		"people":         people, "googleSignIn": s.Cfg.Google.Enabled(),
		"longRecordingSeconds": s.mergeLongSeconds, "playback": playback, "failed": failedJSON, "queue": queue,
	}, nil
}

func (s *Server) queueVersionContext(waiting []Request) (map[string]bool, map[string]accountRow, map[string]map[string]M, error) {
	if len(waiting) == 0 {
		return nil, nil, nil, nil
	}
	keys := make([]string, 0, len(waiting))
	seen := make(map[string]bool, len(waiting))
	for _, request := range waiting {
		key := trackLibraryKey(request.Track)
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return s.versionContext(keys...)
}

// PlayableQueue is the queue without requests whose source is switched off.
func (s *Server) PlayableQueue() ([]Request, error) {
	return s.playableQueue(false)
}

// Dispatch keeps the version found during filtering so it only resolves
// accounts and linked tracks once per selection.
func (s *Server) playableQueue(resolve bool) ([]Request, error) {
	waiting, err := s.waiting()
	if err != nil || len(waiting) == 0 {
		return waiting, err
	}
	enabled, rows, links, err := s.queueVersionContext(waiting)
	if err != nil {
		return nil, err
	}
	var out []Request
	for _, r := range waiting {
		if version, ok := s.requestVersion(r, enabled, rows, links); ok {
			if resolve {
				r.Track = version
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// MusicAccounts lists personal accounts with whether each is on (accountOn).
//
// A personal account is usable only while it is on.
// A switch by hand lasts the day, so an account is never left in use over a
// weekend because nobody switched it off; its owner may schedule it instead.
func (s *Server) MusicAccounts() ([]any, error) {
	personal := s.personalSources()
	if len(personal) == 0 {
		return []any{}, nil
	}
	session := s.SessionKey()
	queueSession := s.QueueSession()
	rows, err := s.accountRows()
	if err != nil {
		return nil, err
	}
	enabled := map[string]bool{}
	owners := []string{}
	for source, row := range rows {
		enabled[source] = s.accountOn(row)
		owners = append(owners, row.Owner)
	}
	who, err := s.Who(owners)
	if err != nil {
		return nil, err
	}
	var tracks []struct {
		Track string `db:"track"`
	}
	if err := s.db().NewQuery(`SELECT track FROM requests WHERE session = {:session} AND played = 0`).
		Bind(dbx.Params{"session": queueSession}).All(&tracks); err != nil {
		return nil, err
	}
	waiting := map[string]int{}
	for _, row := range tracks {
		var track M
		_ = json.Unmarshal([]byte(row.Track), &track)
		waiting[ServiceKey(Str(track, "service"))]++
	}
	sources := personal
	sort.Slice(sources, func(i, j int) bool {
		return strings.ToLower(Services[sources[i]]) < strings.ToLower(Services[sources[j]])
	})
	out := make([]any, len(sources))
	for i, source := range sources {
		owner, name := rows[source].Owner, ""
		if person, ok := who[owner].(M); ok {
			name = Str(person, "name")
		}
		row := rows[source]
		// Who switched it today, for announcing the change; a schedule has no name.
		changedBy := ""
		if row.Session == session {
			changedBy = row.ChangedBy
		}
		out[i] = M{"source": source, "ownerId": owner, "owner": name, "enabled": enabled[source], "waiting": waiting[source],
			"changedBy": changedBy, "schedule": row.Schedule, "offAt": row.OffAt, "whileOff": waitingPolicy(row), "ownerOnly": row.OwnerOnly}
	}
	return out, nil
}

// SetMusicAccount switches a personal account on or off for today.
func (s *Server) SetMusicAccount(source string, enabled any, person, name string) error {
	on, isBool := enabled.(bool)
	if s.Cfg.ReadOnly || !s.personalSource(source) || !isBool {
		return userErr("Choose a music account to switch on or off.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.accountRows()
	if err != nil {
		return err
	}
	row := rows[source]
	if on && row.Owner == "" {
		return userErr("%s needs an owner before it can be switched on.", Services[source])
	}
	if row.OwnerOnly && row.Owner != "" && row.Owner != person {
		return userErr("Only %s's owner can switch it on or off.", Services[source])
	}
	_, err = s.db().NewQuery(`INSERT INTO source_access (source, session, enabled, changedBy, changedAt)
		VALUES ({:source}, {:session}, {:enabled}, {:person}, {:at})
		ON CONFLICT(source) DO UPDATE SET session = excluded.session, enabled = excluded.enabled,
		changedBy = excluded.changedBy, changedAt = excluded.changedAt`).
		Bind(dbx.Params{"source": source, "session": s.SessionKey(), "enabled": on, "person": name, "at": s.Wall()}).Execute()
	return err
}

// EnabledSources are the sources usable now: switched on by an
// administrator, on the player (or not known to be missing), personal
// accounts switched on, and the custom catalogue when it is on.
func (s *Server) EnabledSources(accounts []any) []string {
	if accounts == nil {
		accounts, _ = s.MusicAccounts()
	}
	off := map[string]bool{}
	for _, a := range accounts {
		if account, ok := a.(M); ok && !Bool(account, "enabled") {
			off[Str(account, "source")] = true
		}
	}
	out := []string{}
	for _, svc := range StreamServices {
		if s.streamUsable(svc.ID) && !off[svc.ID] {
			out = append(out, svc.ID)
		}
	}
	if c := s.catalogue(); c != nil && c.usable() && !s.Cfg.DisabledServices[c.config().Service] {
		out = append(out, c.config().Service)
	}
	sort.Strings(out)
	return out
}

// CatalogueSources are the sources that can be searched, browsed and
// matched now: the same as EnabledSources except that personal accounts
// count even while switched off. Switching an account off stops it playing;
// looking things up through it doesn't touch the owner's own listening.
func (s *Server) CatalogueSources() []string {
	out := []string{}
	for _, svc := range StreamServices {
		if s.streamUsable(svc.ID) {
			out = append(out, svc.ID)
		}
	}
	if c := s.catalogue(); c != nil && c.usable() && !s.Cfg.DisabledServices[c.config().Service] {
		out = append(out, c.config().Service)
	}
	sort.Strings(out)
	return out
}

// ServiceSearchable reports a known service that can be searched and
// browsed now, whether or not it can play (see CatalogueSources).
func (s *Server) ServiceSearchable(service string) bool {
	if _, ok := Services[service]; !ok && !s.isCatalogue(service) {
		return false
	}
	return slices.Contains(s.CatalogueSources(), ServiceKey(service))
}

// ServiceEnabled reports a known service whose source can play now.
func (s *Server) ServiceEnabled(service string) bool {
	if _, ok := Services[service]; !ok && !s.isCatalogue(service) {
		return false
	}
	for _, source := range s.EnabledSources(nil) {
		if source == ServiceKey(service) {
			return true
		}
	}
	return false
}

var trackPrefixes = map[string]string{"tidal": "tidal://song/", "soundcloud": "soundcloud/", "ytmusic": "ytmusic/", "spotify": "spotify:", "spop": "spotify:"}

// RequestTrack checks one requested track and returns the copy that gets stored.
func (s *Server) RequestTrack(raw any) (M, error) {
	track, ok := raw.(M)
	if !ok {
		return nil, userErr("Choose a track from search.")
	}
	service, _ := track["service"].(string)
	if s.isCatalogue(service) {
		if !s.ServiceEnabled(service) {
			return nil, userErr("%s is switched off for now.", s.ServiceName(service))
		}
		return s.Merge.Resolve(Str(track, "uri"))
	}
	uri, isString := track["uri"].(string)
	prefix, known := trackPrefixes[service]
	if !known || !isString || !strings.HasPrefix(uri, prefix) || len(uri) > 12000 {
		return nil, userErr("Choose a track from search.")
	}
	// A track from the library can play from any source it has been matched on.
	library := track["library"] == true && s.inLibrary(likeIdentityKey(uri, service))
	if !s.ServiceEnabled(service) && !(library && s.libraryPlayable(likeIdentityKey(uri, service), service)) {
		return nil, userErr("%s is switched off for now. Choose a track from another source.", s.ServiceName(service))
	}
	title := Clean(track["title"], 300)
	if title == "" {
		return nil, userErr("This track has no title.")
	}
	duration := math.Trunc(ToFloat(track["duration"]))
	safe := M{
		"artist": Clean(track["artist"], 300), "album": Clean(track["album"], 300),
		"uri": uri, "service": service, "source": Services[service], "title": title,
		"duration": math.Max(0, math.Min(86400, duration)),
	}
	if artwork := s.ArtSource(track["albumart"]); artwork != "" {
		safe["albumart"] = artwork
	}
	if genres := trackGenres(track["genre"], track["genres"]); len(genres) > 0 {
		safe["genres"] = genres
	}
	if track["explicit"] == true {
		safe["explicit"] = true
	}
	if err := s.checkExplicit(safe); err != nil {
		return nil, err
	}
	if library {
		safe["library"] = true
	}
	return safe, nil
}

// ReorderRequests puts one person's waiting requests in the order of ids.
//
// Only the person's own waiting requests move, and only among the places they
// already hold: the sorted slots are handed out in the new order. So everyone
// else's position, first-timer priority and the interleaving between people
// are exactly as before.
func (s *Server) ReorderRequests(tx dbx.Builder, person string, raw any) error {
	ids, ok := intList(raw)
	if !ok || len(ids) == 0 {
		return userErr("Choose your waiting requests to reorder.")
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			return userErr("Choose your waiting requests to reorder.")
		}
		seen[id] = true
	}
	var rows []struct {
		Number   float64 `db:"number"`
		Position float64 `db:"position"`
	}
	if err := tx.Select("number", "position").From("requests").
		Where(dbx.HashExp{"person": person, "session": s.QueueSession(), "played": 0}).All(&rows); err != nil {
		return err
	}
	mine := map[int64]float64{}
	slots := make([]float64, 0, len(rows))
	for _, r := range rows {
		slot := r.Position
		if slot == 0 {
			slot = r.Number
		}
		mine[int64(r.Number)] = slot
		slots = append(slots, slot)
	}
	if len(mine) != len(ids) {
		return userErr("Your requests changed while you were moving them. Try again.")
	}
	for _, id := range ids {
		if _, ok := mine[id]; !ok {
			return userErr("Your requests changed while you were moving them. Try again.")
		}
	}
	sort.Float64s(slots)
	for i, id := range ids {
		if _, err := tx.Update("requests", dbx.Params{"position": slots[i]}, dbx.HashExp{"number": id, "person": person}).Execute(); err != nil {
			return err
		}
	}
	return nil
}

// intList accepts a JSON array of integers (not booleans, not fractions).
func intList(raw any) ([]int64, bool) {
	list, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]int64, len(list))
	for i, v := range list {
		f, isNum := v.(float64)
		if !isNum || f != math.Trunc(f) {
			return nil, false
		}
		out[i] = int64(f)
	}
	return out, true
}

// PublishQueue sends the queue to every browser following the live stream.
func (s *Server) PublishQueue() {
	s.queuePublishMu.Lock()
	defer s.queuePublishMu.Unlock()
	snapshot, err := s.GetQueue()
	if err != nil {
		s.App.Logger().Error("publish queue", "error", err)
		return
	}
	playback := Obj(snapshot, "playback")
	if current := Obj(playback, "current"); current != nil {
		trimmed := M{}
		for _, k := range []string{"id", "person", "name", "track", "observed", "vibe", "waitingFor"} {
			if v, ok := current[k]; ok {
				trimmed[k] = v
			}
		}
		snapshot["playback"] = With(playback, "current", trimmed)
	}
	s.Events.Update(M{"queue": snapshot})
}
