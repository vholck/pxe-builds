package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := Open(dir, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	// a temporary file left by an interrupted write is removed at open
	if err := os.WriteFile(filepath.Join(dir, ".tmp-x.json.123"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir, -1, -1); err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if err := s.Load("names.json", &v); !IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
	if err := s.Save("names.json", map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Load("names.json", &v); err != nil || v["a"] != "b" {
		t.Fatalf("%v %v", v, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "names.json" {
		t.Fatalf("directory holds %v", ents)
	}
	fi, _ := os.Stat(filepath.Join(dir, "names.json"))
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
	for _, bad := range []string{"", "../x.json", "sub/x.json", ".hidden"} {
		if err := s.Save(bad, 1); err == nil {
			t.Errorf("wrote %q", bad)
		}
	}
}

func TestSub(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := Open(dir, -1, -1)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := s.Sub("build-info/ui")
	if err != nil {
		t.Fatal(err)
	}
	if err := sub.Save("build.json", map[string]int{"format": 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "build-info", "ui", "build.json")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "..", "../x", "a/../b", "a//b", ".hidden", "a/.b", "/abs", `a\b`, "c:x"} {
		if _, err := s.Sub(bad); err == nil {
			t.Errorf("opened %q", bad)
		}
	}
}
