package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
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
