package jukebox

// Track Record's detectors: each looks for one story in the ledger and says
// how striking it is. A detector returns nil when there isn't enough to tell
// its story honestly; thresholds are kept low enough that a busy day can
// still fill a short story. Scores are rough 0..1 judgements: a lopsided
// result, a long streak or a rare coincidence scores high, a close or
// ordinary one low. Listed in story order.

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
)

var detectors = []detector{
	{"cover", "office", func(s *Server, l *ledger) *RecordCard { return s.coverCard(l) }, true},
	{"airtime", "office", airtimeCard, true},
	{"opener", "office", openerCard, false},

	{"top-artist", "music", topArtistCard, false},
	{"top-track", "music", topTrackCard, false},
	{"top-albums", "music", topAlbumsCard, false},
	{"genres", "music", genresCard, false},
	{"one-and-done", "music", oneAndDoneCard, false},
	{"discoveries", "music", discoveriesCard, false},

	{"peak-hour", "clock", peakHourCard, false},
	{"genre-clock", "clock", genreClockCard, false},
	{"weekdays", "clock", weekdaysCard, false},
	{"busiest-day", "clock", busiestDayCard, false},
	{"loudest", "clock", loudestCard, false},
	{"longest-run", "clock", longestRunCard, false},
	{"empty-room", "clock", emptyRoomCard, false},

	{"finished", "speakers", finishedCard, false},
	{"most-skipped", "speakers", mostSkippedCard, false},
	{"vibes", "speakers", vibesCard, false},
	{"origins", "speakers", originsCard, false},
	{"takeovers", "speakers", takeoversCard, false},
	{"on-repeat", "speakers", onRepeatCard, false},
	{"comeback", "speakers", comebackCard, false},
	{"most-liked", "speakers", mostLikedCard, false},
	{"sources", "speakers", sourcesCard, false},
	{"library", "speakers", libraryCard, false},

	{"listeners", "people", listenersCard, false},
	{"crowd-pleaser", "people", crowdPleaserCard, false},
	{"trendsetter", "people", trendsetterCard, false},
	{"twins", "people", twinsCard, false},
	{"coincidences", "people", coincidencesCard, false},
	{"badges", "people", badgesCard, false},

	{"you", "you", youCard, false},
	{"you-quiet", "you", youQuietCard, false},
	{"you-artist", "you", youArtistCard, false},
	{"you-songs", "you", youSongsCard, false},
	{"you-sound", "you", youSoundCard, false},
	{"you-clock", "you", youClockCard, false},
	{"you-days", "you", youDaysCard, false},
	{"you-finds", "you", youFindsCard, false},
	{"you-hearts", "you", youHeartsCard, false},
	{"you-skips", "you", youSkipsCard, false},
	{"you-twin", "you", youTwinCard, false},
	{"you-change", "you", youChangeCard, false},
	{"you-persona", "you", youPersonaCard, false},

	{"wrap", "wrap", wrapCard, true},
}

// ── The office ─────────────────────────────────────────────────────────────

func (s *Server) coverCard(l *ledger) *RecordCard {
	return &RecordCard{ID: "cover", Kind: "cover", Chapter: "office", Score: 1, Data: M{
		"from": l.from.Format("2006-01-02"), "to": l.to.AddDate(0, 0, -1).Format("2006-01-02"), "days": l.days,
	}}
}

func airtimeCard(_ *Server, l *ledger) *RecordCard {
	artists := map[string]bool{}
	people := map[string]bool{}
	for _, p := range l.played {
		artists[p.artist] = true
		if p.Origin == "request" && p.Person != "" {
			people[p.Person] = true
		}
	}
	played := 0.0
	for _, p := range l.played {
		played += math.Max(p.Duration, p.Listened)
	}
	data := M{
		"heard": math.Round(l.heard()), "played": math.Round(played), "tracks": len(l.played),
		"artists": len(artists), "people": len(people), "days": l.days,
	}
	if before := l.previous.comparable(); before > 0 {
		data["before"] = math.Round(before)
	}
	return &RecordCard{Data: data}
}

// comparable is how long the stretch before was heard for, or 0 when it is
// missing or began partway through.
func (l *ledger) comparable() float64 {
	if l == nil || len(l.played) < 20 || dayCount(l.from, l.played[0].at) > 7 {
		return 0
	}
	return l.heard()
}

func openerCard(s *Server, l *ledger) *RecordCard {
	first := l.played[0]
	data := M{"track": s.trackRef(first), "at": first.StartedAt, "origin": first.Origin,
		"everFirst": first.TrackKey != "" && first.TrackKey == l.officeFirst}
	if first.Origin == "request" {
		data["person"] = l.name(first.Person)
	}
	// Every day has an opener; it's a better story the first time, or over a long stretch.
	score := 0.3
	if data["everFirst"] == true {
		score = 0.9
	} else if l.days >= 7 {
		score = 0.5
	}
	return &RecordCard{Score: score, Data: data}
}

// ── The music ──────────────────────────────────────────────────────────────

func topArtistCard(s *Server, l *ledger) *RecordCard {
	artists := tally(l.chosen, func(p *ledgerPlay) string { return p.artist }, nil)
	if len(artists) < 2 || artists[0].n < 3 {
		return nil
	}
	top := artists[0]
	share := top.n / float64(len(l.chosen))
	runners := []M{}
	for _, a := range artists[1:min(4, len(artists))] {
		runners = append(runners, M{"name": l.artistName(a.key), "plays": a.n})
	}
	return &RecordCard{Score: 0.5 + share + (top.n-artists[1].n)/top.n*0.3, Data: M{
		"name": l.artistName(top.key), "plays": top.n, "share": share,
		"art": s.artOf(top.first.track), "runnersUp": runners,
	}}
}

func topTrackCard(s *Server, l *ledger) *RecordCard {
	tracks := tally(l.chosen, func(p *ledgerPlay) string { return p.song }, nil)
	if len(tracks) < 2 || tracks[0].n < 2 {
		return nil
	}
	top := tracks[0]
	requested := 0
	for _, p := range l.chosen {
		if p.song == top.key && p.Origin == "request" {
			requested++
		}
	}
	runners := []M{}
	for _, t := range tracks[1:min(4, len(tracks))] {
		if t.n < 2 {
			break
		}
		runners = append(runners, M{"track": s.trackRef(t.first), "plays": t.n})
	}
	return &RecordCard{Score: 0.4 + math.Min(0.5, top.n/10), Data: M{
		"track": s.trackRef(top.first), "plays": top.n, "requested": requested, "runnersUp": runners,
	}}
}

func topAlbumsCard(s *Server, l *ledger) *RecordCard {
	albums := tally(l.chosen, func(p *ledgerPlay) string {
		album := strings.TrimSpace(Str(p.track, "album"))
		if album == "" {
			return ""
		}
		return strings.ToLower(album) + "\x00" + p.artist
	}, nil)
	items := []M{}
	for _, a := range albums {
		if len(items) == 4 || a.n < 2 {
			break
		}
		items = append(items, M{"title": Str(a.first.track, "album"), "artist": Str(a.first.track, "artist"),
			"art": s.artOf(a.first.track), "plays": a.n})
	}
	if len(items) < 3 {
		return nil
	}
	return &RecordCard{Score: 0.35, Data: M{"albums": items}}
}

func genresCard(_ *Server, l *ledger) *RecordCard {
	weights := map[string]float64{}
	names := map[string]string{}
	tagged := 0
	for _, p := range l.chosen {
		if len(p.genres) == 0 {
			continue
		}
		tagged++
		for _, g := range p.genres {
			key := strings.ToLower(g)
			weights[key] += 1 / float64(len(p.genres))
			if names[key] == "" {
				names[key] = g
			}
		}
	}
	if tagged < 10 || len(weights) < 3 {
		return nil
	}
	keys := make([]string, 0, len(weights))
	for k := range weights {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if weights[keys[i]] != weights[keys[j]] {
			return weights[keys[i]] > weights[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := []M{}
	rest := 0.0
	for i, k := range keys {
		share := weights[k] / float64(tagged)
		if i < 7 {
			parts = append(parts, M{"name": names[k], "share": share})
		} else {
			rest += share
		}
	}
	return &RecordCard{Score: 0.6, Data: M{"parts": parts, "rest": rest, "tagged": tagged}}
}

func oneAndDoneCard(_ *Server, l *ledger) *RecordCard {
	artists := tally(l.chosen, func(p *ledgerPlay) string { return p.artist }, nil)
	if len(artists) < 12 {
		return nil
	}
	once := 0
	for _, a := range artists {
		if a.n == 1 {
			once++
		}
	}
	share := float64(once) / float64(len(artists))
	return &RecordCard{Score: share * 0.8, Data: M{"artists": len(artists), "once": once}}
}

func discoveriesCard(s *Server, l *ledger) *RecordCard {
	if !l.history {
		return nil // everything is new the first time
	}
	from := float64(l.from.Unix())
	seen := map[string]bool{}
	finders := map[string]int{}
	arts := []string{}
	count := 0
	for _, p := range l.chosen {
		if seen[p.artist] || p.artist == "" {
			continue
		}
		seen[p.artist] = true
		if l.artistFirst[p.artist] < from {
			continue
		}
		count++
		if p.Origin == "request" && p.Person != "" {
			finders[p.Person]++
		}
		if art := s.artOf(p.track); art != "" && len(arts) < 9 {
			arts = append(arts, art)
		}
	}
	if count < 3 {
		return nil
	}
	top := []M{}
	for _, id := range sortedKeys(finders) {
		if len(top) == 2 {
			break
		}
		top = append(top, M{"name": l.name(id), "count": finders[id]})
	}
	return &RecordCard{Score: 0.4 + float64(count)/float64(len(seen))*0.6, Data: M{
		"count": count, "artists": len(seen), "art": arts, "finders": top,
	}}
}

// sortedKeys orders a count map largest first, ties by key.
func sortedKeys(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	return keys
}

// ── The clock ──────────────────────────────────────────────────────────────

// clocked are the picks whose time of day is known. A play rebuilt from a
// request sits at the moment it was asked for, so an album queued at once
// would make its hour look busy; those only count when there is little else.
func (l *ledger) clocked() []*ledgerPlay {
	var live []*ledgerPlay
	for _, p := range l.chosen {
		if !p.Estimated {
			live = append(live, p)
		}
	}
	if len(live)*4 >= len(l.chosen) {
		return live
	}
	return l.chosen
}

func hourCounts(plays []*ledgerPlay) []float64 {
	hours := make([]float64, 24)
	for _, p := range plays {
		hours[p.at.Hour()]++
	}
	return hours
}

func peakHourCard(_ *Server, l *ledger) *RecordCard {
	plays := l.clocked()
	if len(plays) < 15 {
		return nil
	}
	hours := hourCounts(plays)
	from, to := officeHours(hours)
	peak, quiet := from, -1
	for h := from; h <= to; h++ {
		if hours[h] > hours[peak] {
			peak = h
		}
		// The quietest working hour, not the empty edges of the day.
		if h >= 9 && h <= 16 && (quiet < 0 || hours[h] < hours[quiet]) {
			quiet = h
		}
	}
	data := M{"hours": hours[from : to+1], "from": from, "peak": peak, "peakPlays": hours[peak]}
	if quiet >= 0 && quiet != peak {
		data["quiet"], data["quietPlays"] = quiet, hours[quiet]
	}
	// The quietest weekday hour across a few weeks: a slot nobody fills.
	if l.days >= 14 {
		slots := map[[2]int]int{}
		for _, p := range plays {
			if wd := p.at.Weekday(); wd >= time.Monday && wd <= time.Friday {
				slots[[2]int{int(wd), p.at.Hour()}]++
			}
		}
		best := [2]int{-1, -1}
		for wd := 1; wd <= 5; wd++ {
			for h := 9; h <= 16; h++ {
				slot := [2]int{wd, h}
				if best[0] < 0 || slots[slot] < slots[best] {
					best = slot
				}
			}
		}
		data["quietSlot"] = M{"weekday": best[0], "hour": best[1], "plays": slots[best]}
	}
	mean := float64(len(plays)) / float64(to-from+1)
	return &RecordCard{Score: 0.3 + math.Min(0.6, (hours[peak]/mean-1)*0.4), Data: data}
}

func genreClockCard(_ *Server, l *ledger) *RecordCard {
	byHour := map[int]map[string]int{}
	names := map[string]string{}
	for _, p := range l.clocked() {
		if len(p.genres) == 0 {
			continue
		}
		h := p.at.Hour()
		if byHour[h] == nil {
			byHour[h] = map[string]int{}
		}
		key := strings.ToLower(p.genres[0])
		byHour[h][key]++
		names[key] = p.genres[0]
	}
	hours := []M{}
	distinct := map[string]bool{}
	for h := 7; h <= 19; h++ {
		counts := byHour[h]
		if len(counts) == 0 {
			continue
		}
		top := sortedKeys(counts)[0]
		if counts[top] < 2 {
			continue
		}
		distinct[top] = true
		hours = append(hours, M{"hour": h, "genre": names[top], "plays": counts[top]})
	}
	if len(hours) < 4 || len(distinct) < 3 {
		return nil
	}
	return &RecordCard{Score: 0.3 + float64(len(distinct))*0.08, Data: M{"hours": hours}}
}

func weekdaysCard(_ *Server, l *ledger) *RecordCard {
	if l.days < 7 {
		return nil
	}
	counts := make([]float64, 7) // Monday first
	dates := make([]map[string]bool, 7)
	for _, p := range l.played {
		d := (int(p.at.Weekday()) + 6) % 7
		if dates[d] == nil {
			dates[d] = map[string]bool{}
		}
		counts[d]++
		dates[d][p.day] = true
	}
	// What a usual one plays, so a month with five Tuesdays doesn't favour them.
	for d := range counts {
		if n := len(dates[d]); n > 0 {
			counts[d] = math.Round(counts[d]/float64(n)*10) / 10
		}
	}
	top, bottom := 0, -1
	for d := 0; d < 5; d++ {
		if counts[d] > counts[top] {
			top = d
		}
		if counts[d] > 0 && (bottom < 0 || counts[d] < counts[bottom]) {
			bottom = d
		}
	}
	if bottom < 0 || bottom == top {
		return nil
	}
	lift := counts[top]/counts[bottom] - 1
	return &RecordCard{Score: 0.2 + math.Min(0.7, lift), Data: M{
		"counts": counts, "top": top, "bottom": bottom, "lift": lift,
		"weekend": counts[5]+counts[6] > 0,
	}}
}

func busiestDayCard(_ *Server, l *ledger) *RecordCard {
	days := tally(l.played, func(p *ledgerPlay) string { return p.day }, nil)
	if len(days) < 3 {
		return nil
	}
	values := make([]float64, len(days))
	for i, d := range days {
		values[i] = d.n
	}
	typical := median(values)
	ratio := days[0].n / math.Max(1, typical)
	return &RecordCard{Score: math.Min(0.9, 0.15+(ratio-1)*0.5), Data: M{
		"day": days[0].key, "plays": days[0].n, "typical": math.Round(typical), "ratio": ratio,
	}}
}

func loudestCard(s *Server, l *ledger) *RecordCard {
	// The loudest anyone turned it up, and what was playing.
	var loudest *ledgerEvent
	for i, e := range l.events {
		if e.Kind == "volume" && (loudest == nil || Num(e.data, "to") > Num(loudest.data, "to")) {
			loudest = &l.events[i]
		}
	}
	var play *ledgerPlay
	volume := 0.0
	by := ""
	if loudest != nil {
		volume, by = Num(loudest.data, "to"), loudest.Person
		for _, p := range l.all {
			if p.ID == loudest.Play {
				play = p
			}
		}
	}
	if play == nil {
		for _, p := range l.played {
			if p.PeakVolume > volume {
				play, volume, by = p, p.PeakVolume, ""
			}
		}
	}
	if play == nil || volume <= 0 {
		return nil
	}
	data := M{"track": s.trackRef(play), "volume": volume, "at": play.StartedAt}
	if loudest != nil {
		data["at"] = loudest.At
	}
	if by != "" {
		data["by"] = l.name(by)
	}
	if play.Origin == "request" && play.Person != "" {
		data["requestedBy"] = l.name(play.Person)
	}
	return &RecordCard{Score: 0.2 + math.Max(0, volume-50)/60, Data: data}
}

// A gap shorter than this is still the same run.
const runGap = 120.0

func longestRunCard(_ *Server, l *ledger) *RecordCard {
	// Only plays logged as they happened: a rebuilt one starts when it was requested.
	var plays []*ledgerPlay
	for _, p := range l.played {
		if !p.Estimated {
			plays = append(plays, p)
		}
	}
	if len(plays) < 8 {
		return nil
	}
	bestStart, bestEnd, bestTracks := 0, 0, 1
	start, reach := 0, plays[0].EndedAt
	for i := 1; i <= len(plays); i++ {
		if i < len(plays) && plays[i].StartedAt-reach < runGap && plays[i].day == plays[start].day {
			reach = math.Max(reach, plays[i].EndedAt)
			continue
		}
		if reach-plays[start].StartedAt > plays[bestEnd].EndedAt-plays[bestStart].StartedAt {
			bestStart, bestEnd, bestTracks = start, i-1, i-start
			// The run ends at its furthest end, which may not be its last track's.
			for j := start; j < i; j++ {
				if plays[j].EndedAt > plays[bestEnd].EndedAt {
					bestEnd = j
				}
			}
		}
		if i < len(plays) {
			start, reach = i, plays[i].EndedAt
		}
	}
	seconds := plays[bestEnd].EndedAt - plays[bestStart].StartedAt
	if seconds < 45*60 {
		return nil
	}
	// The run's day beside the other busiest days, in ten-minute slots from 8am to 6pm.
	day := plays[bestStart].day
	days := tally(plays, func(p *ledgerPlay) string { return p.day }, nil)
	shown := []string{day}
	for _, d := range days {
		if len(shown) == 5 {
			break
		}
		if d.key != day {
			shown = append(shown, d.key)
		}
	}
	sort.Strings(shown)
	timeline := []M{}
	for _, d := range shown {
		slots := make([]byte, 60)
		for i := range slots {
			slots[i] = '0'
		}
		for _, p := range plays {
			if p.day != d {
				continue
			}
			base := time.Date(p.at.Year(), p.at.Month(), p.at.Day(), 8, 0, 0, 0, l.zone).Unix()
			for t := p.StartedAt; t < math.Max(p.EndedAt, p.StartedAt+1); t += 60 {
				slot := int((t - float64(base)) / 600)
				if slot >= 0 && slot < 60 {
					slots[slot] = '1'
				}
			}
		}
		timeline = append(timeline, M{"day": d, "slots": string(slots), "run": d == day})
	}
	return &RecordCard{Score: 0.3 + math.Min(0.6, seconds/(6*3600)*0.6), Data: M{
		"start": plays[bestStart].StartedAt, "end": plays[bestEnd].EndedAt, "seconds": seconds,
		"tracks": bestTracks, "timeline": timeline,
	}}
}

// ── Behind the speakers ────────────────────────────────────────────────────

// picks are the requests and vibe tracks that played, however briefly.
func (l *ledger) picks() []*ledgerPlay {
	var out []*ledgerPlay
	for _, p := range l.played {
		if p.picked() {
			out = append(out, p)
		}
	}
	return out
}

func finishedCard(_ *Server, l *ledger) *RecordCard {
	picks := l.picks()
	if len(picks) < 10 {
		return nil
	}
	finished, listened := 0, 0.0
	for _, p := range picks {
		listened += p.Listened
		if p.Ending == "finished" {
			finished++
		}
	}
	share := float64(finished) / float64(len(picks))
	return &RecordCard{Score: 0.3 + math.Abs(share-0.6), Data: M{
		"share": share, "finished": finished, "plays": len(picks),
		"averageListen": math.Round(listened / float64(len(picks))),
	}}
}

func mostSkippedCard(s *Server, l *ledger) *RecordCard {
	picks, skips := l.picks(), 0
	for _, p := range picks {
		if p.Ending == "skipped" {
			skips++
		}
	}
	if skips < 3 {
		return nil
	}
	tracks := tally(picks, func(p *ledgerPlay) string {
		if p.Ending == "skipped" {
			return p.key
		}
		return ""
	}, nil)
	data := M{"skips": skips, "share": float64(skips) / float64(len(picks))}
	score := 0.25
	if top := tracks[0]; top.n >= 2 {
		requested, listened := 0, 0.0
		for _, p := range picks {
			if p.key == top.key {
				if p.Origin == "request" {
					requested++
				}
				if p.Ending == "skipped" {
					listened += p.Listened
				}
			}
		}
		data["track"] = M{"track": s.trackRef(top.first), "skips": top.n, "requested": requested, "after": math.Round(listened / top.n)}
		score = 0.5 + math.Min(0.4, top.n/10)
	}
	skippers := map[string]int{}
	for _, e := range l.events {
		if e.Kind == "skip" && e.Person != "" {
			skippers[e.Person]++
		}
	}
	if keys := sortedKeys(skippers); len(keys) > 0 && skippers[keys[0]] >= 3 {
		data["skipper"] = M{"name": l.name(keys[0]), "skips": skippers[keys[0]]}
	}
	return &RecordCard{Score: score, Data: data}
}

func vibesCard(_ *Server, l *ledger) *RecordCard {
	var vibePlays []*ledgerPlay
	for _, p := range l.played {
		if p.Origin == "vibe" && p.Vibe != "" {
			vibePlays = append(vibePlays, p)
		}
	}
	total := 0.0
	for _, p := range vibePlays {
		total += p.Listened
	}
	if total < 30*60 {
		return nil
	}
	vibes := tally(vibePlays, func(p *ledgerPlay) string { return p.Vibe }, func(p *ledgerPlay) float64 { return p.Listened })
	top := []M{}
	for _, v := range vibes[:min(4, len(vibes))] {
		top = append(top, M{"name": v.key, "seconds": math.Round(v.n), "plays": countWhere(vibePlays, func(p *ledgerPlay) bool { return p.Vibe == v.key })})
	}
	data := M{"seconds": math.Round(total), "share": total / math.Max(1, l.heard()), "vibes": top}
	curators := tally(vibePlays, func(p *ledgerPlay) string { return p.VibeBy }, func(p *ledgerPlay) float64 { return p.Listened })
	if len(curators) > 0 {
		data["curator"] = M{"name": l.name(curators[0].key), "seconds": math.Round(curators[0].n)}
	}
	return &RecordCard{Score: 0.3 + math.Min(0.5, total/math.Max(1, l.heard())), Data: data}
}

func countWhere(plays []*ledgerPlay, match func(*ledgerPlay) bool) int {
	n := 0
	for _, p := range plays {
		if match(p) {
			n++
		}
	}
	return n
}

func originsCard(_ *Server, l *ledger) *RecordCard {
	heard := math.Max(1, l.heard())
	seconds := map[string]float64{}
	var autoplayHours []float64
	for _, p := range l.played {
		origin := p.Origin
		if origin == "" {
			origin = "outside"
		}
		seconds[origin] += p.Listened
		if origin == "autoplay" {
			autoplayHours = append(autoplayHours, float64(p.at.Hour())+float64(p.at.Minute())/60)
		}
	}
	if len(seconds) < 2 {
		return nil
	}
	parts := []M{}
	for _, origin := range []string{"request", "vibe", "autoplay", "outside"} {
		if seconds[origin] > 0 {
			parts = append(parts, M{"origin": origin, "share": seconds[origin] / heard})
		}
	}
	data := M{"parts": parts}
	if len(autoplayHours) > 0 {
		data["autoplayHour"] = math.Floor(median(autoplayHours))
	}
	unpicked := (seconds["autoplay"] + seconds["outside"]) / heard
	return &RecordCard{Score: 0.3 + unpicked*0.6, Data: data}
}

func takeoversCard(_ *Server, l *ledger) *RecordCard {
	seconds := 0.0
	for _, p := range l.played {
		if p.Origin == "outside" {
			seconds += p.Listened
		}
	}
	count := len(l.outside)
	if count < 2 {
		return nil
	}
	weekdays := make([]int, 7)
	busiest := 0
	for _, p := range l.outside {
		weekdays[(int(p.at.Weekday())+6)%7]++
	}
	for d := range weekdays {
		if weekdays[d] > weekdays[busiest] {
			busiest = d
		}
	}
	data := M{"count": count, "seconds": math.Round(seconds)}
	if count >= 3 && float64(weekdays[busiest]) >= float64(count)*0.4 {
		data["weekday"] = busiest
	}
	return &RecordCard{Score: 0.3 + math.Min(0.5, float64(count)/20), Data: data}
}

// emptyRoomCard owns up to what the other cards leave out: the music that
// played on after everyone had gone, and the night it went on longest.
func emptyRoomCard(s *Server, l *ledger) *RecordCard {
	total := 0.0
	type stretch struct {
		first, last *ledgerPlay
		seconds     float64
		tracks      int
	}
	var stretches []*stretch
	for _, p := range l.left {
		total += p.Listened
		if n := len(stretches); n > 0 && p.StartedAt-stretches[n-1].last.EndedAt <= 3600 {
			run := stretches[n-1]
			run.last, run.seconds, run.tracks = p, run.seconds+p.Listened, run.tracks+1
			continue
		}
		stretches = append(stretches, &stretch{p, p, p.Listened, 1})
	}
	if total < 3600 {
		return nil
	}
	nights, longest := 0, stretches[0]
	for _, run := range stretches {
		if run.seconds >= 1800 {
			nights++
		}
		if run.seconds > longest.seconds {
			longest = run
		}
	}
	data := M{"seconds": math.Round(total), "nights": nights, "start": longest.first.StartedAt, "end": longest.last.EndedAt,
		"longest": math.Round(longest.seconds), "tracks": longest.tracks}
	if longest.first.Vibe != "" {
		data["vibe"] = longest.first.Vibe
	} else if artist := longest.first.artist; artist != "" {
		data["artist"] = l.artistName(artist)
	}
	return &RecordCard{Score: 0.4 + math.Min(0.4, total/(24*3600)*0.4), Data: data}
}

func onRepeatCard(s *Server, l *ledger) *RecordCard {
	if l.days < 3 {
		return nil
	}
	daysOf := map[string]map[string]bool{}
	firsts := map[string]*ledgerPlay{}
	for _, p := range l.chosen {
		if daysOf[p.song] == nil {
			daysOf[p.song] = map[string]bool{}
			firsts[p.song] = p
		}
		daysOf[p.song][p.day] = true
	}
	bestKey, bestRun, bestFrom, bestTo := "", 0, "", ""
	for key, days := range daysOf {
		if len(days) < 3 {
			continue
		}
		sorted := make([]string, 0, len(days))
		for d := range days {
			sorted = append(sorted, d)
		}
		sort.Strings(sorted)
		run, from := 1, sorted[0]
		for i := 1; i < len(sorted); i++ {
			prev, _ := time.ParseInLocation("2006-01-02", sorted[i-1], l.zone)
			next, _ := time.ParseInLocation("2006-01-02", sorted[i], l.zone)
			// Working days in a row: a weekend in between doesn't break the run.
			gap := dayCount(prev, next)
			if gap == 1 || (gap <= 3 && prev.Weekday() == time.Friday) {
				run++
			} else {
				run, from = 1, sorted[i]
			}
			if run > bestRun || (run == bestRun && key < bestKey) {
				bestKey, bestRun, bestFrom, bestTo = key, run, from, sorted[i]
			}
		}
	}
	if bestRun < 3 {
		return nil
	}
	return &RecordCard{Score: 0.3 + math.Min(0.6, float64(bestRun-2)*0.15), Data: M{
		"track": s.trackRef(firsts[bestKey]), "days": bestRun, "from": bestFrom, "to": bestTo,
	}}
}

func comebackCard(s *Server, l *ledger) *RecordCard {
	var best *ledgerPlay
	bestGap := 0.0
	last := map[string]float64{}
	for k, v := range l.trackLast {
		last[k] = v
	}
	for _, p := range l.chosen {
		if p.TrackKey == "" {
			continue
		}
		if before, ok := last[p.key]; ok {
			if gap := p.StartedAt - before; gap > bestGap {
				best, bestGap = p, gap
			}
		}
		last[p.key] = p.StartedAt
	}
	days := bestGap / 86400
	if best == nil || days < 14 {
		return nil
	}
	data := M{"track": s.trackRef(best), "days": math.Floor(days), "at": best.StartedAt, "everFirst": best.key == l.officeFirst}
	if best.Origin == "request" && best.Person != "" {
		data["by"] = l.name(best.Person)
	}
	score := 0.3 + math.Min(0.5, days/90)
	if data["everFirst"] == true {
		score += 0.2
	}
	return &RecordCard{Score: score, Data: data}
}

// trackByKey finds a track for a key: from the range's plays, else the library.
func (s *Server) trackByKey(l *ledger, key string) M {
	for _, p := range l.played {
		if p.TrackKey == key {
			return s.trackRef(p)
		}
	}
	var row struct {
		Track string `db:"track"`
	}
	if err := s.db().NewQuery(`SELECT track FROM library_tracks WHERE trackKey = {:key} LIMIT 1`).Bind(dbx.Params{"key": key}).One(&row); err == nil {
		track := M{}
		if json.Unmarshal([]byte(row.Track), &track) == nil {
			return M{"title": cleanTitle(Str(track, "title")), "artist": cleanArtist(Str(track, "artist")), "art": s.artOf(M{"art": firstNonEmpty(Str(track, "albumart"), Str(track, "art"))})}
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func mostLikedCard(s *Server, l *ledger) *RecordCard {
	counts := map[string]int{}
	for _, like := range l.likes {
		counts[like.TrackKey]++
	}
	keys := sortedKeys(counts)
	if len(keys) == 0 || counts[keys[0]] < 2 {
		return nil
	}
	top := s.trackByKey(l, keys[0])
	if top == nil {
		return nil
	}
	runners := []M{}
	for _, key := range keys[1:] {
		if len(runners) == 2 || counts[key] < 2 {
			break
		}
		if track := s.trackByKey(l, key); track != nil {
			runners = append(runners, M{"track": track, "likes": counts[key]})
		}
	}
	data := M{"track": top, "likes": counts[keys[0]], "total": len(l.likes), "runnersUp": runners}
	// Taken back for good: a like given again since doesn't count.
	still, taken := map[string]bool{}, map[string]bool{}
	for _, like := range l.tasteLikes {
		still[like.Person+like.TrackKey] = true
	}
	for _, e := range l.events {
		if like := e.Person + Str(e.data, "trackKey"); e.Kind == "unlike" && !still[like] {
			taken[like] = true
		}
	}
	if len(taken) > 0 {
		data["unliked"] = len(taken)
	}
	return &RecordCard{Score: 0.35 + math.Min(0.5, float64(counts[keys[0]])/10), Data: data}
}

func sourcesCard(_ *Server, l *ledger) *RecordCard {
	services := tally(l.chosen, func(p *ledgerPlay) string { return Str(p.track, "service") }, nil)
	failed := tally(l.all, func(p *ledgerPlay) string {
		if p.Ending == "failed" {
			return firstNonEmpty(Str(p.track, "service"), "unknown")
		}
		return ""
	}, nil)
	if len(services) < 2 && len(failed) == 0 {
		return nil
	}
	total := 0.0
	for _, svc := range services {
		total += svc.n
	}
	parts := []M{}
	for _, svc := range services[:min(4, len(services))] {
		parts = append(parts, M{"service": svc.key, "share": svc.n / math.Max(1, total)})
	}
	data := M{"parts": parts}
	failures := 0.0
	for _, f := range failed {
		failures += f.n
	}
	if failures > 0 {
		data["failed"] = failures
		data["failedMost"] = M{"service": failed[0].key, "count": failed[0].n}
	}
	score := 0.25
	if len(services) >= 2 && services[0].n-services[1].n < total*0.1 {
		score = 0.45 // a close race
	}
	return &RecordCard{Score: score + math.Min(0.3, failures/math.Max(1, float64(len(l.all)))), Data: data}
}

func libraryCard(_ *Server, l *ledger) *RecordCard {
	if len(l.added) < 3 {
		return nil
	}
	adders := map[string]int{}
	byDay := map[string]int{}
	for _, a := range l.added {
		if a.AddedBy != "" {
			adders[a.AddedBy]++
		}
		byDay[time.Unix(int64(a.AddedAt), 0).In(l.zone).Format("2006-01-02")]++
	}
	// The library's size at the end of each day, sampled to at most 31 points.
	series := []int{}
	size := l.libraryBefore
	step := max(1, int(math.Ceil(float64(l.days)/31)))
	for i := 0; i < l.days; i++ {
		size += byDay[l.from.AddDate(0, 0, i).Format("2006-01-02")]
		if i%step == step-1 || i == l.days-1 {
			series = append(series, size)
		}
	}
	data := M{"added": len(l.added), "size": size, "before": l.libraryBefore, "series": series}
	if keys := sortedKeys(adders); len(keys) > 0 {
		data["topAdder"] = M{"name": l.name(keys[0]), "count": adders[keys[0]]}
	}
	return &RecordCard{Score: 0.25 + math.Min(0.4, float64(len(l.added))/math.Max(1, float64(l.libraryBefore))), Data: data}
}

// ── The people ─────────────────────────────────────────────────────────────

type listener struct {
	id       string
	requests []*ledgerPlay
	artists  map[string]int
}

// listeners are the people who requested, most requests first.
func (l *ledger) listeners() []*listener {
	byID := map[string]*listener{}
	var out []*listener
	for _, p := range l.requests() {
		who := byID[p.Person]
		if who == nil {
			who = &listener{id: p.Person, artists: map[string]int{}}
			byID[p.Person] = who
			out = append(out, who)
		}
		who.requests = append(who.requests, p)
		if p.artist != "" {
			who.artists[p.artist]++
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].requests) > len(out[j].requests) })
	return out
}

func (w *listener) artistSet() map[string]bool {
	set := map[string]bool{}
	for a := range w.artists {
		set[a] = true
	}
	return set
}

func (w *listener) topArtist() (string, int) {
	best, n := "", 0
	for a, c := range w.artists {
		if c > n || (c == n && a < best) {
			best, n = a, c
		}
	}
	return best, n
}

// artistName is how an artist is written, from their key.
func (l *ledger) artistName(key string) string { return firstNonEmpty(l.artistNames[key], key) }

func listenersCard(_ *Server, l *ledger) *RecordCard {
	people := l.listeners()
	used := map[string]bool{}
	kinds := []M{}

	// The explorer: the most different artists, among people with a fair number of requests.
	var explorer *listener
	for _, w := range people {
		if len(w.requests) >= 10 && (explorer == nil || len(w.artists) > len(explorer.artists)) {
			explorer = w
		}
	}
	if explorer != nil {
		used[explorer.id] = true
		kinds = append(kinds, M{"kind": "explorer", "name": l.name(explorer.id), "artists": len(explorer.artists), "requests": len(explorer.requests)})
	}

	// The devotee: the biggest share of one artist.
	var devotee *listener
	devoteeShare := 0.0
	for _, w := range people {
		_, n := w.topArtist()
		share := float64(n) / float64(len(w.requests))
		if !used[w.id] && len(w.requests) >= 8 && n >= 5 && share > devoteeShare {
			devotee, devoteeShare = w, share
		}
	}
	if devotee != nil {
		used[devotee.id] = true
		artist, n := devotee.topArtist()
		office := 0
		for _, p := range l.played {
			if p.artist == artist {
				office++
			}
		}
		kinds = append(kinds, M{"kind": "devotee", "name": l.name(devotee.id), "artist": l.artistName(artist), "plays": n, "officePlays": office})
	}

	// The specialist: an artist only one person ever asks for.
	askers := map[string]map[string]int{}
	for _, w := range people {
		for a, n := range w.artists {
			if askers[a] == nil {
				askers[a] = map[string]int{}
			}
			askers[a][w.id] = n
		}
	}
	bestArtist, bestBy, bestN := "", "", 0
	for artist, by := range askers {
		if len(by) != 1 {
			continue
		}
		for id, n := range by {
			if !used[id] && (n > bestN || (n == bestN && artist < bestArtist)) {
				bestArtist, bestBy, bestN = artist, id, n
			}
		}
	}
	if bestN >= 4 {
		kinds = append(kinds, M{"kind": "specialist", "name": l.name(bestBy), "artist": l.artistName(bestArtist), "plays": bestN})
	}
	if len(kinds) < 2 {
		return nil
	}
	return &RecordCard{Score: 0.5 + float64(len(kinds))*0.1, Data: M{"listeners": kinds}}
}

func crowdPleaserCard(s *Server, l *ledger) *RecordCard {
	// A like counts for whoever put that track on in the range, unless they liked it themselves.
	requesters := map[string]map[string]bool{}
	for _, p := range l.requests() {
		if requesters[p.key] == nil {
			requesters[p.key] = map[string]bool{}
		}
		requesters[p.key][p.Person] = true
	}
	liked := map[string]int{}
	bestTrack := map[string]map[string]int{}
	for _, like := range l.likes {
		for who := range requesters[like.TrackKey] {
			if who == like.Person {
				continue
			}
			liked[who]++
			if bestTrack[who] == nil {
				bestTrack[who] = map[string]int{}
			}
			bestTrack[who][like.TrackKey]++
		}
	}
	var best *listener
	bestRate := 0.0
	for _, w := range l.listeners() {
		rate := float64(liked[w.id]) / float64(len(w.requests))
		if len(w.requests) >= 5 && liked[w.id] >= 3 && rate > bestRate {
			best, bestRate = w, rate
		}
	}
	if best == nil {
		return nil
	}
	data := M{"name": l.name(best.id), "likes": liked[best.id], "requests": len(best.requests), "rate": bestRate}
	if keys := sortedKeys(bestTrack[best.id]); len(keys) > 0 {
		if track := s.trackByKey(l, keys[0]); track != nil {
			data["track"] = track
		}
	}
	arts := []string{}
	for _, p := range best.requests {
		if art := s.artOf(p.track); art != "" && len(arts) < 4 && !containsString(arts, art) {
			arts = append(arts, art)
		}
	}
	data["art"] = arts
	return &RecordCard{Score: 0.4 + math.Min(0.5, bestRate), Data: data}
}

func containsString(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

// A trend is other people picking an artist up within two weeks.
const trendWindow = 14 * 86400.0

func trendsetterCard(s *Server, l *ledger) *RecordCard {
	from := float64(l.from.Unix())
	firstBy := map[string]*ledgerPlay{}
	var order []string
	for _, p := range l.requests() {
		if p.artist == "" {
			continue
		}
		if _, ok := firstBy[p.artist]; !ok {
			firstBy[p.artist] = p
			order = append(order, p.artist)
		}
	}
	var best *ledgerPlay
	var bestFollowers []M
	for _, artist := range order {
		first := firstBy[artist]
		// Only an artist new to the office: otherwise it's a revival, not a trend.
		if l.history && l.artistFirst[artist] < from {
			continue
		}
		seen := map[string]bool{first.Person: true}
		followers := []M{}
		for _, p := range l.requests() {
			if p.artist == artist && !seen[p.Person] && p.StartedAt-first.StartedAt <= trendWindow {
				seen[p.Person] = true
				followers = append(followers, M{"name": l.name(p.Person), "at": p.StartedAt})
			}
		}
		if len(followers) > len(bestFollowers) {
			best, bestFollowers = first, followers
		}
	}
	if best == nil || len(bestFollowers) < 2 {
		return nil
	}
	return &RecordCard{Score: 0.45 + math.Min(0.5, float64(len(bestFollowers))*0.12), Data: M{
		"name": l.name(best.Person), "artist": l.artistName(best.artist), "at": best.StartedAt,
		"art": s.artOf(best.track), "followers": bestFollowers[:min(5, len(bestFollowers))],
	}}
}

// coincidencesCard finds the small, unplanned overlaps: two people asking
// for the same track within a few hours of each other (a jinx), different
// people putting on the same artist back to back (a relay), and a track
// coming round at the same hour a week later (an echo).
func coincidencesCard(s *Server, l *ledger) *RecordCard {
	requests := l.requests()
	items := []M{}

	// Jinx: the closest pair of different people requesting the same track.
	var jinxA, jinxB *ledgerPlay
	for i := 0; i < len(requests); i++ {
		for j := i + 1; j < len(requests); j++ {
			a, b := requests[i], requests[j]
			if b.StartedAt-a.StartedAt > 3*3600 {
				break
			}
			if a.song == b.song && a.Person != b.Person && (jinxA == nil || b.StartedAt-a.StartedAt < jinxB.StartedAt-jinxA.StartedAt) {
				jinxA, jinxB = a, b
			}
		}
	}
	if jinxA != nil {
		items = append(items, M{"kind": "jinx", "track": s.trackRef(jinxA), "a": l.name(jinxA.Person), "b": l.name(jinxB.Person),
			"minutes": math.Round((jinxB.StartedAt - jinxA.StartedAt) / 60), "at": jinxB.StartedAt})
	}

	// Relay: the longest chain of different people playing the same artist in a row.
	bestLen, bestStart := 0, 0
	for i := 0; i < len(l.played); {
		j := i + 1
		people := map[string]bool{l.played[i].Person: true}
		for j < len(l.played) && l.played[j].artist == l.played[i].artist && l.played[j].artist != "" &&
			l.played[j].Origin == "request" && l.played[i].Origin == "request" && !people[l.played[j].Person] {
			people[l.played[j].Person] = true
			j++
		}
		if j-i > bestLen {
			bestLen, bestStart = j-i, i
		}
		i = j
	}
	if bestLen >= 2 {
		names := []string{}
		for _, p := range l.played[bestStart : bestStart+bestLen] {
			names = append(names, l.name(p.Person))
		}
		items = append(items, M{"kind": "relay", "artist": l.artistName(l.played[bestStart].artist), "people": names,
			"at": l.played[bestStart].StartedAt, "art": s.artOf(l.played[bestStart].track)})
	}

	// Echo: the same track a week later, within half an hour of the same time.
	var echo *ledgerPlay
	for i, a := range l.chosen {
		for _, b := range l.chosen[i+1:] {
			gap := b.StartedAt - a.StartedAt
			if gap > 7*86400+1800 {
				break
			}
			if a.song == b.song && gap >= 7*86400-1800 {
				echo = b
				break
			}
		}
		if echo != nil {
			break
		}
	}
	if echo != nil {
		items = append(items, M{"kind": "echo", "track": s.trackRef(echo), "at": echo.StartedAt})
	}
	if len(items) == 0 {
		return nil
	}
	score := 0.35 + float64(len(items))*0.15
	if jinxA != nil && jinxB.StartedAt-jinxA.StartedAt < 15*60 {
		score += 0.2
	}
	return &RecordCard{Score: score, Data: M{"items": items}}
}

func badgesCard(_ *Server, l *ledger) *RecordCard {
	badges := []M{}
	add := func(badge string, counts map[string]float64, minimum float64, value func(float64) M) {
		best, n := "", 0.0
		for id, c := range counts {
			if id != "" && (c > n || (c == n && id < best)) {
				best, n = id, c
			}
		}
		if n >= minimum {
			entry := M{"badge": badge, "name": l.name(best)}
			for k, v := range value(n) {
				entry[k] = v
			}
			badges = append(badges, entry)
		}
	}
	first, last := map[string]float64{}, map[string]float64{}
	byDay := map[string][]*ledgerPlay{}
	var dayOrder []string
	for _, p := range l.requests() {
		if byDay[p.day] == nil {
			dayOrder = append(dayOrder, p.day)
		}
		byDay[p.day] = append(byDay[p.day], p)
	}
	for _, day := range dayOrder {
		plays := byDay[day]
		first[plays[0].Person]++
		last[plays[len(plays)-1].Person]++
	}
	counts := func(kind string) map[string]float64 {
		out := map[string]float64{}
		for _, e := range l.events {
			if e.Kind == kind {
				out[e.Person]++
			}
		}
		return out
	}
	vibeSeconds := map[string]float64{}
	for _, p := range l.played {
		if p.Origin == "vibe" {
			vibeSeconds[p.VibeBy] += p.Listened
		}
	}
	add("early-bird", first, 2, func(n float64) M { return M{"count": n} })
	add("closing-time", last, 2, func(n float64) M { return M{"count": n} })
	add("skip-happy", counts("skip"), 5, func(n float64) M { return M{"count": n} })
	add("vibe-curator", vibeSeconds, 3600, func(n float64) M { return M{"seconds": math.Round(n)} })
	add("volume-dj", counts("volume"), 5, func(n float64) M { return M{"count": n} })
	likes := map[string]float64{}
	for _, like := range l.likes {
		likes[like.Person]++
	}
	add("big-heart", likes, 5, func(n float64) M { return M{"count": n} })
	if len(badges) < 3 {
		return nil
	}
	return &RecordCard{Score: 0.45 + float64(len(badges))*0.05, Data: M{"badges": badges}}
}

// ── Wrap ───────────────────────────────────────────────────────────────────

func wrapCard(s *Server, l *ledger) *RecordCard {
	data := M{"heard": math.Round(l.heard()), "tracks": len(l.played), "days": l.days,
		"from": l.from.Format("2006-01-02"), "to": l.to.AddDate(0, 0, -1).Format("2006-01-02")}
	if artists := tally(l.chosen, func(p *ledgerPlay) string { return p.artist }, nil); len(artists) > 0 {
		data["topArtist"] = l.artistName(artists[0].key)
	}
	if days := tally(l.played, func(p *ledgerPlay) string { return p.day }, nil); len(days) > 1 {
		data["busiestDay"] = days[0].key
	}
	vibes := tally(l.played, func(p *ledgerPlay) string {
		if p.Origin == "vibe" {
			return p.Vibe
		}
		return ""
	}, func(p *ledgerPlay) float64 { return p.Listened })
	if len(vibes) > 0 {
		data["topVibe"] = vibes[0].key
	}
	if picks := l.picks(); len(picks) > 0 {
		finished := countWhere(picks, func(p *ledgerPlay) bool { return p.Ending == "finished" })
		data["finished"] = float64(finished) / float64(len(picks))
	}
	arts := []string{}
	for _, a := range tally(l.chosen, func(p *ledgerPlay) string { return p.artist }, nil) {
		if art := s.artOf(a.first.track); art != "" && !containsString(arts, art) {
			arts = append(arts, art)
		}
		if len(arts) == 9 {
			break
		}
	}
	data["art"] = arts
	return &RecordCard{Score: 1, Data: data}
}
