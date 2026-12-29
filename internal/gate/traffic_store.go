package gate

import (
	"context"
	"maps"
	"slices"
	"strings"
)

// saveTraffic writes one application-hour snapshot atomically.
func (s Store) saveTraffic(ctx context.Context, batch trafficBatch) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for chunk := range slices.Chunk(slices.Collect(maps.Keys(batch)), 500) {
		args := make([]any, 0, 9*len(chunk))
		for _, k := range chunk {
			v := batch[k]
			args = append(args, k.Hour, k.AppID, k.RuleID, k.Kind, k.Path, v.Code, v.Name, v.Revision, v.Count)
		}
		values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?),", len(chunk)), ",")
		_, err := tx.ExecContext(ctx, `INSERT INTO gate_traffic_hourly
			(hour_start,app_id,rule_id,kind,path,app_code,rule_name,revision,hits)
			VALUES `+values+` ON DUPLICATE KEY UPDATE
				app_code=IF(VALUES(revision)>revision,VALUES(app_code),app_code),
				rule_name=IF(VALUES(revision)>revision,VALUES(rule_name),rule_name),
				revision=GREATEST(revision,VALUES(revision)),
				hits=GREATEST(hits,VALUES(hits))`, args...)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
