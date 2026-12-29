package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/j000k3r/probeglass/internal/backupcrypt"
	"github.com/j000k3r/probeglass/internal/backups"
	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// The backup history: scheduled and hand-made backups kept in <data>/backups.
//
// Admin routes, for the reason the download and the restore are: every file here
// carries every secret in the installation.

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	files, err := s.backups.List()
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not read the backup directory")
		return
	}
	cfg := s.backups.LoadConfig(ctx)
	body := map[string]any{
		"schedule": cfg,
		"status":   s.backups.Status(ctx),
		"files":    files,
		"dir":      s.backups.Dir(),
		"sealed":   s.store.Setting(ctx, model.SettingBackupPassphrase, "") != "",
	}
	if next, on := backups.Next(cfg, time.Now()); on {
		body["next"] = next.UTC()
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) handleSaveBackupSchedule(w http.ResponseWriter, r *http.Request) {
	var in backups.Config
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: %s", err.Error())
		return
	}
	if err := s.backups.SaveConfig(r.Context(), in); err != nil {
		writeError(w, http.StatusBadRequest, "%s", err.Error())
		return
	}
	s.handleListBackups(w, r)
}

// handleRunBackup writes a backup into the history now, with the scope and the
// history window the request names, or the schedule's when it names none.
func (s *Server) handleRunBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := s.backups.LoadConfig(ctx)
	if scope := r.URL.Query().Get("scope"); scope != "" {
		cfg.Scope = scope
	}
	if raw := r.URL.Query().Get("days"); raw != "" {
		days, err := parseBackupDays(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "%s", err.Error())
			return
		}
		cfg.Days = days
	}
	if cfg.Scope != store.BackupScopeConfig && cfg.Scope != store.BackupScopeHistory {
		writeError(w, http.StatusBadRequest, "scope must be %q or %q", store.BackupScopeConfig, store.BackupScopeHistory)
		return
	}
	entry, err := s.backups.Run(ctx, cfg, false, model.Version)
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not write the backup")
		return
	}
	s.log.Info("backup written to the history", "file", entry.Name, "bytes", entry.Size)
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	f, err := s.backups.Open(name)
	if errors.Is(err, backups.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such backup")
		return
	}
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not open the backup")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/json")
	// The name is one the backups package matched against its own pattern.
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if info, err := f.Stat(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	if _, err := io.Copy(w, f); err != nil {
		s.log.Warn("backup download interrupted", "file", name, "error", err)
	}
}

func (s *Server) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := s.backups.Delete(name)
	if errors.Is(err, backups.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such backup")
		return
	}
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not delete the backup")
		return
	}
	s.log.Info("backup deleted from the history", "file", name)
	w.WriteHeader(http.StatusNoContent)
}

// handleRestoreBackup restores a file from the history, exactly as if it had been
// uploaded: the same checks, the same safety copy, the same reloads afterwards.
func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	f, err := s.backups.Open(name)
	if errors.Is(err, backups.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such backup")
		return
	}
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not open the backup")
		return
	}
	defer f.Close()
	plain, ok := s.openUploadedBackup(w, r, io.LimitReader(f, maxSealedRestoreBytes+1))
	if !ok {
		return
	}

	result, err := s.store.Restore(ctx, bytes.NewReader(plain), store.RestoreOptions{})
	if err != nil {
		s.restoreFailed(w, err)
		return
	}
	s.log.Info("backup restored from the history", append([]any{
		"file", name,
		"safety_copy", result.SafetyCopy,
		"token_epoch_notice", result.TokenEpochNotice,
	}, countAttrs(result.Counts)...)...)
	s.afterRestore(ctx)

	writeJSON(w, http.StatusOK, map[string]any{
		"counts":             result.Counts,
		"safety_copy":        baseName(result.SafetyCopy),
		"token_epoch_notice": result.TokenEpochNotice,
		"selection_notice":   result.SelectionNotice,
	})
}

// handleSetBackupPassphrase answers PUT /api/backups/passphrase: from now on
// every backup this installation writes is sealed with it. The passphrase is
// never sent back.
func (s *Server) handleSetBackupPassphrase(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Passphrase string `json:"passphrase"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len([]rune(in.Passphrase)) < backupcrypt.MinPassphrase {
		writeError(w, http.StatusBadRequest, "%s", backupcrypt.ErrShortPassphrase.Error())
		return
	}
	if err := s.store.SetSetting(r.Context(), model.SettingBackupPassphrase, in.Passphrase); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not store the passphrase")
		return
	}
	s.log.Info("backups are sealed with a passphrase from now on")
	writeJSON(w, http.StatusOK, map[string]bool{"sealed": true})
}

// handleDeleteBackupPassphrase answers DELETE /api/backups/passphrase: new
// backups are plain again. Files already sealed stay sealed.
func (s *Server) handleDeleteBackupPassphrase(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSetting(r.Context(), model.SettingBackupPassphrase, ""); err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not remove the passphrase")
		return
	}
	s.log.Info("backups are no longer sealed")
	writeJSON(w, http.StatusOK, map[string]bool{"sealed": false})
}
