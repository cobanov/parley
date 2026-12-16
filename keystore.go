package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
)

// Existing journals depend on this vault service and the original profile path.
const keyService = "dev.cobanov.room.history"

var vaultError = errors.New("history key unavailable. Unlock the OS keyring or use PARLEY_HISTORY=memory for a temporary session")

// Separate independent profiles on one account. Names contain no invite data.
func account(base string) string {
	dir := filepath.Dir(base)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return digest([]byte(filepath.Join(dir, filepath.Base(base))))
}

func legacyKey(base string) ([]byte, error) {
	b, err := readPrivate(base+".key", 32)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || len(b) != 32 {
		return nil, vaultError
	}
	return b, nil
}

// Never replace a missing key for a journal that already exists.
func historyKey(base string, create bool) ([]byte, error) {
	id := account(base)
	stored, err := keyring.Get(keyService, id)
	if errors.Is(err, keyring.ErrNotFound) && create {
		if _, err := os.Lstat(base + ".log"); !os.IsNotExist(err) {
			return nil, vaultError
		}
		key := random(32)
		if err := storeKey(id, key); err != nil {
			return nil, err
		}
		return key, nil
	}
	if err != nil || !validKey(stored) {
		return nil, vaultError
	}
	return b64.DecodeString(stored)
}

func storeKey(id string, key []byte) error {
	encoded := b64.EncodeToString(key)
	if keyring.Set(keyService, id, encoded) != nil {
		return vaultError
	}
	check, err := keyring.Get(keyService, id)
	if err != nil || !equal(check, encoded) {
		return vaultError
	}
	return nil
}

func migrateKey(base string, key []byte) error {
	st, err := privateStat(base + ".key")
	if err != nil {
		return err
	}
	old, err := legacyKey(base)
	if err != nil || !equal(string(old), string(key)) {
		return vaultError
	}
	id := account(base)
	stored, err := keyring.Get(keyService, id)
	if errors.Is(err, keyring.ErrNotFound) {
		if err := storeKey(id, key); err != nil {
			return err
		}
	} else if err != nil || !equal(stored, b64.EncodeToString(key)) {
		return vaultError
	}
	return removePrivate(base+".key", st)
}

func deleteKey(base string, retry bool) error {
	legacy, err := privateStat(base + ".key")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if legacy != nil && legacy.Size() != 32 {
		return unsafeState
	}
	err = keyring.Delete(keyService, account(base))
	if err != nil && (!errors.Is(err, keyring.ErrNotFound) || legacy == nil && !retry) {
		return vaultError
	}
	if legacy != nil {
		return removePrivate(base+".key", legacy)
	}
	return nil
}
