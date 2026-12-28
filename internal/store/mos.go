package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/j000k3r/probeglass/internal/model"
)

// SaveMOSReport keeps what a MOS sensor read on its last probe, replacing the
// one before.
func (s *Store) SaveMOSReport(ctx context.Context, sensorID int64, r model.MOSReport) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO mos_reports (sensor_id, data) VALUES (?, ?)
		ON CONFLICT(sensor_id) DO UPDATE SET data = excluded.data`, sensorID, string(data))
	return err
}

// MOSReport returns the last report of a MOS sensor, and false when it has not
// read one yet.
func (s *Store) MOSReport(ctx context.Context, sensorID int64) (model.MOSReport, bool, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM mos_reports WHERE sensor_id = ?`, sensorID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return model.MOSReport{}, false, nil
	}
	if err != nil {
		return model.MOSReport{}, false, err
	}
	var r model.MOSReport
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return model.MOSReport{}, false, err
	}
	return r, true, nil
}
