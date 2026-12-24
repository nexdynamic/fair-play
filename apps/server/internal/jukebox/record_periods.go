package jukebox

// Which Track Records there are: one for every month with enough music in it,
// and one for each year. A month or year in progress is offered as it stands
// (`complete` false); the finished ones are what the app announces.
//
// Reading a long stretch of the log takes a moment on a small computer, so
// ledgers are kept briefly and shared between viewers, and the summary of a
// finished year is kept for longer.

import (
	"math"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

const (
	ledgerKeep  = 5 * time.Minute
	ledgersKept = 4
	yearKeep    = 6 * time.Hour
	// A month with fewer picks than this isn't a story.
	periodPlays = 15
)

type ledgerKey struct{ from, to int64 }

type keptLedger struct {
	ledger *ledger
	at     time.Time
}

type keptYear struct {
	periods []M
	at      time.Time
	until   int64 // the end of the range it covers
}

// recordCache is guarded by the server's recordMu, which is held while a
// ledger loads: several people opening one story wait for one read of it.
type recordCache struct {
	ledgers map[ledgerKey]keptLedger
	years   map[int]keptYear
}

// ledger reads a range, or shares the copy read moments ago. The result is
// shared: never change it.
func (s *Server) ledger(from, to time.Time) (*ledger, error) {
	s.recordMu.Lock()
	defer s.recordMu.Unlock()
	return s.ledgerLocked(from, to)
}

func (s *Server) ledgerLocked(from, to time.Time) (*ledger, error) {
	now := s.Cfg.Now()
	key := ledgerKey{from.Unix(), to.Unix()}
	if s.records.ledgers == nil {
		s.records.ledgers = map[ledgerKey]keptLedger{}
	}
	oldest := key
	oldestAt := now
	for k, kept := range s.records.ledgers {
		if age := now.Sub(kept.at); age > ledgerKeep || age < 0 {
			delete(s.records.ledgers, k)
		} else if kept.at.Before(oldestAt) {
			oldest, oldestAt = k, kept.at
		}
	}
	if kept, ok := s.records.ledgers[key]; ok {
		return kept.ledger, nil
	}
	l, err := s.loadLedger(from, to)
	if err != nil {
		return nil, err
	}
	if len(s.records.ledgers) >= ledgersKept {
		delete(s.records.ledgers, oldest)
	}
	s.records.ledgers[key] = keptLedger{l, now}
	return l, nil
}

// recordPeriods serves GET /api/record/periods, newest first: each month,
// with its year ahead of it.
func (s *Server) recordPeriods(e *core.RequestEvent) (any, error) {
	if e.Auth == nil || e.Auth.Collection().Name != People {
		return nil, errJoinFirst
	}
	zone := s.Zone()
	now := s.Cfg.Now().In(zone)
	var first struct {
		At float64 `db:"at"`
	}
	if err := s.db().NewQuery(`SELECT coalesce(min(startedAt), 0) AS at FROM plays WHERE ending <> 'failed'`).One(&first); err != nil {
		return nil, err
	}
	periods := []M{}
	if first.At > 0 {
		s.recordMu.Lock()
		defer s.recordMu.Unlock()
		for year := now.Year(); year >= time.Unix(int64(first.At), 0).In(zone).Year(); year-- {
			found, err := s.yearPeriods(year, now)
			if err != nil {
				return nil, err
			}
			periods = append(periods, found...)
		}
	}
	return M{"today": now.Format("2006-01-02"), "periods": periods}, nil
}

// yearPeriods summarises a year and its months, newest first.
func (s *Server) yearPeriods(year int, now time.Time) ([]M, error) {
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, now.Location())
	end := from.AddDate(1, 0, 0)
	to := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	keep := ledgerKeep
	if !end.After(to) {
		to, keep = end, yearKeep
	}
	if kept, ok := s.records.years[year]; ok && kept.until == to.Unix() && now.Sub(kept.at) < keep {
		return kept.periods, nil
	}
	l, err := s.ledgerLocked(from, to)
	if err != nil {
		return nil, err
	}
	summary := func(kind, id string, from, end time.Time) M {
		last := end
		complete := !end.After(now)
		if !complete {
			last = to
		}
		var plays []*ledgerPlay
		heard := 0.0
		for _, p := range l.played {
			if !p.at.Before(from) && p.at.Before(end) {
				heard += p.Listened
			}
		}
		for _, p := range l.chosen {
			if !p.at.Before(from) && p.at.Before(end) {
				plays = append(plays, p)
			}
		}
		if len(plays) < periodPlays {
			return nil
		}
		artists := tally(plays, func(p *ledgerPlay) string { return p.artist }, nil)
		arts := []string{}
		for _, a := range artists {
			if art := s.artOf(a.first.track); art != "" && !containsString(arts, art) {
				arts = append(arts, art)
			}
			if len(arts) == 4 {
				break
			}
		}
		out := M{"id": id, "kind": kind, "from": from.Format("2006-01-02"), "to": last.AddDate(0, 0, -1).Format("2006-01-02"),
			"complete": complete, "heard": math.Round(heard), "art": arts}
		if len(artists) > 0 {
			out["topArtist"] = l.artistName(artists[0].key)
		}
		return out
	}
	var months []M
	for month := time.December; month >= time.January; month-- {
		start := time.Date(year, month, 1, 0, 0, 0, 0, now.Location())
		if start.After(now) {
			continue
		}
		if found := summary("month", start.Format("2006-01"), start, start.AddDate(0, 1, 0)); found != nil {
			months = append(months, found)
		}
	}
	periods := []M{}
	// One month is its own story; a year needs more than that.
	if len(months) >= 2 {
		if found := summary("year", from.Format("2006"), from, end); found != nil {
			periods = append(periods, found)
		}
	}
	periods = append(periods, months...)
	if s.records.years == nil {
		s.records.years = map[int]keptYear{}
	}
	s.records.years[year] = keptYear{periods, now, to.Unix()}
	return periods, nil
}
