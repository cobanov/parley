package main

import (
	"os"
	"syscall"
)

// Windows uses inherited profile ACLs, not Unix mode bits. Reject junctions
// and other reparse points even if the platform reports a normal file.
func privateOwner(st os.FileInfo) bool {
	info, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func installOwner(st os.FileInfo) bool { return privateOwner(st) }

// Win32FileAttributeData omits link count. Check the handle before allowing
// a journal to be opened for append or torn-tail recovery.
func singleLink(f *os.File) bool {
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}
