package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The records an image writes about itself, build-info/<image>/build.json
// and build-info/<image>/settings.json at the top of its data directory.
// The format is described in the repository's README.md ("Build and settings
// records") and checked by build-info/check.sh. Everything here only reads.

// recordFormat: the format number this program knows. A record with another
// number is shown as the file is written.
const recordFormat = 1

const (
	buildFile    = "build.json"
	settingsFile = "settings.json"
)

// Setting: a setting with the image's own default beside it. A secret has
// neither value nor default, only whether it is set.
type Setting struct {
	Name    string  `json:"name"`
	Value   *string `json:"value,omitempty"`
	Default *string `json:"default,omitempty"`
	Effect  string  `json:"effect,omitempty"`
	Secret  bool    `json:"secret,omitempty"`
	Set     *bool   `json:"set,omitempty"`
}

// Changed: the value differs from the image's default.
func (s Setting) Changed() bool {
	return !s.Secret && s.Value != nil && s.Default != nil && *s.Value != *s.Default
}

type Option struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Component: a source built into or shipped by an image.
type Component struct {
	Name    string    `json:"name"`
	For     []string  `json:"for,omitempty"`
	Source  string    `json:"source,omitempty"`
	Version string    `json:"version,omitempty"`
	Commit  string    `json:"commit,omitempty"`
	Built   time.Time `json:"built,omitzero"`
	Patches []string  `json:"patches"`
	Options []Option  `json:"options"`
}

type BuiltBy struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Run        string `json:"run"`
}

// BuildRecord is build.json: what the image was built from.
type BuildRecord struct {
	Format     int         `json:"format"`
	Image      string      `json:"image"`
	BuiltBy    BuiltBy     `json:"built_by"`
	Components []Component `json:"components"`
	Settings   []Setting   `json:"settings,omitempty"`
}

// SettingsRecord is settings.json: what the container started with.
type SettingsRecord struct {
	Format   int       `json:"format"`
	Image    string    `json:"image"`
	Started  time.Time `json:"started"`
	Settings []Setting `json:"settings"`
}

// readRecord reads a record into v. state: "ok"; "missing"; "invalid" (not
// JSON, or a field of another type than the format says); "format" (a format
// number this program does not know).
func readRecord(path string, v any) string {
	b, err := readSmall(path)
	if err != nil {
		return "missing"
	}
	var head struct {
		Format *int `json:"format"`
	}
	if json.Unmarshal(b, &head) != nil || head.Format == nil {
		return "invalid"
	}
	if *head.Format != recordFormat {
		return "format"
	}
	if json.Unmarshal(b, v) != nil {
		return "invalid"
	}
	return "ok"
}

// cleanSettings makes sure a secret's value is never passed on, also when a
// writer put one in the file against the format.
func cleanSettings(ss []Setting) {
	for i := range ss {
		if ss[i].Secret {
			ss[i].Value, ss[i].Default = nil, nil
			if ss[i].Set == nil {
				f := false
				ss[i].Set = &f
			}
		}
	}
}

// hasSecretValue: the file has a value or a default beside a setting it marks
// as secret (or cannot be read at all). Such a file is not shown as written.
func hasSecretValue(b []byte) bool {
	var loose struct {
		Settings []map[string]json.RawMessage `json:"settings"`
	}
	if json.Unmarshal(b, &loose) != nil {
		// not JSON at all: cannot tell, and such a file is not shown
		return true
	}
	for _, s := range loose.Settings {
		if string(s["secret"]) != "true" {
			continue
		}
		if _, ok := s["value"]; ok {
			return true
		}
		if _, ok := s["default"]; ok {
			return true
		}
	}
	return false
}

// ImageInfo: build-info/<image>/ in one of the mounted data directories.
type ImageInfo struct {
	Image     string          `json:"image"`
	Where     string          `json:"where"`
	Build     *BuildRecord    `json:"build,omitempty"`
	Run       *SettingsRecord `json:"settings,omitempty"`
	Notes     []string        `json:"notes,omitempty"`
	Files     []InfoFile      `json:"files"`
	Published int             `json:"published_files"`
}

type InfoFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// recordNote says why a record file is not shown as a record.
func recordNote(name, state string) string {
	switch state {
	case "invalid":
		return name + " is not a record this ui can read (not JSON, or a field has another type than the format says)."
	case "format":
		return name + " has a format number this ui does not know; it is shown as written."
	}
	return ""
}

// buildInfo reads build-info/<image>/ of every directory given: the records
// where there are any, and the other small files as they are.
func buildInfo(dirs ...string) []ImageInfo {
	out := []ImageInfo{}
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		root := filepath.Join(dir, "build-info")
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			out = append(out, imageInfo(dir, filepath.Join(root, e.Name()), e.Name()))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Image < out[j].Image })
	return out
}

func imageInfo(where, dir, image string) ImageInfo {
	im := ImageInfo{Image: image, Where: where, Files: []InfoFile{}}
	raw := map[string]bool{} // record files to show as written

	var b BuildRecord
	switch st := readRecord(filepath.Join(dir, buildFile), &b); st {
	case "ok":
		cleanSettings(b.Settings)
		im.Build = &b
	case "missing":
	default:
		im.Notes = append(im.Notes, recordNote(buildFile, st))
		raw[buildFile] = st == "format"
	}
	var s SettingsRecord
	switch st := readRecord(filepath.Join(dir, settingsFile), &s); st {
	case "ok":
		cleanSettings(s.Settings)
		im.Run = &s
	case "missing":
	default:
		im.Notes = append(im.Notes, recordNote(settingsFile, st))
		raw[settingsFile] = st == "format"
	}

	files, _ := os.ReadDir(dir)
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		content, err := readSmall(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		switch {
		case name == "published-files":
			im.Published = strings.Count(string(content), "\n")
			continue
		case name == buildFile || name == settingsFile:
			if !raw[name] {
				continue
			}
			if hasSecretValue(content) {
				im.Notes = append(im.Notes, name+" is not shown: it has a value beside a secret.")
				continue
			}
		// headers and long lists are of little use on the page
		case strings.HasSuffix(name, ".h") || name == "files.sha256" || name == "autoexec.ipxe.embedded" || len(content) > 4096:
			continue
		}
		im.Files = append(im.Files, InfoFile{Name: name, Content: strings.TrimRight(string(content), "\n")})
	}
	return im
}

// webURL returns s when it is an http or https address, else "".
func webURL(s string) string {
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		return s
	}
	return ""
}

// commitURL: the page of a commit, for the sources whose address form is
// known (GitHub); "" for every other.
func commitURL(source, commit string) string {
	if commit == "" || commit == "unknown" || !strings.HasPrefix(source, "https://github.com/") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimRight(source, "/"), ".git") + "/commit/" + commit
}

// shortCommit: the first 12 digits of a commit id.
func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// modelNames: "rpi3" as "Pi 3" for the "for" column; other names as they are.
func modelNames(models []string) string {
	out := make([]string, 0, len(models))
	for _, m := range models {
		if n, ok := strings.CutPrefix(m, "rpi"); ok && n != "" {
			m = "Pi " + n
		}
		out = append(out, m)
	}
	return strings.Join(out, ", ")
}

// IsSet: a secret that has a value.
func (s Setting) IsSet() bool { return s.Set != nil && *s.Set }

// recordDirs: every directory whose build-info/ is read, in the order shown
// for images of the same name. Besides the top of each mounted data
// directory: Matchbox's assets (the proxmox stage writes into the directory
// it stages to) and the answer directory of the proxmox answer service.
func (p Paths) recordDirs() []string {
	out := []string{}
	add := func(base string, sub ...string) {
		if base == "" {
			return
		}
		out = append(out, filepath.Join(append([]string{base}, sub...)...))
	}
	add(p.TFTP)
	add(p.Matchbox)
	add(p.Matchbox, "assets")
	add(p.NFS)
	add(p.ISCSI)
	add(p.SMB)
	add(p.Proxmox)
	add(p.Proxmox, "answers")
	add(p.Log)
	add(p.Data)
	return out
}
