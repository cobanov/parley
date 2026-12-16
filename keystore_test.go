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
	os.Unsetenv("PARLEY_HISTORY")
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
	must(t, deleteKey(base, false))
	if _, err = historyKey(base, false); err == nil {
		t.Fatal("deleted key recovered")
	}

	if _, err = historyKey(base, true); err == nil {
		t.Fatal("recreated lost key")
	}
}

func TestMemoryOnly(t *testing.T) {
	t.Setenv("PARLEY_HISTORY", "memory")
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

func TestParleyProfileCompatibility(t *testing.T) {
	parent := t.TempDir()
	old := filepath.Join(parent, "room")
	current := filepath.Join(parent, "parley")
	if profilePath(parent) != current {
		t.Fatal("wrong new profile")
	}
	must(t, os.Mkdir(old, 0700))
	id := invitation(t).id
	j, _, err := history(old, id, true)
	must(t, err)
	must(t, j.file.Close())
	if profilePath(parent) != old {
		t.Fatal("lost existing profile")
	}
	j, _, err = history(profilePath(parent), id, false)
	must(t, err)
	must(t, j.file.Close())
	must(t, os.Mkdir(current, 0700))
	if profilePath(parent) != current {
		t.Fatal("new profile must win when both exist")
	}
	t.Setenv("PARLEY_HOME", old)
	if dir, err := stateDir(); err != nil || account(filepath.Join(dir, id)) != account(filepath.Join(old, id)) {
		t.Fatal("existing vault account changed")
	}
}

func TestLegacySettingPriority(t *testing.T) {
	t.Setenv("ROOM_HOME", "legacy")
	t.Setenv("PARLEY_HOME", "new")
	if setting("HOME") != "new" {
		t.Fatal("PARLEY_HOME ignored")
	}
	t.Setenv("PARLEY_HOME", "")
	if setting("HOME") != "" {
		t.Fatal("explicitly empty value ignored")
	}
	must(t, os.Unsetenv("PARLEY_HOME"))
	if setting("HOME") != "legacy" {
		t.Fatal("legacy profile ignored")
	}
}
