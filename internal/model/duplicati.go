package model

import "time"

// Duplicati job states, worst first. A job in one of the first three makes its
// sensor go down.
const (
	DuplicatiNever   = "never"   // the job has never finished a backup
	DuplicatiFailed  = "failed"  // its last run ended in an error
	DuplicatiOverdue = "overdue" // its last finished run is older than allowed
	DuplicatiWarning = "warning" // its last run finished with warnings
	DuplicatiOK      = "ok"
	DuplicatiManual  = "manual" // no schedule and no max_age, so age is not judged
)

// DuplicatiJob is what a Duplicati sensor last read about one backup job.
type DuplicatiJob struct {
	JobID        string     `json:"job_id"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
	Problem      string     `json:"problem,omitempty"`
	LastStarted  *time.Time `json:"last_started,omitempty"`
	LastFinished *time.Time `json:"last_finished,omitempty"`
	DurationSec  float64    `json:"duration_sec"`
	SourceSize   int64      `json:"source_size"`
	SourceFiles  int64      `json:"source_files"`
	StoredSize   int64      `json:"stored_size"`
	Versions     int64      `json:"versions"`
	Schedule     string     `json:"schedule,omitempty"` // Duplicati's repeat, such as 1D
	NextRun      *time.Time `json:"next_run,omitempty"`
	MaxAgeHours  float64    `json:"max_age_hours,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	LastErrorAt  *time.Time `json:"last_error_at,omitempty"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// DuplicatiRun is one finished backup run, read from the job's log.
type DuplicatiRun struct {
	JobID         string    `json:"job_id"`
	LogID         int64     `json:"log_id"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
	DurationSec   float64   `json:"duration_sec"`
	Result        string    `json:"result"` // Success, Warning, Error, Fatal
	ExaminedFiles int64     `json:"examined_files"`
	ExaminedSize  int64     `json:"examined_size"`
	AddedFiles    int64     `json:"added_files"`
	ModifiedFiles int64     `json:"modified_files"`
	DeletedFiles  int64     `json:"deleted_files"`
	UploadedSize  int64     `json:"uploaded_size"`
	StoredSize    int64     `json:"stored_size"`
	Versions      int64     `json:"versions"`
	Warnings      int64     `json:"warnings"`
	Errors        int64     `json:"errors"`
	// Messages are the run's errors and then its warnings, as Duplicati logged
	// them, at most ten of each.
	Messages []DuplicatiMessage `json:"messages,omitempty"`
}

// DuplicatiMessage is one warning or error of a run.
type DuplicatiMessage struct {
	Level string `json:"level"` // warning or error
	Text  string `json:"text"`
}

// BackupJobBeat is a Duplicati job as a dashboard card draws it: its state and
// the results of its last runs, oldest first.
type BackupJobBeat struct {
	Name         string     `json:"name"`
	State        string     `json:"state"`
	Problem      string     `json:"problem,omitempty"`
	LastFinished *time.Time `json:"last_finished,omitempty"`
	Runs         []string   `json:"runs"`
}
