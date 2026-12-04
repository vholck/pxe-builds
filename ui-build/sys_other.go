//go:build !linux

package main

import "os"

func inodeOf(os.FileInfo) uint64             { return 0 }
func diskFree(string) (uint64, uint64, bool) { return 0, 0, false }
func dropPrivileges(int, int) error          { return nil }
