//go:build unix

package main

import (
	"os"
	"syscall"
)

func privateOwner(st os.FileInfo) bool {
	return installOwner(st) && st.Mode().Perm()&0077 == 0
}

// Executables may be readable by others, but must never be shared for writing.
func installOwner(st os.FileInfo) bool {
	meta, ok := st.Sys().(*syscall.Stat_t)
	return ok && meta.Uid == uint32(os.Geteuid()) && st.Mode().Perm()&0022 == 0 && (st.IsDir() || meta.Nlink == 1)
}

// The Unix link count is already part of privateOwner's stat check.
func singleLink(*os.File) bool { return true }
