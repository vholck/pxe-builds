package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Matchbox's groups and profiles, read from its data directory, and its rule
// for which group a request matches. The rule follows Matchbox's source
// (matchbox/storage/storagepb/group.go, matchbox/server/server.go,
// matchbox/http/parse.go, matchbox/storage/filestore.go):
//
//   - a group file is groups/<id>.json; a file that does not parse is
//     skipped (Matchbox logs it); a "mac" selector is normalised with Go's
//     net.ParseMAC (lower case, colons), a selector that does not parse
//     makes the group fail to load;
//   - the request's labels are its query parameters, the value of "mac"
//     normalised the same way (dropped when it does not parse); keys and the
//     other values are compared exactly, case included;
//   - a group matches when every selector key is in the labels with the same
//     value; a group without selectors matches every request (the default);
//   - groups are tried by number of selectors, most first; with the same
//     number, by the sorted "key=value" pairs joined by ",", the greatest
//     string first; the first match wins, even when its profile is missing
//     (then Matchbox answers 404 "No matching profile" and tries no other
//     group);
//   - the profile is profiles/<profile id>.json and needs an "id".

type Group struct {
	ID       string            `json:"id"`
	Name     string            `json:"name,omitempty"`
	Profile  string            `json:"profile"`
	Selector map[string]string `json:"selector,omitempty"`
	Metadata map[string]any    `json:"metadata,omitempty"`
	File     string            `json:"file"`
}

type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// templates Matchbox renders for the profile (ignition/, generic/, cloud/ in its data directory)
	IgnitionID string `json:"ignition_id,omitempty"`
	GenericID  string `json:"generic_id,omitempty"`
	CloudID    string `json:"cloud_id,omitempty"`
	Boot       struct {
		Kernel string   `json:"kernel"`
		Initrd []string `json:"initrd"`
		Args   []string `json:"args"`
	} `json:"boot"`
	File string `json:"file"`
}

type MatchboxData struct {
	State    string     `json:"state"` // present, empty, missing
	Groups   []*Group   `json:"groups"`
	Profiles []*Profile `json:"profiles"`
	Errors   []string   `json:"errors,omitempty"`
}

func loadMatchbox(dir string) MatchboxData {
	d := MatchboxData{State: dirState(dir)}
	if d.State == "missing" {
		return d
	}
	gents, _ := os.ReadDir(filepath.Join(dir, "groups"))
	for _, e := range gents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := readSmall(filepath.Join(dir, "groups", e.Name()))
		if err != nil {
			continue
		}
		g := &Group{}
		if err := json.Unmarshal(b, g); err != nil {
			d.Errors = append(d.Errors, "groups/"+e.Name()+": "+err.Error())
			continue
		}
		bad := false
		for k, v := range g.Selector {
			if strings.ToLower(k) == "mac" {
				hw, err := net.ParseMAC(v)
				if err != nil {
					d.Errors = append(d.Errors, "groups/"+e.Name()+": selector mac: "+err.Error())
					bad = true
					break
				}
				g.Selector[k] = hw.String()
			}
		}
		if bad {
			continue
		}
		g.File = "groups/" + e.Name()
		d.Groups = append(d.Groups, g)
	}
	pents, _ := os.ReadDir(filepath.Join(dir, "profiles"))
	for _, e := range pents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := readSmall(filepath.Join(dir, "profiles", e.Name()))
		if err != nil {
			continue
		}
		p := &Profile{}
		if err := json.Unmarshal(b, p); err != nil {
			d.Errors = append(d.Errors, "profiles/"+e.Name()+": "+err.Error())
			continue
		}
		p.File = "profiles/" + e.Name()
		d.Profiles = append(d.Profiles, p)
	}
	sort.Slice(d.Profiles, func(i, j int) bool { return d.Profiles[i].File < d.Profiles[j].File })
	return d
}

func (g *Group) selectorString() string {
	var reqs []string
	for k, v := range g.Selector {
		reqs = append(reqs, k+"="+v)
	}
	sort.Strings(reqs)
	return strings.Join(reqs, ",")
}

func (g *Group) matches(labels map[string]string) bool {
	for k, v := range g.Selector {
		lv, ok := labels[k]
		if !ok || lv != v {
			return false
		}
	}
	return true
}

// selectGroup returns the group Matchbox would choose for labels.
func (d *MatchboxData) selectGroup(labels map[string]string) *Group {
	gs := append([]*Group(nil), d.Groups...)
	sort.SliceStable(gs, func(i, j int) bool {
		if len(gs[i].Selector) != len(gs[j].Selector) {
			return len(gs[i].Selector) > len(gs[j].Selector)
		}
		return gs[i].selectorString() > gs[j].selectorString()
	})
	for _, g := range gs {
		if g.matches(labels) {
			return g
		}
	}
	return nil
}

// profile returns the profile with that id (file profiles/<id>.json, with a
// non-empty "id"), or nil.
func (d *MatchboxData) profile(id string) *Profile {
	if id == "" {
		return nil
	}
	for _, p := range d.Profiles {
		if p.File == "profiles/"+id+".json" && p.ID != "" {
			return p
		}
	}
	return nil
}

// normLabels normalises "mac" as Matchbox does.
func normLabels(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if strings.EqualFold(k, "mac") {
			if hw, err := net.ParseMAC(v); err == nil {
				out[k] = hw.String()
			}
			continue
		}
		out[k] = v
	}
	return out
}

// Preview is what Matchbox itself answers for a machine's labels.
type Preview struct {
	URL    string `json:"url"`
	Status int    `json:"status"`
	Body   string `json:"body,omitempty"`
	Error  string `json:"error,omitempty"`
}

// fetchPreview asks Matchbox for the iPXE script of these labels. It adds
// ui_preview=1, which this ui's Matchbox log reader skips, so a preview is
// never taken for a boot. A GET of /ipxe has no side effect in Matchbox.
func fetchPreview(base string, labels map[string]string) Preview {
	q := url.Values{}
	for k, v := range labels {
		if strings.EqualFold(k, "mac") {
			v = strings.ReplaceAll(v, ":", "-")
		}
		q.Set(k, v)
	}
	q.Set("ui_preview", "1")
	p := Preview{URL: base + "/ipxe?" + q.Encode()}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	p.Status = resp.StatusCode
	p.Body = string(b)
	return p
}

// ipxeVars substitutes the MAC variables iPXE would fill in, so that a root
// or disk named after the machine can be found; other variables stay.
func ipxeVars(s, mac string) string {
	hyp := macHyphen(mac)
	r := strings.NewReplacer(
		"${mac:hexhyp}", hyp, "${net0/mac:hexhyp}", hyp, "${netX/mac:hexhyp}", hyp,
		"${mac:hex}", mac, "${net0/mac:hex}", mac, "${netX/mac:hex}", mac,
		"${mac}", mac, "${net0/mac}", mac, "${netX/mac}", mac,
		"${mac:hexraw}", strings.ReplaceAll(mac, ":", ""),
	)
	return r.Replace(s)
}

var (
	nfsRootRE  = regexp.MustCompile(`nfsroot=[^:\s]*:(/[^,\s"]+)`)
	nfsURLRE   = regexp.MustCompile(`nfs://[^/\s]+(/[^\s"]+)`)
	nfsArgRE   = regexp.MustCompile(`[^\s:="]:(/r[ow]/[^,\s:"]+)`) // <server>:/ro/<root> in any other argument (root=, boot=NFS=)
	iscsiArgRE = regexp.MustCompile(`iscsi_target_name=\S*:([^\s:"]+)`)
	sanbootRE  = regexp.MustCompile(`(?:sanboot|sanhook)[^\n]*iscsi:[^\s]*:([^\s:]+)\s*(?:\|\||$|\n)`)
)

// Uses: the NFS roots and iSCSI disks a boot script or profile names.
type Uses struct {
	NFSRoots []string `json:"nfs_roots,omitempty"` // e.g. "rw/web1", "ro/debian-arm64"
	Disks    []string `json:"iscsi_disks,omitempty"`
}

func findUses(text, mac string) Uses {
	if mac != "" {
		text = ipxeVars(text, mac)
	}
	var u Uses
	seen := map[string]bool{}
	addRoot := func(p string) {
		p = strings.TrimPrefix(p, "/")
		parts := strings.SplitN(p, "/", 3)
		if len(parts) < 2 || (parts[0] != "rw" && parts[0] != "ro") {
			return
		}
		r := parts[0] + "/" + parts[1]
		if !seen[r] {
			seen[r] = true
			u.NFSRoots = append(u.NFSRoots, r)
		}
	}
	for _, m := range nfsRootRE.FindAllStringSubmatch(text, -1) {
		addRoot(m[1])
	}
	for _, m := range nfsURLRE.FindAllStringSubmatch(text, -1) {
		addRoot(m[1])
	}
	for _, m := range nfsArgRE.FindAllStringSubmatch(text, -1) {
		addRoot(m[1])
	}
	for _, re := range []*regexp.Regexp{iscsiArgRE, sanbootRE} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if !seen["d:"+m[1]] {
				seen["d:"+m[1]] = true
				u.Disks = append(u.Disks, m[1])
			}
		}
	}
	return u
}

func (p *Profile) text() string {
	return p.Boot.Kernel + "\n" + strings.Join(p.Boot.Initrd, "\n") + "\n" + strings.Join(p.Boot.Args, " ")
}
