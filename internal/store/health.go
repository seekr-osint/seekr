package store

import "context"

// Counts are the numbers the health and metrics endpoints report.
type Counts struct {
	People          int64
	Items           int64
	Monitors        int64
	MonitorsEnabled int64
	MonitorsFailing int64
	AlertsUnread    int64
	DBBytes         int64
}

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Counts returns the store's sizes and failure counts in one pass.
func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM people),
		(SELECT count(*) FROM items),
		(SELECT count(*) FROM monitors),
		(SELECT count(*) FROM monitors WHERE enabled = 1),
		(SELECT count(*) FROM monitors WHERE last_error <> ''),
		(SELECT count(*) FROM alerts WHERE read = 0),
		(SELECT page_count * page_size FROM pragma_page_count, pragma_page_size)`).Scan(
		&c.People, &c.Items, &c.Monitors, &c.MonitorsEnabled, &c.MonitorsFailing, &c.AlertsUnread, &c.DBBytes)
	return c, err
}
