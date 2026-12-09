package backupcrypt

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

const pass = "correct horse battery staple"

func TestSealAndOpen(t *testing.T) {
	plain := []byte(`{"format":"probeglass-backup","secret":"telegram-token"}`)
	sealed, err := Seal(plain, pass)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("telegram-token")) {
		t.Fatal("the sealed file contains the secret in the clear")
	}
	if !IsSealed(sealed) || IsSealed(plain) {
		t.Fatal("IsSealed does not tell the two apart")
	}
	got, err := Open(sealed, pass)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if _, err := Open(sealed, "wrong passphrase here"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("a wrong passphrase gave %v", err)
	}
	if _, err := Open(sealed, ""); !errors.Is(err, ErrNoPassphrase) {
		t.Errorf("no passphrase gave %v", err)
	}
}

// TestTheHeaderCannotBeChanged: lowering the cost in the header must not
// open the file.
func TestTheHeaderCannotBeChanged(t *testing.T) {
	sealed, _ := Seal([]byte("x"), pass)
	var e map[string]any
	_ = json.Unmarshal(sealed, &e)
	e["r"] = 4
	tampered, _ := json.Marshal(e)
	if _, err := Open(tampered, pass); err == nil {
		t.Fatal("a changed header still opened")
	}
}

func TestAShortPassphraseIsRefused(t *testing.T) {
	if _, err := Seal([]byte("x"), "short"); !errors.Is(err, ErrShortPassphrase) {
		t.Errorf("Seal with a short passphrase gave %v", err)
	}
}

func FuzzOpen(f *testing.F) {
	sealed, _ := Seal([]byte("seed"), pass)
	f.Add(sealed)
	f.Add([]byte(`{"format":"probeglass-backup-sealed","version":1,"kdf":"scrypt","n":1048576,"r":16,"p":4}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Open(data, pass)
	})
}
