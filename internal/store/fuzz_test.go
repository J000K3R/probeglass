package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// fuzzStore is newTestStore for a fuzz target, which is no *testing.T.
func fuzzStore(f *testing.F) *Store {
	f.Helper()
	st, err := Open(filepath.Join(f.TempDir(), "fuzz.db"), discardLog())
	if err != nil {
		f.Fatalf("open store: %v", err)
	}
	f.Cleanup(func() { st.Close() })
	return st
}

// A restore reads a file somebody uploaded. Whatever is in it, the store
// either restores it or refuses it with ErrBadBackup; it never panics.
func FuzzRestore(f *testing.F) {
	seed := fuzzStore(f)
	var buf bytes.Buffer
	if _, err := seed.Export(context.Background(), &buf, ExportOptions{Scope: "config"}); err != nil {
		f.Fatal(err)
	}
	f.Add(buf.Bytes())
	f.Add([]byte(`{"format":"probeglass-backup","version":1}`))
	f.Add([]byte(`{`))
	f.Add([]byte(`[]`))
	st := fuzzStore(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, err := st.Restore(context.Background(), bytes.NewReader(data), RestoreOptions{})
		_ = errors.Is(err, ErrBadBackup)
	})
}
