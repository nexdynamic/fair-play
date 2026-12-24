package jukebox

// Retention (docs/generalisation/hardening.md §17): history that names people
// is kept only as long as the retention.* settings say. 0 keeps it for good.
// Removal (identity) anonymises a person and keeps their history under their
// id; retention removes old history for everyone alike.

import (
	"context"
	"time"

	"github.com/nexdynamic/fair-play/internal/settings"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

const (
	retentionEvery = time.Hour
	retentionBatch = 500
	day            = 24 * time.Hour
)

// RetentionResult counts what a retention run deleted.
type RetentionResult struct {
	Plays      int `json:"plays"`
	PlayEvents int `json:"playEvents"`
	Requests   int `json:"requests"`
	Turns      int `json:"turns"`
	Likes      int `json:"likes"`
}

// runRetention applies retention now and then every hour until ctx ends.
func (s *Server) runRetention(ctx context.Context) {
	for {
		if _, err := s.ApplyRetention(); err != nil {
			s.App.Logger().Warn("retention", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retentionEvery):
		}
	}
}

// ApplyRetention deletes what is older than the retention settings allow.
func (s *Server) ApplyRetention() (RetentionResult, error) {
	var out RetentionResult
	now := s.Cfg.Now()
	cutoff := func(key string) (float64, bool) {
		days := s.Settings.Int(key)
		if days <= 0 {
			return 0, false
		}
		return float64(now.Add(-time.Duration(days)*day).UnixNano()) / 1e9, true
	}
	var err error
	if before, ok := cutoff(settings.RetentionPlays); ok {
		// An open play (still playing) is never cut short.
		if out.Plays, err = s.deleteOlder(Plays, dbx.And(dbx.NewExp("startedAt < {:before}", dbx.Params{"before": before}), dbx.NewExp("endedAt > 0"))); err != nil {
			return out, err
		}
		if out.PlayEvents, err = s.deleteOlder(PlayEvents, dbx.NewExp("at < {:before}", dbx.Params{"before": before})); err != nil {
			return out, err
		}
	}
	if before, ok := cutoff(settings.RetentionRequests); ok {
		// The running queue session keeps every request, however old.
		current := s.QueueSession()
		if out.Requests, err = s.deleteOlder(Requests, dbx.And(dbx.NewExp("created < {:before}", dbx.Params{"before": before}), dbx.Not(dbx.HashExp{"session": current}))); err != nil {
			return out, err
		}
		// Turns only matter while their session has requests.
		if out.Turns, err = s.deleteOlder(Turns, dbx.And(dbx.Not(dbx.HashExp{"session": current}),
			dbx.NewExp("session NOT IN (SELECT DISTINCT session FROM "+Requests+")"))); err != nil {
			return out, err
		}
	}
	if before, ok := cutoff(settings.RetentionLikes); ok {
		if _, err = s.deleteOlder("track_downvotes", dbx.NewExp("votedAt < {:before}", dbx.Params{"before": before})); err != nil {
			return out, err
		}
		if out.Likes, err = s.deleteOlder("track_likes", dbx.NewExp("votedAt < {:before}", dbx.Params{"before": before})); err != nil {
			return out, err
		}
	}
	if out != (RetentionResult{}) {
		s.App.Logger().Info("retention", "plays", out.Plays, "playEvents", out.PlayEvents, "requests", out.Requests, "turns", out.Turns, "likes", out.Likes)
	}
	return out, nil
}

// deleteOlder deletes the matching records in batches, each in a transaction,
// through PocketBase's record API, so hooks run (deleted likes reach live
// browsers that way).
func (s *Server) deleteOlder(collection string, where dbx.Expression) (int, error) {
	deleted := 0
	for {
		var records []*core.Record
		if err := s.App.RecordQuery(collection).Where(where).Limit(retentionBatch).All(&records); err != nil {
			return deleted, err
		}
		if len(records) == 0 {
			return deleted, nil
		}
		if err := s.App.RunInTransaction(func(tx core.App) error {
			for _, record := range records {
				if err := tx.Delete(record); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return deleted, err
		}
		deleted += len(records)
		if len(records) < retentionBatch {
			return deleted, nil
		}
	}
}

// applyLogRetention keeps PocketBase's log retention in step with
// retention.logs.
func (s *Server) applyLogRetention() error {
	if s.Cfg.ReadOnly {
		return nil
	}
	days := s.Settings.Int(settings.RetentionLogs)
	if s.App.Settings().Logs.MaxDays == days {
		return nil
	}
	updated, err := s.App.Settings().Clone()
	if err != nil {
		return err
	}
	updated.Logs.MaxDays = days
	return s.App.Save(updated)
}
