package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func lines(chunks []chunk) []string {
	var out []string
	for _, c := range chunks {
		out = append(out, c.lines...)
	}
	return out
}

func TestTailPartialLineAndRestart(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", "a1\na2\npart")
	tl := &tailer{dir: d.paths.Log, name: "dnsmasq.log"}
	if got := lines(tl.poll()); !reflect.DeepEqual(got, []string{"a1", "a2"}) {
		t.Fatalf("first poll %v", got)
	}
	d.appendTo(t, "log/dnsmasq.log", "ial\na3\n")
	if got := lines(tl.poll()); !reflect.DeepEqual(got, []string{"partial", "a3"}) {
		t.Fatalf("second poll %v", got)
	}
	// a restart goes on from the saved state
	tl2 := &tailer{dir: d.paths.Log, name: "dnsmasq.log", st: tl.st}
	d.appendTo(t, "log/dnsmasq.log", "a4\n")
	if got := lines(tl2.poll()); !reflect.DeepEqual(got, []string{"a4"}) {
		t.Fatalf("after restart %v", got)
	}
}

// dnsmasq's copy: the file is renamed to .1 (dnsmasq may still write a last
// line to it) and a new file is started.
func TestTailRotationByRename(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", strings.Repeat("old line\n", 50))
	tl := &tailer{dir: d.paths.Log, name: "dnsmasq.log"}
	if n := len(lines(tl.poll())); n != 50 {
		t.Fatalf("read %d", n)
	}
	cur := filepath.Join(d.paths.Log, "dnsmasq.log")
	if err := os.Rename(cur, cur+".1"); err != nil {
		t.Fatal(err)
	}
	d.appendTo(t, "log/dnsmasq.log.1", "late old line\n")
	d.write(t, "log/dnsmasq.log", "new 1\nnew 2\n")
	got := lines(tl.poll())
	if !reflect.DeepEqual(got, []string{"late old line", "new 1", "new 2"}) {
		t.Fatalf("after rename %v", got)
	}
	d.appendTo(t, "log/dnsmasq.log", "new 3\n")
	if got := lines(tl.poll()); !reflect.DeepEqual(got, []string{"new 3"}) {
		t.Fatalf("after that %v", got)
	}
}

// The Matchbox copy: copied to .1 and emptied, so the file shrinks.
func TestTailRotationByTruncation(t *testing.T) {
	d := newDeployment(t)
	first := "time=\"2026-12-03T22:00:00Z\" level=info msg=\"one\"\n"
	d.write(t, "log/matchbox.log", first)
	tl := &tailer{dir: d.paths.Log, name: "matchbox.log"}
	if n := len(lines(tl.poll())); n != 1 {
		t.Fatalf("read %d", n)
	}
	d.appendTo(t, "log/matchbox.log", "unread before the copy\n")
	b, _ := os.ReadFile(filepath.Join(d.paths.Log, "matchbox.log"))
	d.write(t, "log/matchbox.log.1", string(b))
	d.write(t, "log/matchbox.log", "")
	d.appendTo(t, "log/matchbox.log", "after the copy\n")
	got := lines(tl.poll())
	if !reflect.DeepEqual(got, []string{"unread before the copy", "after the copy"}) {
		t.Fatalf("after truncation %v", got)
	}
	// a new file that grew past the old offset before the poll: told apart
	// by its first bytes
	d.write(t, "log/matchbox.log.1", "")
	d.write(t, "log/matchbox.log", strings.Repeat("x", 300)+"\nnext\n")
	got = lines(tl.poll())
	if len(got) != 2 || got[1] != "next" {
		t.Fatalf("regrown file %v", got)
	}
}

func TestTailFirstReadTakesOlderFileFirst(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log.1", "older\n")
	d.write(t, "log/dnsmasq.log", "newer\n")
	tl := &tailer{dir: d.paths.Log, name: "dnsmasq.log"}
	if got := lines(tl.poll()); !reflect.DeepEqual(got, []string{"older", "newer"}) {
		t.Fatalf("got %v", got)
	}
	tl2 := &tailer{dir: d.paths.Log, name: "missing.log"}
	if got := tl2.poll(); got != nil {
		t.Fatalf("missing file gave %v", got)
	}
}
