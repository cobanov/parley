package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gofrs/flock"
)

var unsafeState = errors.New("unsafe room state file — use a private profile with regular files")

// State paths are a single fixed name or validated room ID + suffix.
// Never follow a link, truncate on open, or silently adopt an existing file.
func privateStat(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !privateOwner(st) {
		return nil, unsafeState
	}
	return st, nil
}

func openPrivate(path string, flags int) (*os.File, error) {
	before, err := privateStat(path)
	if err != nil {
		if !os.IsNotExist(err) || flags&os.O_CREATE == 0 {
			return nil, err
		}
		flags |= os.O_EXCL
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Base(path), flags, 0600)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !privateOwner(after) || !singleLink(f) || before != nil && !os.SameFile(before, after) {
		f.Close()
		return nil, unsafeState
	}
	return f, nil
}

func readPrivate(path string, limit int64) ([]byte, error) {
	f, err := openPrivate(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, unsafeState
	}
	return b, err
}

func removePrivate(path string, expected os.FileInfo) error {
	if expected == nil {
		return unsafeState
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Base(path)
	st, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || !privateOwner(st) || !os.SameFile(st, expected) {
		return unsafeState
	}
	return root.Remove(name)
}

// Explicit PARLEY_* values, including empty ones, override legacy settings.
func setting(name string) string {
	if value, ok := os.LookupEnv("PARLEY_" + name); ok {
		return value
	}
	return os.Getenv("ROOM_" + name)
}

var badName = errors.New("use 1–16 letters, digits, dots, dashes or underscores, starting with a letter or digit")

// Only the answer to the prompt becomes a default. Explicit overrides stay local
// to this invocation. The active room lock serializes first use of the profile.
func displayName(dir, name string, ask func() (string, error)) (string, error) {
	if name == "" {
		name = setting("NAME")
	}
	path := filepath.Join(dir, "name")
	if name == "" {
		b, err := readPrivate(path, 64) // 16 UTF-8 runes at most.
		if os.IsNotExist(err) {
			name, err = ask()
			if err != nil {
				return "", err
			}
			if !validName(name) {
				return "", badName
			}
			return name, writePrivate(path, []byte(name))
		}
		if err != nil {
			return "", err
		}
		name = string(b)
	}
	if !validName(name) {
		return "", badName
	}
	return name, nil
}

// The vault account includes the absolute directory. Reuse existing profiles
// in place so an upgrade never needs to copy, rename or expose a history key.
func profilePath(parent string) string {
	current := filepath.Join(parent, "parley")
	if _, err := os.Lstat(current); os.IsNotExist(err) {
		legacy := filepath.Join(parent, "room")
		if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
			return legacy
		}
	}
	return current
}

func stateDir() (string, error) {
	dir := setting("HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		switch runtime.GOOS {
		case "windows":
			dir = profilePath(os.Getenv("LOCALAPPDATA"))
		case "darwin":
			dir = profilePath(filepath.Join(home, "Library", "Application Support"))
		default:
			dir = profilePath(filepath.Join(home, ".local", "state"))
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("PARLEY_HOME must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || !privateOwner(st) {
		return "", errors.New("use a private state directory (0700)")
	}
	return filepath.EvalSymlinks(dir)
}

func acquire(dir string) (*flock.Flock, error) {
	return lockFile(filepath.Join(dir, "active.lock"), "close the active room first or use another PARLEY_HOME")
}

func lockFile(path, busy string) (*flock.Flock, error) {
	before, err := privateStat(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f := flock.New(path)
	ok, err := f.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New(busy)
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !privateOwner(after) || before != nil && !os.SameFile(before, after) {
		f.Close()
		return nil, unsafeState
	}
	return f, nil
}

func writePrivate(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	created, err := f.Stat()
	if err == nil {
		_, err = f.Write(b)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		removePrivate(path, created)
	}
	return err
}
