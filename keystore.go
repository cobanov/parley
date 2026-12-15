package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
)

const keyService = "dev.cobanov.room.history"

var vaultError = errors.New("history key unavailable. Unlock the OS keyring or use ROOM_HISTORY=memory for a temporary session")

// Separate independent profiles on one account. Names contain no invite data.
func account(base string) string {
	dir := filepath.Dir(base)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return digest([]byte(filepath.Join(dir, filepath.Base(base))))
}

func historyKey(base string, create bool) ([]byte, error) {
	id := account(base)
	old, err := os.ReadFile(base + ".key")
	legacy := err == nil
	if legacy && len(old) != 32 || err != nil && !os.IsNotExist(err) {
		return nil, vaultError
	}
	stored, err := keyring.Get(keyService, id)
	if errors.Is(err, keyring.ErrNotFound) {
		if !legacy {
			if !create {
				return nil, vaultError
			}
			if _, err := os.Stat(base + ".log"); !os.IsNotExist(err) {
				return nil, vaultError
			}
			old = random(32)
		}
		if err := keyring.Set(keyService, id, b64.EncodeToString(old)); err != nil {
			return nil, vaultError
		}
		stored, err = keyring.Get(keyService, id)
		if err != nil || !equal(stored, b64.EncodeToString(old)) {
			return nil, vaultError
		}
	}
	if err != nil || !validKey(stored) {
		return nil, vaultError
	}
	// Never remove the legacy file before a successful read-back and comparison.
	if legacy {
		if !equal(stored, b64.EncodeToString(old)) {
			return nil, vaultError
		}
		if err := os.Remove(base + ".key"); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return b64.DecodeString(stored)
}

func deleteKey(base string) error {
	err := keyring.Delete(keyService, account(base))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return vaultError
	}
	if err = os.Remove(base + ".key"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
