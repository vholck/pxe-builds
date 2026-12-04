package main

import (
	"os"
	"syscall"
)

func inodeOf(fi os.FileInfo) uint64 {
	if s, ok := fi.Sys().(*syscall.Stat_t); ok {
		return s.Ino
	}
	return 0
}

// diskFree returns total and free bytes of the file system holding path.
// statfs only reads.
func diskFree(path string) (total, free uint64, ok bool) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, 0, false
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize), true
}

// dropPrivileges switches a process started as root to uid:gid.
func dropPrivileges(uid, gid int) error {
	if os.Getuid() != 0 || uid == 0 {
		return nil
	}
	if err := syscall.Setgroups([]int{}); err != nil {
		return err
	}
	if err := syscall.Setgid(gid); err != nil {
		return err
	}
	return syscall.Setuid(uid)
}
