// Package backupcrypt seals a backup file with a passphrase.
//
// A backup holds every secret of the installation in the clear (SECURITY.md,
// "The backup file carries every secret in the clear"). Sealed, it can be
// copied to a NAS, a cloud drive or a USB stick without that copy being the
// keys to the house.
//
// The sealed file is still one JSON document, so it can be told apart from a
// plain backup by its first bytes and carried by every tool that carried the
// old files:
//
//	{"format":"probeglass-backup-sealed","version":1,"kdf":"scrypt",
//	 "n":32768,"r":8,"p":1,"salt":"…","nonce":"…","data":"…"}
//
// The key is derived from the passphrase with scrypt and a random salt, the
// backup is encrypted and authenticated with AES-256-GCM under a random nonce,
// and the header fields are bound to the ciphertext as additional data, so
// none of them can be changed without the file failing to open.
package backupcrypt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"

	"golang.org/x/crypto/scrypt"
)

// Format is the marker of a sealed backup.
const Format = "probeglass-backup-sealed"

// MinPassphrase is the shortest passphrase accepted for sealing.
const MinPassphrase = 12

// scrypt cost: about 32 MB and a fraction of a second, once per backup.
const (
	scryptN = 1 << 15
	scryptR = 8
	scryptP = 1
)

var (
	// ErrPassphrase means the passphrase does not open the file (or the file
	// was changed; GCM cannot tell the two apart, and should not).
	ErrPassphrase = errors.New("the passphrase does not open this backup")
	// ErrNoPassphrase means a sealed file arrived without a passphrase.
	ErrNoPassphrase = errors.New("this backup is encrypted; enter its passphrase")
	// ErrShortPassphrase is returned by Seal for a passphrase that is too short.
	ErrShortPassphrase = fmt.Errorf("a backup passphrase needs at least %d characters", MinPassphrase)
)

type envelope struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	KDF     string `json:"kdf"`
	N       int    `json:"n"`
	R       int    `json:"r"`
	P       int    `json:"p"`
	Salt    []byte `json:"salt"`
	Nonce   []byte `json:"nonce"`
	Data    []byte `json:"data"`
}

// aad is the header as the ciphertext is bound to it.
func (e envelope) aad() []byte {
	return fmt.Appendf(nil, "%s|%d|%s|%d|%d|%d|%x|%x", e.Format, e.Version, e.KDF, e.N, e.R, e.P, e.Salt, e.Nonce)
}

func (e envelope) gcm(passphrase string) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(passphrase), e.Salt, e.N, e.R, e.P, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts a backup.
func Seal(plain []byte, passphrase string) ([]byte, error) {
	if len([]rune(passphrase)) < MinPassphrase {
		return nil, ErrShortPassphrase
	}
	e := envelope{Format: Format, Version: 1, KDF: "scrypt", N: scryptN, R: scryptR, P: scryptP,
		Salt: make([]byte, 16), Nonce: make([]byte, 12)}
	if _, err := rand.Read(e.Salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(e.Nonce); err != nil {
		return nil, err
	}
	aead, err := e.gcm(passphrase)
	if err != nil {
		return nil, err
	}
	e.Data = aead.Seal(nil, e.Nonce, plain, e.aad())
	return json.Marshal(e)
}

// IsSealed reports whether data is a sealed backup, by its first bytes.
func IsSealed(data []byte) bool {
	head := data
	if len(head) > 64 {
		head = head[:64]
	}
	return bytes.Contains(head, []byte(`"format":"`+Format+`"`))
}

// Open decrypts a sealed backup.
func Open(sealed []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrNoPassphrase
	}
	var e envelope
	if err := json.Unmarshal(sealed, &e); err != nil {
		return nil, fmt.Errorf("not a sealed backup: %w", err)
	}
	if e.Format != Format || e.Version != 1 || e.KDF != "scrypt" {
		return nil, fmt.Errorf("unsupported sealed backup (format %q, version %d, kdf %q)", e.Format, e.Version, e.KDF)
	}
	// The cost comes from the file; bound it so a crafted file cannot ask for
	// gigabytes of memory.
	// scrypt needs 128·N·r bytes; 64 MB is twice what Seal asks for.
	if e.N < 1<<10 || e.N > 1<<17 || e.N&(e.N-1) != 0 || e.R < 1 || e.R > 16 ||
		e.N*e.R > 1<<19 || e.P < 1 || e.P > 4 || len(e.Salt) < 16 || len(e.Nonce) != 12 {
		return nil, errors.New("sealed backup with parameters out of range")
	}
	aead, err := e.gcm(passphrase)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, e.Nonce, e.Data, e.aad())
	if err != nil {
		return nil, ErrPassphrase
	}
	return plain, nil
}
