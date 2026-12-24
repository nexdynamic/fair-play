package jukebox

// The viewer's own chapter: what they put on, when, how the room took it,
// how it compares with the stretch before, and who that makes them. Each card
// stands on enough of their own plays or isn't told.

import (
	"math"
	"sort"
	"strings"
	"time"
)

func heardOf(w *listener) float64 {
	sum := 0.0
	for _, p := range w.requests {
		sum += p.Listened
	}
	return sum
}

// me is the viewer among the people who requested, most heard first, with
// their place; nil when they requested nothing.
func (l *ledger) me() (*listener, int, []*listener) {
	people := l.listeners()
	sort.SliceStable(people, func(i, j int) bool { return heardOf(people[i]) > heardOf(people[j]) })
	for i, w := range people {
		if w.id == l.viewer {
			return w, i + 1, people
		}
	}
	return nil, 0, people
}

// heard are the listener's requests that were really heard.
func (w *listener) heard() []*ledgerPlay {
	var out []*ledgerPlay
	for _, p := range w.requests {
		if p.real() {
			out = append(out, p)
		}
	}
	return out
}

func (l *ledger) did(kind string) int {
	n := 0
	for _, e := range l.events {
		if e.Kind == kind && e.Person == l.viewer {
			n++
		}
	}
	return n
}

func (l *ledger) vibeSeconds(person string) float64 {
	sum := 0.0
	for _, p := range l.played {
		if p.Origin == "vibe" && p.VibeBy == person {
			sum += p.Listened
		}
	}
	return sum
}

func (l *ledger) likesBy(person string) int {
	n := 0
	for _, like := range l.likes {
		if like.Person == person {
			n++
		}
	}
	return n
}

func youCard(_ *Server, l *ledger) *RecordCard {
	me, rank, people := l.me()
	if me == nil {
		return nil
	}
	heard := heardOf(me)
	data := M{"name": l.name(me.id), "requests": len(me.requests), "heard": math.Round(heard),
		"share": heard / math.Max(1, l.heard()), "rank": rank, "of": len(people)}
	if rank > 1 {
		data["ahead"] = l.name(people[rank-2].id)
		data["behind"] = math.Round(heardOf(people[rank-2]) - heard)
	}
	return &RecordCard{Score: 1, Data: data}
}

// youQuietCard is for someone who asked for nothing but was around.
func youQuietCard(_ *Server, l *ledger) *RecordCard {
	if me, _, _ := l.me(); me != nil {
		return nil
	}
	likes, skips, volume, vibes := l.likesBy(l.viewer), l.did("skip"), l.did("volume"), math.Round(l.vibeSeconds(l.viewer))
	if likes+skips+volume == 0 && vibes == 0 {
		return nil
	}
	return &RecordCard{Score: 1, Data: M{"name": l.name(l.viewer), "likes": likes, "skips": skips, "volume": volume, "vibeSeconds": vibes}}
}

func youArtistCard(s *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil {
		return nil
	}
	artists := tally(me.heard(), func(p *ledgerPlay) string { return p.artist }, nil)
	if len(artists) < 2 || artists[0].n < 3 {
		return nil
	}
	top := artists[0]
	room := countWhere(l.chosen, func(p *ledgerPlay) bool { return p.artist == top.key })
	runners := []M{}
	for _, a := range artists[1:min(4, len(artists))] {
		runners = append(runners, M{"name": l.artistName(a.key), "plays": a.n})
	}
	return &RecordCard{Score: 0.95, Data: M{"name": l.artistName(top.key), "plays": top.n, "roomPlays": room,
		"art": s.artOf(top.first.track), "artists": len(artists), "runnersUp": runners}}
}

func youSongsCard(s *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil {
		return nil
	}
	songs := tally(me.heard(), func(p *ledgerPlay) string { return p.song }, nil)
	if len(songs) < 3 || songs[0].n < 2 {
		return nil
	}
	items := []M{}
	for _, t := range songs[:min(5, len(songs))] {
		items = append(items, M{"track": s.trackRef(t.first), "plays": t.n})
	}
	return &RecordCard{Score: 0.8, Data: M{"songs": items, "different": len(songs)}}
}

// genreShares splits plays between their genres; the shares add up to one.
func genreShares(plays []*ledgerPlay) (map[string]float64, map[string]string, int) {
	shares, names, tagged := map[string]float64{}, map[string]string{}, 0
	for _, p := range plays {
		if len(p.genres) == 0 {
			continue
		}
		tagged++
		for _, g := range p.genres {
			key := strings.ToLower(g)
			shares[key] += 1 / float64(len(p.genres))
			if names[key] == "" {
				names[key] = g
			}
		}
	}
	for key := range shares {
		shares[key] /= float64(tagged)
	}
	return shares, names, tagged
}

func youSoundCard(_ *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil {
		return nil
	}
	mine, names, tagged := genreShares(me.heard())
	if tagged < 8 || len(mine) < 3 {
		return nil
	}
	// Against everyone else's picks, not the room's: the room includes you.
	var others []*ledgerPlay
	for _, p := range l.chosen {
		if !(p.Origin == "request" && p.Person == me.id) {
			others = append(others, p)
		}
	}
	theirs, _, othersTagged := genreShares(others)
	keys := make([]string, 0, len(mine))
	for k := range mine {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if mine[keys[i]] != mine[keys[j]] {
			return mine[keys[i]] > mine[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts, rest := []M{}, 0.0
	signature, lift := "", 0.0
	for i, k := range keys {
		if i < 5 {
			parts = append(parts, M{"name": names[k], "share": mine[k]})
		} else {
			rest += mine[k]
		}
		// The genre that is most yours: a real part of what you play, and more yours than theirs.
		if ratio := mine[k] / math.Max(theirs[k], 0.01); othersTagged >= 10 && mine[k] >= 0.05 && mine[k]*float64(tagged) >= 3 && ratio > lift {
			signature, lift = k, ratio
		}
	}
	data := M{"parts": parts, "rest": rest, "genres": len(keys)}
	if signature != "" && lift >= 1.5 {
		data["signature"] = M{"name": names[signature], "times": math.Round(lift*10) / 10, "only": theirs[signature] == 0}
	}
	return &RecordCard{Score: 0.8, Data: data}
}

// logged are the plays logged as they happened, so at a time that can be trusted.
func logged(plays []*ledgerPlay) []*ledgerPlay {
	var out []*ledgerPlay
	for _, p := range plays {
		if !p.Estimated {
			out = append(out, p)
		}
	}
	return out
}

func youClockCard(_ *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil {
		return nil
	}
	mine := logged(me.requests)
	if len(mine) < 8 {
		return nil
	}
	hours, room := hourCounts(mine), hourCounts(logged(l.chosen))
	// One span for both, so the rows line up.
	all := make([]float64, 24)
	for h := range all {
		all[h] = hours[h] + room[h]
	}
	from, to := officeHours(all)
	peakOf := func(counts []float64) int {
		peak := from
		for h := from; h <= to; h++ {
			if counts[h] > counts[peak] {
				peak = h
			}
		}
		return peak
	}
	return &RecordCard{Score: 0.7, Data: M{"hours": hours[from : to+1], "room": room[from : to+1], "from": from,
		"peak": peakOf(hours), "peakPlays": hours[peakOf(hours)], "roomPeak": peakOf(room), "middle": medianHour(mine)}}
}

func medianHour(plays []*ledgerPlay) float64 {
	times := make([]float64, len(plays))
	for i, p := range plays {
		times[i] = float64(p.at.Hour()) + float64(p.at.Minute())/60
	}
	return median(times)
}

func youDaysCard(s *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil || l.days < 14 {
		return nil
	}
	byDay := map[string]int{}
	for _, p := range me.requests {
		byDay[p.day]++
	}
	if len(byDay) < 3 {
		return nil
	}
	best := sortedKeys(byDay)[0]
	// Working days in a row: a weekend off doesn't break it, a weekend in adds to it.
	streak, run := 0, 0
	counts := []int{}
	for i := 0; i < l.days; i++ {
		day := l.from.AddDate(0, 0, i)
		n := byDay[day.Format("2006-01-02")]
		counts = append(counts, n)
		if n > 0 {
			run++
			streak = max(streak, run)
		} else if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			run = 0
		}
	}
	if l.days > 31 { // a long stretch reads by the week
		weeks := make([]int, (l.days+6)/7)
		for i, n := range counts {
			weeks[i/7] += n
		}
		counts = weeks
	}
	first := me.requests[0]
	return &RecordCard{Score: 0.65, Data: M{"counts": counts, "weekly": l.days > 31, "active": len(byDay), "streak": streak,
		"offset": (int(l.from.Weekday()) + 6) % 7,
		"best":   best, "bestPlays": byDay[best], "first": s.trackRef(first), "firstAt": first.StartedAt}}
}

// finds are the artists the listener was the first ever to ask for, and how
// many others have asked for each since.
func (l *ledger) finds(person string) ([]*ledgerPlay, map[string]int) {
	if !l.history {
		return nil, nil
	}
	from := float64(l.from.Unix())
	first := map[string]*ledgerPlay{}
	others := map[string]map[string]bool{}
	for _, p := range l.chosen {
		if p.artist == "" || l.artistFirst[p.artist] < from {
			continue
		}
		if first[p.artist] == nil {
			first[p.artist] = p
		}
		if p.Origin == "request" && p.Person != "" && p.Person != first[p.artist].Person {
			if others[p.artist] == nil {
				others[p.artist] = map[string]bool{}
			}
			others[p.artist][p.Person] = true
		}
	}
	var out []*ledgerPlay
	caught := map[string]int{}
	for artist, p := range first {
		if p.Origin == "request" && p.Person == person {
			out = append(out, p)
			caught[artist] = len(others[artist])
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if caught[out[i].artist] != caught[out[j].artist] {
			return caught[out[i].artist] > caught[out[j].artist]
		}
		return out[i].StartedAt < out[j].StartedAt
	})
	return out, caught
}

func youFindsCard(s *Server, l *ledger) *RecordCard {
	finds, caught := l.finds(l.viewer)
	if len(finds) < 2 {
		return nil
	}
	arts := []string{}
	names := []string{}
	caughtOn := 0
	for _, p := range finds {
		if art := s.artOf(p.track); art != "" && len(arts) < 9 && !containsString(arts, art) {
			arts = append(arts, art)
		}
		if len(names) < 3 {
			names = append(names, l.artistName(p.artist))
		}
		if caught[p.artist] > 0 {
			caughtOn++
		}
	}
	data := M{"count": len(finds), "art": arts, "names": names, "caughtOn": caughtOn}
	if caughtOn > 0 {
		data["best"] = M{"name": l.artistName(finds[0].artist), "people": caught[finds[0].artist]}
	}
	return &RecordCard{Score: 0.7, Data: data}
}

// hearts are the likes other people gave tracks the person asked for.
func (l *ledger) hearts(person string) (total int, byTrack, byFan map[string]int) {
	byTrack, byFan = map[string]int{}, map[string]int{}
	mine := map[string]bool{}
	for _, p := range l.requests() {
		if p.Person == person {
			mine[p.key] = true
		}
	}
	for _, like := range l.likes {
		if mine[like.TrackKey] && like.Person != person {
			total++
			byTrack[like.TrackKey]++
			byFan[like.Person]++
		}
	}
	return total, byTrack, byFan
}

func youHeartsCard(s *Server, l *ledger) *RecordCard {
	total, byTrack, byFan := l.hearts(l.viewer)
	given := l.likesBy(l.viewer)
	if total == 0 {
		return nil
	}
	data := M{"hearts": total, "given": given}
	fan := sortedKeys(byFan)[0]
	data["fan"] = M{"name": l.name(fan), "hearts": byFan[fan]}
	items := []M{}
	for _, key := range sortedKeys(byTrack) {
		if len(items) == 3 {
			break
		}
		if track := s.trackByKey(l, key); track != nil {
			items = append(items, M{"track": track, "hearts": byTrack[key]})
		}
	}
	if len(items) == 0 {
		return nil
	}
	data["tracks"] = items
	return &RecordCard{Score: 0.75, Data: data}
}

func youSkipsCard(_ *Server, l *ledger) *RecordCard {
	me, _, _ := l.me()
	if me == nil {
		return nil
	}
	finishedShare := func(plays []*ledgerPlay) float64 {
		return float64(countWhere(plays, func(p *ledgerPlay) bool { return p.Ending == "finished" })) / math.Max(1, float64(len(plays)))
	}
	mine := logged(me.requests)
	var others []*ledgerPlay
	for _, p := range logged(l.requests()) {
		if p.Person != me.id {
			others = append(others, p)
		}
	}
	if len(mine) < 10 {
		return nil
	}
	data := M{"finished": finishedShare(mine), "requests": len(mine), "made": l.did("skip")}
	if len(others) >= 10 {
		data["others"] = finishedShare(others)
	}
	bySelf := 0
	critics := map[string]int{}
	for _, p := range mine {
		if p.Ending != "skipped" {
			continue
		}
		if p.EndedBy == me.id {
			bySelf++
		} else if p.EndedBy != "" {
			critics[p.EndedBy]++
		}
	}
	data["bySelf"] = bySelf
	if keys := sortedKeys(critics); len(keys) > 0 && critics[keys[0]] >= 2 {
		data["critic"] = M{"name": l.name(keys[0]), "skips": critics[keys[0]]}
	}
	return &RecordCard{Score: 0.6, Data: data}
}

func youChangeCard(_ *Server, l *ledger) *RecordCard {
	me, rank, _ := l.me()
	if me == nil || l.previous.comparable() == 0 {
		return nil
	}
	before := *l.previous
	before.viewer = l.viewer
	then, thenRank, _ := before.me()
	if then == nil || len(then.requests) < 5 || len(me.requests) < 5 {
		return nil
	}
	data := M{"requests": len(me.requests), "requestsBefore": len(then.requests),
		"heard": math.Round(heardOf(me)), "heardBefore": math.Round(heardOf(then)),
		"artists": len(me.artists), "artistsBefore": len(then.artists), "rank": rank, "rankBefore": thenRank}
	was, _ := then.topArtist()
	now, _ := me.topArtist()
	if was != "" && now != "" {
		data["topWas"], data["topNow"] = before.artistName(was), l.artistName(now)
	}
	return &RecordCard{Score: 0.65, Data: data}
}

// youPersonaCard says who all of it makes them: of several kinds of
// listener, the one they are most of, with the number that says so.
func youPersonaCard(_ *Server, l *ledger) *RecordCard {
	me, _, people := l.me()
	if me == nil || len(me.requests) < 8 {
		return nil
	}
	plays := me.heard()
	n := math.Max(1, float64(len(plays)))
	type trait struct {
		kind     string
		strength float64
		data     M
	}
	var traits []trait
	add := func(kind string, strength float64, data M) {
		if strength > 0 {
			traits = append(traits, trait{kind, math.Min(1, strength), data})
		}
	}
	artist, most := me.topArtist()
	add("explorer", (float64(len(me.artists))/float64(len(me.requests))-0.45)*2, M{"artists": len(me.artists), "requests": len(me.requests)})
	if most >= 5 {
		add("loyalist", (float64(most)/float64(len(me.requests))-0.12)*3.5, M{"artist": l.artistName(artist), "plays": most})
	}
	if songs := tally(plays, func(p *ledgerPlay) string { return p.song }, nil); len(songs) > 0 && songs[0].n >= 4 {
		add("looper", songs[0].n/n*3+0.2, M{"title": Str(songs[0].first.track, "title"), "plays": songs[0].n})
	}
	shares, names, tagged := genreShares(plays)
	if tagged >= 8 {
		best := ""
		for k, v := range shares {
			if best == "" || v > shares[best] || (v == shares[best] && k < best) {
				best = k
			}
		}
		add("specialist", (shares[best]-0.2)*2, M{"genre": names[best], "share": shares[best]})
	}
	_, caught := l.finds(me.id)
	followed := 0
	for _, c := range caught {
		if c > 0 {
			followed++
		}
	}
	if followed >= 3 {
		add("tastemaker", float64(followed)*0.15, M{"artists": followed})
	}
	if hearts, _, _ := l.hearts(me.id); hearts >= 3 && len(people) > 1 {
		add("crowd-pleaser", float64(hearts)/float64(len(me.requests))*2, M{"hearts": hearts})
	}
	if timed := logged(me.requests); len(timed) >= 8 {
		middle := medianHour(timed)
		add("early-bird", (11.5-middle)*0.4, M{"hour": middle})
		add("closer", (middle-14.5)*0.4, M{"hour": middle})
	}
	if vibes := l.vibeSeconds(me.id); vibes >= 3600 {
		add("curator", vibes/math.Max(1, heardOf(me)+vibes), M{"seconds": math.Round(vibes)})
	}
	sort.SliceStable(traits, func(i, j int) bool { return traits[i].strength > traits[j].strength })
	kind, data := "all-rounder", M{}
	if len(traits) > 0 && traits[0].strength >= 0.3 {
		kind, data = traits[0].kind, traits[0].data
		traits = traits[1:]
	}
	also := []M{}
	for _, t := range traits {
		if len(also) == 3 || t.strength < 0.15 {
			break
		}
		also = append(also, M{"kind": t.kind, "data": t.data})
	}
	return &RecordCard{Score: 0.99, Data: M{"name": l.name(me.id), "persona": kind, "why": data, "also": also,
		"requests": len(me.requests), "artists": len(me.artists)}}
}
