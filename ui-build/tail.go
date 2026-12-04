package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

// TailState remembers how far a log file has been read. Saved in the ui's
// history file, so a restart goes on where it stopped.
type TailState struct {
	Inode  uint64    `json:"inode"`
	Offset int64     `json:"offset"`
	Head   string    `json:"head"`     // sha256 of the first HeadLen bytes
	HeadLn int       `json:"head_len"` // up to 256
	Year   yearState `json:"year"`     // dnsmasq only: year inference
}

const headMax = 256

// tailer reads complete new lines of <dir>/<name>, following both kinds of
// rotation:
//   - rename (dnsmasq's copy: the file is moved to <name>.1 and a new one
//     started): the rest of the old file is read from <name>.1 (same inode,
//     or same first bytes), then the new file from the start;
//   - copy and truncate (the Matchbox copy: <name> is copied to <name>.1 and
//     emptied, so it shrinks): the rest is read from <name>.1 when its first
//     bytes are those of the file read so far, then <name> from the start.
//
// Files are only opened for reading.
type tailer struct {
	dir, name string
	st        TailState
	maxRead   int64
	lastErr   string
}

// report logs a read error once (a log file this process may not read, for
// example), and its end.
func (t *tailer) report(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg != t.lastErr {
		if err != nil {
			log.Printf("[ui] reading %s: %v (make the log files readable by PUID, see README.md)", t.name, err)
		} else if t.lastErr != "" {
			log.Printf("[ui] reading %s again", t.name)
		}
		t.lastErr = msg
	}
}

type chunk struct {
	lines   []string
	modTime time.Time // of the file the lines come from
}

func fileHead(f *os.File, n int) (string, int) {
	buf := make([]byte, n)
	k, _ := io.ReadFull(f, buf)
	sum := sha256.Sum256(buf[:k])
	return hex.EncodeToString(sum[:]), k
}

func headOf(path string, n int) (string, int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, false
	}
	defer f.Close()
	h, k := fileHead(f, n)
	return h, k, true
}

// readFrom reads complete lines of path from off; returns the lines and the
// offset after the last complete line.
func readFrom(path string, off, max int64) ([]string, int64, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, off, time.Time{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, off, time.Time{}, err
	}
	if off > fi.Size() {
		off = fi.Size()
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, off, fi.ModTime(), err
	}
	data, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return nil, off, fi.ModTime(), err
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil, off, fi.ModTime(), nil
	}
	data = data[:end+1]
	var lines []string
	for _, l := range bytes.Split(data[:len(data)-1], []byte{'\n'}) {
		lines = append(lines, string(bytes.TrimRight(l, "\r")))
	}
	return lines, off + int64(len(data)), fi.ModTime(), nil
}

// poll returns the new lines, oldest first, in chunks per file. A missing
// file gives nothing.
func (t *tailer) poll() []chunk {
	if t.maxRead == 0 {
		t.maxRead = 64 << 20
	}
	cur := filepath.Join(t.dir, t.name)
	old := cur + ".1"
	fi, err := os.Stat(cur)
	if err != nil {
		return nil
	}
	ino := inodeOf(fi)
	var out []chunk
	readCur := func(from int64) {
		lines, off, mt, err := readFrom(cur, from, t.maxRead)
		t.report(err)
		if err == nil {
			if from == 0 || t.st.HeadLn < headMax {
				if h, n, ok := headOf(cur, headMax); ok {
					t.st.Head, t.st.HeadLn = h, n
				}
			}
			t.st.Offset = off
			t.st.Inode = ino
			if len(lines) > 0 {
				out = append(out, chunk{lines, mt})
			}
		}
	}
	// the rest of the file read before, now <name>.1
	restFromOld := func() {
		if t.st.Offset == 0 && t.st.HeadLn == 0 {
			return
		}
		ofi, err := os.Stat(old)
		if err != nil {
			return
		}
		same := t.st.Inode != 0 && inodeOf(ofi) == t.st.Inode
		if !same && t.st.HeadLn > 0 {
			if h, n, ok := headOf(old, t.st.HeadLn); ok && n == t.st.HeadLn && h == t.st.Head {
				same = true
			}
		}
		if same {
			lines, off, mt, err := readFrom(old, t.st.Offset, t.maxRead)
			t.report(err)
			if err == nil {
				// remembered, so that a failed read of the new file
				// (not yet readable) does not read these lines twice
				t.st.Offset = off
				if len(lines) > 0 {
					out = append(out, chunk{lines, mt})
				}
			}
		}
	}
	switch {
	case t.st.Offset == 0 && t.st.HeadLn == 0 && t.st.Inode == 0:
		// first read: the older file first, then the current one
		if _, err := os.Stat(old); err == nil {
			lines, _, mt, err := readFrom(old, 0, t.maxRead)
			if err == nil && len(lines) > 0 {
				out = append(out, chunk{lines, mt})
			}
		}
		readCur(0)
	case t.st.Inode != 0 && ino != 0 && ino != t.st.Inode:
		// renamed away, a new file in its place
		restFromOld()
		readCur(0)
	case fi.Size() < t.st.Offset:
		// truncated (copy and empty)
		restFromOld()
		readCur(0)
	default:
		// same file, or a new one that already grew past the old offset:
		// tell them apart by the first bytes
		if t.st.HeadLn > 0 {
			if h, n, ok := headOf(cur, t.st.HeadLn); ok && (n != t.st.HeadLn || h != t.st.Head) {
				restFromOld()
				readCur(0)
				return out
			}
		}
		readCur(t.st.Offset)
	}
	return out
}
