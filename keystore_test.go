package main

import (
	"errors"
	"github.com/zalando/go-keyring"
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	keyring.MockInit()
	os.Unsetenv("ROOM_HISTORY")
	os.Exit(m.Run())
}

func TestVaultMigration(t *testing.T) {
	base := filepath.Join(t.TempDir(), invitation(t).id)
	old := random(32)
	must(t, writePrivate(base+".key", old))
	must(t, writePrivate(base+".log", nil))
	keyring.MockInitWithError(errors.New("locked"))
	if err := migrateKey(base, old); err == nil {
		t.Fatal("accepted inaccessible vault")
	}
	if _, err := os.Stat(base + ".key"); err != nil {
		t.Fatal("legacy key lost")
	}
	keyring.MockInit()
	must(t, migrateKey(base, old))
	key, err := historyKey(base, false)
	must(t, err)
	if !equal(string(key), string(old)) {
		t.Fatal("wrong migrated key")
	}
	if _, err = os.Stat(base + ".key"); !os.IsNotExist(err) {
		t.Fatal("legacy key remains")
	}
	must(t, deleteKey(base))
	if _, err = historyKey(base, false); err == nil {
		t.Fatal("deleted key recovered")
	}

	if _, err = historyKey(base, true); err == nil {
		t.Fatal("recreated lost key")
	}
}

func TestMemoryOnly(t *testing.T) {
	t.Setenv("ROOM_HISTORY", "memory")
	dir := t.TempDir()
	j, _, err := history(dir, invitation(t).id, true)
	must(t, err)
	if j.file != nil {
		t.Fatal("persistent file")
	}
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) > 0 {
		t.Fatal("unexpected persistent state")
	}
}
