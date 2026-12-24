package jukebox

// How alike two people's taste is. Counting shared artists alone rewards the
// one act everybody plays and whoever asks for least, so a match weighs:
//
//   - artists both ask for, by how often each does and how few others do;
//   - genres, the same way, so two people into the same corner of music match
//     even with different acts;
//   - the very same songs, asked for or liked by both.
//
// Tastes are read from at least three months, since they outlast a range, and
// a match needs enough requests on both sides to mean anything.

import (
	"math"
	"sort"
	"strings"
)

const (
	tasteRequests = 12  // requests someone needs before their taste is compared
	likeWeight    = 1.5 // a like says as much as this many requests
)

type taste struct {
	id       string
	requests int
	artists  map[string]float64 // plays, and likes at likeWeight
	genres   map[string]float64
	songs    map[string]*ledgerPlay
	aw, gw   map[string]float64 // weighed against everyone's
}

type match struct {
	a, b    *taste
	score   float64
	artists []string // shared, the ones that say most first
	genre   string   // the shared genre that says most
	songs   []*ledgerPlay
}

func (l *ledger) allTastes() []*taste {
	byID := map[string]*taste{}
	var out []*taste
	of := func(id string) *taste {
		t := byID[id]
		if t == nil {
			t = &taste{id: id, artists: map[string]float64{}, genres: map[string]float64{}, songs: map[string]*ledgerPlay{}}
			byID[id] = t
			out = append(out, t)
		}
		return t
	}
	add := func(t *taste, p *ledgerPlay, weight float64) {
		if p.artist != "" {
			t.artists[p.artist] += weight
		}
		for _, g := range p.genres {
			t.genres[strings.ToLower(g)] += weight / float64(len(p.genres))
		}
		if t.songs[p.song] == nil {
			t.songs[p.song] = p
		}
	}
	byKey := map[string]*ledgerPlay{}
	for _, list := range [][]*ledgerPlay{l.tastes, l.chosen} {
		for _, p := range list {
			if byKey[p.key] == nil {
				byKey[p.key] = p
			}
		}
	}
	for _, p := range l.tastes {
		t := of(p.Person)
		t.requests++
		add(t, p, 1)
	}
	for _, like := range l.tasteLikes {
		if p := byKey[like.TrackKey]; p != nil && like.Person != "" {
			add(of(like.Person), p, likeWeight)
		}
	}
	weigh := func(pick func(*taste) map[string]float64, set func(*taste, map[string]float64)) {
		having := map[string]int{}
		for _, t := range out {
			for k := range pick(t) {
				having[k]++
			}
		}
		for _, t := range out {
			weights := map[string]float64{}
			for k, n := range pick(t) {
				weights[k] = math.Log1p(n) * math.Log(1+float64(len(out))/float64(having[k]))
			}
			set(t, weights)
		}
	}
	weigh(func(t *taste) map[string]float64 { return t.artists }, func(t *taste, w map[string]float64) { t.aw = w })
	weigh(func(t *taste) map[string]float64 { return t.genres }, func(t *taste, w map[string]float64) { t.gw = w })
	return out
}

// cosine is how closely two weighed tastes point the same way, 0..1, with
// what they share, the strongest first.
func cosine(a, b map[string]float64) (float64, []string) {
	var shared []string
	dot, na, nb := 0.0, 0.0, 0.0
	for _, v := range a {
		na += v * v
	}
	for _, v := range b {
		nb += v * v
	}
	for k, v := range a {
		if w := b[k]; w > 0 {
			dot += v * w
			shared = append(shared, k)
		}
	}
	if na == 0 || nb == 0 {
		return 0, nil
	}
	sort.Slice(shared, func(i, j int) bool {
		x, y := a[shared[i]]*b[shared[i]], a[shared[j]]*b[shared[j]]
		if x != y {
			return x > y
		}
		return shared[i] < shared[j]
	})
	return dot / math.Sqrt(na*nb), shared
}

// matchOf compares two people, or returns nil without enough to go on.
func matchOf(a, b *taste) *match {
	if a.requests < tasteRequests || b.requests < tasteRequests {
		return nil
	}
	artists, shared := cosine(a.aw, b.aw)
	genres, sharedGenres := cosine(a.gw, b.gw)
	m := &match{a: a, b: b, artists: shared}
	for song, p := range a.songs {
		if b.songs[song] != nil {
			m.songs = append(m.songs, p)
		}
	}
	sort.Slice(m.songs, func(i, j int) bool { return m.songs[i].StartedAt > m.songs[j].StartedAt })
	if len(sharedGenres) > 0 {
		m.genre = sharedGenres[0]
	}
	m.score = 0.5*artists + 0.25*genres + 0.25*math.Min(1, float64(len(m.songs))/5)
	// A few requests can match by luck.
	fewer := float64(min(a.requests, b.requests))
	m.score *= fewer / (fewer + 10)
	return m
}

func (m *match) enough() bool { return len(m.artists) >= 3 || len(m.songs) >= 2 }

// data is what a card shows of a match: `a` is the side it is told from.
func (s *Server) matchData(l *ledger, m *match) M {
	artists := []M{}
	art := map[string]string{}
	for _, p := range l.tastes {
		if art[p.artist] == "" {
			art[p.artist] = s.artOf(p.track)
		}
	}
	for _, key := range m.artists[:min(4, len(m.artists))] {
		artists = append(artists, M{"name": l.artistName(key), "art": art[key]})
	}
	data := M{"a": l.name(m.a.id), "b": l.name(m.b.id), "score": m.score, "shared": len(m.artists), "songs": len(m.songs),
		"onlyA": len(m.a.artists) - len(m.artists), "onlyB": len(m.b.artists) - len(m.artists), "artists": artists}
	if m.genre != "" {
		data["genre"] = l.genreName(m.genre)
	}
	if len(m.songs) > 0 {
		data["song"] = s.trackRef(m.songs[0])
	}
	return data
}

func (l *ledger) genreName(key string) string {
	for _, p := range l.tastes {
		for _, g := range p.genres {
			if strings.EqualFold(g, key) {
				return g
			}
		}
	}
	return key
}

func twinsCard(s *Server, l *ledger) *RecordCard {
	// Only people who took part in this stretch, however long their history.
	here := map[string]bool{}
	for _, p := range l.requests() {
		here[p.Person] = true
	}
	tastes := l.allTastes()
	var best, apart *match
	for i, a := range tastes {
		for _, b := range tastes[i+1:] {
			if !here[a.id] || !here[b.id] {
				continue
			}
			m := matchOf(a, b)
			if m == nil {
				continue
			}
			if m.enough() && (best == nil || m.score > best.score) {
				best = m
			}
			if len(m.artists) == 0 && len(m.songs) == 0 && a.requests >= 20 && b.requests >= 20 &&
				(apart == nil || a.requests+b.requests > apart.a.requests+apart.b.requests) {
				apart = m
			}
		}
	}
	// The viewer's own match is told in their chapter, not twice.
	if best == nil || best.a.id == l.viewer || best.b.id == l.viewer {
		return nil
	}
	data := s.matchData(l, best)
	if apart != nil {
		data["apart"] = M{"a": l.name(apart.a.id), "b": l.name(apart.b.id)}
	}
	return &RecordCard{Score: 0.5 + math.Min(0.4, best.score), Data: data}
}

// closest is the best match between any two people.
func (l *ledger) closest() *match {
	tastes := l.allTastes()
	var best *match
	for i, a := range tastes {
		for _, b := range tastes[i+1:] {
			if m := matchOf(a, b); m != nil && m.enough() && (best == nil || m.score > best.score) {
				best = m
			}
		}
	}
	return best
}

// myMatches are the viewer's matches, the closest first.
func (l *ledger) myMatches() []*match {
	tastes := l.allTastes()
	var me *taste
	for _, t := range tastes {
		if t.id == l.viewer {
			me = t
		}
	}
	if me == nil {
		return nil
	}
	var out []*match
	for _, t := range tastes {
		if t == me {
			continue
		}
		if m := matchOf(me, t); m != nil {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

func youTwinCard(s *Server, l *ledger) *RecordCard {
	matches := l.myMatches()
	if len(matches) == 0 || !matches[0].enough() {
		return nil
	}
	data := s.matchData(l, matches[0])
	if closest := l.closest(); closest != nil && closest.score <= matches[0].score {
		data["closest"] = true
	}
	if last := matches[len(matches)-1]; len(matches) > 2 && last.score < matches[0].score/2 {
		data["opposite"] = l.name(last.b.id)
	}
	return &RecordCard{Score: 0.8, Data: data}
}
