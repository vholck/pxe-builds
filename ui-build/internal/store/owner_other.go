//go:build !linux

package store

import "os"

func ownerUID(os.FileInfo) int { return -1 }
