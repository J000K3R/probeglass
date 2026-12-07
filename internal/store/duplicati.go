package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/j000k3r/probeglass/internal/model"
)

// duplicatiKeepRuns is how many runs per job are kept. A daily job reaches it
// after a little more than a year.
const duplicatiKeepRuns = 400

// SaveDuplicati replaces a sensor's job list and adds the runs it has not seen.
func (s *Store) SaveDuplicati(ctx context.Context, sensorID int64, jobs []model.DuplicatiJob, runs []model.DuplicatiRun) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM duplicati_jobs WHERE sensor_id = ?`, sensorID); err != nil {
		return err
	}
	for _, j := range jobs {
		data, err := json.Marshal(j)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO duplicati_jobs (sensor_id, job_id, data) VALUES (?,?,?)`,
			sensorID, j.JobID, string(data)); err != nil {
			return err
		}
	}
	touched := map[string]bool{}
	for _, r := range runs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO duplicati_runs (sensor_id, job_id, log_id, started, finished, duration_sec, result,
			    examined_files, examined_size, added_files, modified_files, deleted_files,
			    uploaded_size, stored_size, versions, warnings, errors, messages)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(sensor_id, job_id, log_id) DO NOTHING`,
			sensorID, r.JobID, r.LogID, fmtTime(r.Started), fmtTime(r.Finished), r.DurationSec, r.Result,
			r.ExaminedFiles, r.ExaminedSize, r.AddedFiles, r.ModifiedFiles, r.DeletedFiles,
			r.UploadedSize, r.StoredSize, r.Versions, r.Warnings, r.Errors, messagesJSON(r.Messages)); err != nil {
			return err
		}
		touched[r.JobID] = true
	}
	for job := range touched {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM duplicati_runs WHERE sensor_id = ? AND job_id = ? AND log_id NOT IN (
			    SELECT log_id FROM duplicati_runs WHERE sensor_id = ? AND job_id = ?
			    ORDER BY started DESC LIMIT ?)`,
			sensorID, job, sensorID, job, duplicatiKeepRuns); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DuplicatiJobs returns what a sensor last read, in Duplicati's order of names.
func (s *Store) DuplicatiJobs(ctx context.Context, sensorID int64) ([]model.DuplicatiJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data FROM duplicati_jobs WHERE sensor_id = ?`, sensorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DuplicatiJob{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var j model.DuplicatiJob
		if err := json.Unmarshal([]byte(data), &j); err != nil {
			return nil, fmt.Errorf("duplicati job: %w", err)
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// DuplicatiRuns returns a sensor's runs, newest first, at most limit per job.
func (s *Store) DuplicatiRuns(ctx context.Context, sensorID int64, limit int) ([]model.DuplicatiRun, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT job_id, log_id, started, finished, duration_sec, result, examined_files, examined_size,
		       added_files, modified_files, deleted_files, uploaded_size, stored_size, versions, warnings, errors, messages
		FROM (SELECT *, ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY started DESC) AS n
		      FROM duplicati_runs WHERE sensor_id = ?)
		WHERE n <= ? ORDER BY job_id, started DESC`, sensorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DuplicatiRun{}
	for rows.Next() {
		var r model.DuplicatiRun
		var started, finished, messages string
		if err := rows.Scan(&r.JobID, &r.LogID, &started, &finished, &r.DurationSec, &r.Result,
			&r.ExaminedFiles, &r.ExaminedSize, &r.AddedFiles, &r.ModifiedFiles, &r.DeletedFiles,
			&r.UploadedSize, &r.StoredSize, &r.Versions, &r.Warnings, &r.Errors, &messages); err != nil {
			return nil, err
		}
		if messages != "" {
			_ = json.Unmarshal([]byte(messages), &r.Messages)
		}
		r.Started, r.Finished = parseTime(started), parseTime(finished)
		out = append(out, r)
	}
	return out, rows.Err()
}

func messagesJSON(m []model.DuplicatiMessage) string {
	if len(m) == 0 {
		return ""
	}
	buf, _ := json.Marshal(m)
	return string(buf)
}

// DuplicatiBeats is the card's view of each Duplicati sensor's jobs, keyed by
// sensor id, with at most runs results per job.
func (s *Store) DuplicatiBeats(ctx context.Context, sensorIDs []int64, runs int) (map[int64][]model.BackupJobBeat, error) {
	out := map[int64][]model.BackupJobBeat{}
	for _, id := range sensorIDs {
		jobs, err := s.DuplicatiJobs(ctx, id)
		if err != nil {
			return nil, err
		}
		if len(jobs) == 0 {
			continue
		}
		recent, err := s.DuplicatiRuns(ctx, id, runs)
		if err != nil {
			return nil, err
		}
		results := map[string][]string{}
		for _, r := range recent { // newest first
			results[r.JobID] = append([]string{r.Result}, results[r.JobID]...)
		}
		beats := make([]model.BackupJobBeat, 0, len(jobs))
		for _, j := range jobs {
			beats = append(beats, model.BackupJobBeat{
				Name: j.Name, State: j.State, Problem: j.Problem, LastFinished: j.LastFinished,
				Runs: append([]string{}, results[j.JobID]...),
			})
		}
		sort.SliceStable(beats, func(i, k int) bool { return strings.ToLower(beats[i].Name) < strings.ToLower(beats[k].Name) })
		out[id] = beats
	}
	return out, nil
}
