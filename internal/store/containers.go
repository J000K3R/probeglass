package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/j000k3r/probeglass/internal/model"
)

// SaveContainerReport keeps what a container-update sensor found on its last
// check, replacing the one before.
func (s *Store) SaveContainerReport(ctx context.Context, sensorID int64, r model.ContainerReport) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO container_reports (sensor_id, data) VALUES (?, ?)
		ON CONFLICT(sensor_id) DO UPDATE SET data = excluded.data`, sensorID, string(data))
	return err
}

// ContainerReport returns the last report of a container-update sensor, and
// false when it has not checked yet.
func (s *Store) ContainerReport(ctx context.Context, sensorID int64) (model.ContainerReport, bool, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT data FROM container_reports WHERE sensor_id = ?`, sensorID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ContainerReport{}, false, nil
	}
	if err != nil {
		return model.ContainerReport{}, false, err
	}
	var r model.ContainerReport
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return model.ContainerReport{}, false, err
	}
	return r, true, nil
}
