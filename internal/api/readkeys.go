package api

import (
	"errors"
	"net/http"

	"github.com/j000k3r/probeglass/internal/model"
	"github.com/j000k3r/probeglass/internal/store"
)

// Read-only keys: the credentials for things that only look. Making and revoking
// them is an administrator's decision about who may read the installation, so
// every route here is administrator-only, while the keys themselves are viewers
// that cannot write at all (see requireAuth).

func (s *Server) handleListReadKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.store.ReadKeys(r.Context())
	if err != nil {
		s.fail(w, err, http.StatusInternalServerError, "could not list the read-only keys")
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) handleCreateReadKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: %v", err)
		return
	}
	p, _ := principalOf(r)
	k, secret, err := s.store.CreateReadKey(r.Context(), in.Name, p.Name())
	switch {
	case errors.Is(err, store.ErrReadKeyExists):
		writeError(w, http.StatusConflict, "%v", err)
		return
	case errors.Is(err, store.ErrReadKeyName):
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	case err != nil:
		s.fail(w, err, http.StatusInternalServerError, "could not make the key")
		return
	}
	s.log.Info("read-only key created", "name", k.Name, "by", p.Name())
	// The only response that ever carries the key. It is not in the list, not in
	// a backup and not in the log.
	writeJSON(w, http.StatusCreated, struct {
		Key    model.ReadKey `json:"key"`
		Secret string        `json:"secret"`
	}{k, secret})
}

func (s *Server) handleDeleteReadKey(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.store.DeleteReadKey(r.Context(), id); err != nil {
		s.fail(w, err, statusForStoreError(err), "could not revoke the key")
		return
	}
	p, _ := principalOf(r)
	s.log.Info("read-only key revoked", "id", id, "by", p.Name())
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
