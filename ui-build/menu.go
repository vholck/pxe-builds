package main

import (
	"encoding/json"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The boot menu: an iPXE script that lists the systems this deployment can
// boot on the machine that asks, made at the moment it asks (README.md,
// "Boot menu").
//
// A system is in the menu when a Matchbox group offers it: a group whose only
// selector is "menu", with the facts the menu needs in metadata.menu:
//
//	{"id": "menu-debian", "name": "Debian 13, shared root", "profile": "debian-nfs-shared-aarch64",
//	 "selector": {"menu": "debian-nfs-shared-aarch64"},
//	 "metadata": {"menu": {"arch": ["arm64"], "models": ["rpi4"], "firmware": ["uboot"],
//	                       "section": "live", "erases_disk": false}}}
//
// An offer is listed for a machine only when it fits the machine and what its
// profile loads from this server is there. Every offer left out has its
// reasons, shown on the machine's page and as comments in the script.

// Values of metadata.menu.
var (
	menuArchs     = map[string]bool{"x86_64": true, "arm64": true}
	menuModels    = map[string]bool{"rpi3": true, "rpi4": true, "rpi5": true}
	menuFirmwares = map[string]bool{"bios": true, "uefi": true, "uboot": true}
)

// Sections of the menu. A group names one of the three kinds by its key in
// metadata.menu.section, and the menu prints the heading: what the entry does
// to the machine in front of the reader, the same words on every platform. Any
// other text is a heading of the deployment's own; no section is the plain
// heading.
var menuSectionHeadings = map[string]string{
	"live":      "Live systems (run from RAM or a shared root, nothing is kept)",
	"own":       "This machine's own system (kept on the server)",
	"installer": "Installers (they ask before they change a disk)",
}

// menuSectionRank: live systems, own systems, entries without a section, the
// deployment's own headings (by name), installers. Entries that erase a disk
// are listed after all of these, under menuErasesSection.
func menuSectionRank(section string) int {
	switch section {
	case menuSectionHeadings["live"]:
		return 0
	case menuSectionHeadings["own"]:
		return 1
	case menuDefaultSection:
		return 2
	case menuSectionHeadings["installer"]:
		return 4
	}
	return 3
}

const (
	menuDefaultSection = "Systems of this server"
	menuErasesSection  = "Installers that ERASE a disk (each asks for the word yes first)"
	menuTimeoutMS      = 30000
	// statusMaxAge: the nfs and iscsi services write their status file every
	// 30 s while they run.
	statusMaxAge = 2 * time.Minute
)

// menuMeta is metadata.menu of a group.
type menuMeta struct {
	Arch       []string `json:"arch"`
	Models     []string `json:"models"`
	Firmware   []string `json:"firmware"`
	Section    string   `json:"section"`
	ErasesDisk bool     `json:"erases_disk"`
}

// MenuTarget is the machine a menu is made for.
type MenuTarget struct {
	MAC      string `json:"mac,omitempty"`
	Arch     string `json:"arch,omitempty"`     // x86_64, arm64; empty: not known
	Pi       bool   `json:"raspberry_pi"`       // a Raspberry Pi (the platform seen at its boot, or its MAC prefix)
	Model    string `json:"model,omitempty"`    // rpi3, rpi4, rpi5; empty: not a Pi, or not known
	Firmware string `json:"firmware,omitempty"` // bios, uefi, uboot; empty: not known
	From     string `json:"known_from"`
}

// Describe says in words what is known about the machine.
func (t MenuTarget) Describe() string {
	if t.Arch == "" {
		return "architecture not known"
	}
	s := t.Arch
	if t.Pi {
		s += ", Raspberry Pi"
		if t.Model != "" {
			s += " " + strings.TrimPrefix(t.Model, "rpi")
		} else {
			s += " (model not known)"
		}
	}
	if t.Firmware != "" {
		s += ", " + t.Firmware
	} else {
		s += ", firmware not known"
	}
	return s
}

// buildarch: what this machine's iPXE sends to Matchbox as "arch".
func (t MenuTarget) buildarch() string {
	switch {
	case t.Arch == "arm64":
		return "arm64"
	case t.Arch == "x86_64" && t.Firmware == "bios":
		return "i386"
	case t.Arch == "x86_64":
		return "x86_64"
	}
	return ""
}

// menuTarget works out whom the menu is for. What iPXE says about itself in
// the request (arch=${buildarch}, platform=${platform}) decides the
// architecture and a PC's firmware: it is the machine as it runs now. The Pi
// model and a Pi's firmware cannot be told by iPXE; they come from the boot
// the ui saw (the firmware files the Pi loaded). model= and firmware= in the
// request fill in what is still not known (for a request made by hand).
func menuTarget(m *Machine, mac string, q url.Values) MenuTarget {
	t := MenuTarget{MAC: mac}
	var rec MenuTarget
	if m != nil {
		switch m.Platform {
		case PfX86BIOS:
			rec.Arch, rec.Firmware = "x86_64", "bios"
		case PfX86UEFI:
			rec.Arch, rec.Firmware = "x86_64", "uefi"
		case PfARM64:
			rec.Arch, rec.Firmware = "arm64", "uefi"
		case PfPi:
			rec.Arch, rec.Pi = "arm64", true
			// a model only guessed from a file name is not used: an entry for
			// another model would be offered and the right ones left out
			if modelFromFirmware(m.PiModel, m.ModelBy) {
				rec.Model = "rpi" + m.PiModel
			}
			switch m.Firmware {
			case FwUBoot:
				rec.Firmware = "uboot"
			case FwUEFI:
				rec.Firmware = "uefi"
			}
		}
	}
	var from []string
	switch a := q.Get("arch"); a {
	case "":
		t = rec
		t.MAC = mac
		if rec.Arch != "" {
			from = append(from, "the boots this instance saw")
		}
	case "i386", "x86_64":
		// a BIOS iPXE is a 32-bit program on a 64-bit machine
		t.Arch = "x86_64"
		from = append(from, "arch="+a+" in the request")
	case "arm64":
		t.Arch = "arm64"
		from = append(from, "arch="+a+" in the request")
	default:
		from = append(from, "arch="+a+" in the request, which no offer can name")
	}
	if q.Get("arch") != "" && t.Arch != "" {
		if t.Arch == "x86_64" {
			switch q.Get("platform") {
			case "pcbios":
				t.Firmware = "bios"
			case "efi":
				t.Firmware = "uefi"
			}
			if t.Firmware == "" && q.Get("arch") == "i386" && rec.Arch != "x86_64" {
				t.Firmware = "bios" // this deployment's 32-bit iPXE is the BIOS one
			}
		}
		if rec.Arch == t.Arch {
			// the same kind of machine as in the boots seen: take the rest from them
			t.Pi, t.Model = rec.Pi, rec.Model
			if t.Firmware == "" {
				t.Firmware = rec.Firmware
			}
			if rec.Pi || t.Firmware == rec.Firmware {
				from = append(from, "the boots this instance saw")
			}
		}
	}
	if t.Arch == "arm64" && !t.Pi && rec.Arch != "arm64" && isPiMAC(mac) {
		t.Pi = true
		from = append(from, "its MAC prefix (a Raspberry Pi)")
	}
	if t.Arch == "arm64" && !t.Pi && t.Firmware == "" {
		t.Firmware = "uefi" // iPXE on arm64 that is not a Pi runs under UEFI
	}
	if v := q.Get("model"); v != "" && t.Model == "" && menuModels[v] && t.Arch == "arm64" {
		t.Pi, t.Model = true, v
		from = append(from, "model="+v+" in the request")
	}
	if v := q.Get("firmware"); v != "" && t.Firmware == "" && menuFirmwares[v] {
		t.Firmware = v
		from = append(from, "firmware="+v+" in the request")
	}
	if len(from) == 0 {
		from = append(from, "nothing: this instance has not seen the machine boot and the request names no arch")
	}
	t.From = strings.Join(from, "; ")
	return t
}

// MenuOffer is one group that offers a system, and whether this machine gets it.
type MenuOffer struct {
	ID      string   `json:"id"` // the value of the group's "menu" selector
	Group   string   `json:"group"`
	File    string   `json:"file"`
	Name    string   `json:"name"`
	Profile string   `json:"profile"`
	Section string   `json:"section"`
	Erases  bool     `json:"erases_disk"`
	Fits    string   `json:"fits"`
	Offered bool     `json:"offered"`
	Reasons []string `json:"not_offered_because,omitempty"`
}

// MenuView is the menu of one machine: every offer of the deployment, with
// the reasons of those left out.
type MenuView struct {
	Enabled bool        `json:"menu_enabled"`
	Target  MenuTarget  `json:"machine"`
	Offers  []MenuOffer `json:"offers"`
	Notes   []string    `json:"notes,omitempty"`
	URL     string      `json:"script_url,omitempty"`
}

// menuSources is what the offers are checked against.
type menuSources struct {
	paths      Paths
	mb         *MatchboxData
	matchboxOn bool
	nfsState   string
	nfs        NFSStatus
	iscsiState string
	iscsi      ISCSIStatus
	now        time.Time
}

func (a *App) menuSources(mb *MatchboxData) *menuSources {
	s := &menuSources{paths: a.cfg.Paths, mb: mb, matchboxOn: a.matchboxOn(), now: a.now()}
	s.nfsState = readStatus(s.paths.NFS, &s.nfs)
	s.iscsiState = readStatus(s.paths.ISCSI, &s.iscsi)
	return s
}

var (
	// an address ends at white space or a quote: a kernel argument may be in
	// single quotes (Alpine's init needs that for an address with "&")
	assetURLRE    = regexp.MustCompile(`http://\$\{next-server\}:8080/assets/([^\s"'?]+)`)
	tftpURLRE     = regexp.MustCompile(`tftp://\$\{next-server\}/([^\s"'?]+)`)
	templateURLRE = regexp.MustCompile(`http://\$\{next-server\}:8080/(ignition|generic|cloud|metadata)\?([^\s"']+)`)
	// what a menu selector may hold: the value goes into the script as it is
	menuIDRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

func inList(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// fitsText: whom an offer is for, in words.
func (mm menuMeta) fitsText() string {
	if len(mm.Arch) == 0 {
		return "no architecture given"
	}
	s := strings.Join(mm.Arch, ", ")
	if len(mm.Models) > 0 {
		s += "; only " + strings.Join(mm.Models, ", ")
	}
	if len(mm.Firmware) > 0 {
		s += "; only under " + strings.Join(mm.Firmware, ", ")
	}
	return s
}

// offers lists every group with a "menu" selector and decides each for t.
// known are labels the machine is known to send (its last request to
// Matchbox), used to check that Matchbox would answer the entry with the
// offer's own group.
func (s *menuSources) offers(t MenuTarget, known map[string]string) []MenuOffer {
	out := []MenuOffer{}
	for _, g := range s.mb.Groups {
		id, ok := g.Selector["menu"]
		if !ok {
			continue
		}
		o := MenuOffer{ID: id, Group: g.ID, File: g.File, Name: g.Name, Profile: g.Profile}
		no := func(r string) { o.Reasons = append(o.Reasons, r) }
		var mm menuMeta
		if raw, ok := g.Metadata["menu"]; ok {
			b, _ := json.Marshal(raw)
			if err := json.Unmarshal(b, &mm); err != nil {
				no("metadata.menu of the group could not be read (" + err.Error() + ")")
				mm = menuMeta{}
			}
		}
		o.Section, o.Erases, o.Fits = mm.Section, mm.ErasesDisk, mm.fitsText()
		if h, ok := menuSectionHeadings[o.Section]; ok {
			o.Section = h
		} else if o.Section == "" {
			o.Section = menuDefaultSection
		}
		p := s.mb.profile(g.Profile)
		if o.Name == "" && p != nil {
			o.Name = p.Name
		}
		if o.Name == "" {
			o.Name = g.ID
		}

		// the group itself
		idOK := menuIDRE.MatchString(id)
		if !idOK {
			no("the menu selector's value must be 1 to 64 letters, digits, dots, hyphens or underscores")
		}
		if len(g.Selector) != 1 {
			no("the group has other selectors beside menu (" + g.selectorString() + "): an offer has only menu, so that it never answers a machine's own request")
		}
		if len(mm.Arch) == 0 {
			no("no architecture: metadata.menu.arch must name x86_64, arm64 or both (never guessed)")
		}
		valid := true
		for _, v := range mm.Arch {
			if !menuArchs[v] {
				no("metadata.menu.arch has " + v + ", which is not x86_64 or arm64")
				valid = false
			}
		}
		for _, v := range mm.Models {
			if !menuModels[v] {
				no("metadata.menu.models has " + v + ", which is not rpi3, rpi4 or rpi5")
				valid = false
			}
		}
		for _, v := range mm.Firmware {
			if !menuFirmwares[v] {
				no("metadata.menu.firmware has " + v + ", which is not bios, uefi or uboot")
				valid = false
			}
		}

		// fits the machine
		before := len(o.Reasons)
		if len(mm.Arch) > 0 && valid {
			switch {
			case t.Arch == "":
				no("this machine's architecture is not known")
			case !inList(mm.Arch, t.Arch):
				no("wrong architecture: for " + strings.Join(mm.Arch, ", ") + ", this machine is " + t.Arch)
			default:
				if len(mm.Models) > 0 {
					switch {
					case !t.Pi:
						no("only for Raspberry Pi " + strings.Join(mm.Models, ", ") + "; this machine is not a Raspberry Pi")
					case t.Model == "":
						no("only for " + strings.Join(mm.Models, ", ") + "; this Pi's model is not known (it is read from the firmware files a Pi loads when it boots)")
					case !inList(mm.Models, t.Model):
						no("wrong model: for " + strings.Join(mm.Models, ", ") + ", this machine is " + t.Model)
					}
				}
				if len(mm.Firmware) > 0 {
					switch {
					case t.Firmware == "":
						no("only under " + strings.Join(mm.Firmware, ", ") + "; this machine's firmware is not known")
					case !inList(mm.Firmware, t.Firmware):
						no("wrong firmware: for " + strings.Join(mm.Firmware, ", ") + ", this machine runs " + t.Firmware)
					}
				}
			}
		}

		// can boot now; not looked at for an offer that is for other machines
		switch {
		case len(o.Reasons) > before:
		case !s.matchboxOn:
			no("Matchbox is off")
		case p == nil:
			no("profile " + g.Profile + " is missing (no profiles/" + g.Profile + ".json with an id)")
		default:
			for _, r := range s.missing(p, t.MAC) {
				no(r)
			}
			if len(g.Selector) == 1 && idOK {
				labels := map[string]string{"menu": id}
				for _, k := range []string{"uuid", "serial", "hostname", "domain"} {
					if v := known[k]; v != "" {
						labels[k] = v
					}
				}
				if ar := t.buildarch(); ar != "" {
					labels["arch"] = ar
				}
				if t.MAC != "" {
					labels["hwaddr"] = macHyphen(t.MAC)
				}
				if w := s.mb.selectGroup(labels); w != nil && w != g {
					no("Matchbox would answer this entry with group " + w.ID + " (" + selectorText(w) + ") instead: it comes first by Matchbox's rule")
				}
				for _, r := range s.templateMisses(p, g, t, labels) {
					no(r)
				}
			}
		}
		o.Offered = len(o.Reasons) == 0
		out = append(out, o)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Erases != b.Erases {
			return !a.Erases
		}
		if a.Section != b.Section {
			if ra, rb := menuSectionRank(a.Section), menuSectionRank(b.Section); ra != rb {
				return ra < rb
			}
			return a.Section < b.Section
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	return out
}

// cleanRel: a path from a profile as a relative path below a directory, or
// "" when it would leave it.
func cleanRel(p string) string {
	c := path.Clean("/" + p)
	if c == "/" || strings.Contains(p, "..") {
		return ""
	}
	return strings.TrimPrefix(c, "/")
}

// missing lists what a profile loads from this server that is not there:
// its templates, Matchbox assets, TFTP files, NFS roots and iSCSI disks. A
// root or disk named after the machine (rw/<os>-<mac>) is the machine's own:
// it is there only once someone has made it. What the profile loads from
// elsewhere is not checked.
func (s *menuSources) missing(p *Profile, mac string) []string {
	var out []string
	for _, tpl := range []struct{ dir, id string }{{"ignition", p.IgnitionID}, {"generic", p.GenericID}, {"cloud", p.CloudID}} {
		if tpl.id == "" {
			continue
		}
		if rel := cleanRel(tpl.id); rel == "" || !exists(filepath.Join(s.paths.Matchbox, tpl.dir, filepath.FromSlash(rel))) {
			out = append(out, "the profile's template "+tpl.dir+"/"+tpl.id+" is not in Matchbox's data directory")
		}
	}
	text := p.text()
	if mac != "" {
		text = ipxeVars(text, mac)
	}
	seen := map[string]bool{}
	for _, m := range assetURLRE.FindAllStringSubmatch(text, -1) {
		rel := cleanRel(m[1])
		if seen["a:"+m[1]] || strings.Contains(m[1], "${") {
			continue
		}
		seen["a:"+m[1]] = true
		if rel == "" || !exists(filepath.Join(s.paths.Matchbox, "assets", filepath.FromSlash(rel))) {
			out = append(out, "Matchbox asset assets/"+m[1]+" is missing")
		}
	}
	for _, m := range tftpURLRE.FindAllStringSubmatch(text, -1) {
		rel := cleanRel(m[1])
		// a path with an iPXE variable (the device tree the firmware names)
		// is only known on the machine
		if seen["t:"+m[1]] || strings.Contains(m[1], "${") {
			continue
		}
		seen["t:"+m[1]] = true
		if rel == "" || !exists(filepath.Join(s.paths.TFTP, filepath.FromSlash(rel))) {
			out = append(out, "file "+m[1]+" is missing in the TFTP root")
		}
	}
	u := findUses(text, mac)
	own := func(name string) bool { return mac != "" && strings.Contains(name, macHyphen(mac)) }
	if len(u.NFSRoots) > 0 {
		switch {
		case s.nfsState != "ok":
			out = append(out, "needs the nfs service ("+strings.Join(u.NFSRoots, ", ")+"), and its status file is not there: the service is off or not mounted here")
		case s.now.Sub(s.nfs.Updated) > statusMaxAge:
			out = append(out, "needs the nfs service ("+strings.Join(u.NFSRoots, ", ")+"), which is not running: its status file was last written "+ageText(s.nfs.Updated, s.now))
		default:
			have := map[string]bool{}
			for _, c := range s.nfs.Clean {
				have["ro/"+c.Name] = true
			}
			for _, m := range s.nfs.Machine {
				have["rw/"+m.Name] = true
			}
			for _, r := range u.NFSRoots {
				switch {
				case have[r]:
				case strings.Contains(r, "${"):
					out = append(out, "needs the machine's own NFS root "+r+", and the request names no MAC")
				case own(r):
					out = append(out, "this machine's own NFS root "+r+" does not exist yet")
				default:
					out = append(out, "NFS root "+r+" is missing")
				}
			}
		}
	}
	if len(u.Disks) > 0 {
		switch {
		case s.iscsiState != "ok":
			out = append(out, "needs the iscsi service ("+strings.Join(u.Disks, ", ")+"), and its status file is not there: the service is off or not mounted here")
		case s.now.Sub(s.iscsi.Updated) > statusMaxAge:
			out = append(out, "needs the iscsi service ("+strings.Join(u.Disks, ", ")+"), which is not running: its status file was last written "+ageText(s.iscsi.Updated, s.now))
		default:
			have := map[string]bool{}
			for _, d := range s.iscsi.Disks {
				have[d.Name] = true
			}
			for _, d := range u.Disks {
				switch {
				case have[d]:
				case strings.Contains(d, "${"):
					out = append(out, "needs the machine's own iSCSI disk "+d+", and the request names no MAC")
				case own(d):
					out = append(out, "this machine's own iSCSI disk "+d+" does not exist yet")
				default:
					out = append(out, "iSCSI disk "+d+" is missing")
				}
			}
		}
	}
	return out
}

// templateMisses: a profile that fetches a template from Matchbox
// (/ignition, /generic, /cloud, /metadata) names labels in that address, and
// Matchbox picks the group by them again. Booted from the menu, the machine
// has no group of its own, so an address that names only the MAC gets 404.
// Every entry sets the iPXE variable ${menu_id} to its id before it chains
// Matchbox; a profile that adds "&menu=${menu_id}" to such an address reaches
// the offer's group from the menu (an offer and a group with one other
// selector both match then, and Matchbox takes the offer: "menu=" sorts
// after "mac="), and is unchanged for a machine with a group of its own
// (the variable is not set there, and "menu=" with no value matches no offer).
func (s *menuSources) templateMisses(p *Profile, g *Group, t MenuTarget, entry map[string]string) []string {
	var out []string
	text := strings.ReplaceAll(p.text(), "${menu_id}", entry["menu"])
	if t.MAC != "" {
		text = ipxeVars(text, t.MAC)
	}
	seen := map[string]bool{}
	for _, m := range templateURLRE.FindAllStringSubmatch(text, -1) {
		if seen[m[0]] {
			continue
		}
		seen[m[0]] = true
		labels := map[string]string{}
		for _, kv := range strings.Split(m[2], "&") {
			k, v, _ := strings.Cut(kv, "=")
			if k == "" {
				continue
			}
			if uv, err := url.QueryUnescape(v); err == nil {
				v = uv
			}
			labels[k] = v
		}
		labels = normLabels(labels)
		w := s.mb.selectGroup(labels)
		switch {
		case w == g:
		case w == nil:
			out = append(out, "its profile fetches /"+m[1]+"?"+m[2]+", which no group answers for a machine booted from the menu (add &menu=${menu_id} to that address in the profile)")
		default:
			out = append(out, "its profile fetches /"+m[1]+"?"+m[2]+", which group "+w.ID+" answers, not this offer (add &menu=${menu_id} to that address in the profile)")
		}
	}
	return out
}

// machineCopy returns a copy of the machine's record, also for a machine in
// UI_HIDE_MACS: hidden machines are left out of the pages, not refused a menu.
func (a *App) machineCopy(mac string) *Machine {
	a.eng.mu.RLock()
	defer a.eng.mu.RUnlock()
	m := a.eng.Machines[mac]
	if m == nil {
		return nil
	}
	c := *m
	c.Boots = nil
	if m.Labels != nil {
		c.Labels = map[string]string{}
		for k, v := range m.Labels {
			c.Labels[k] = v
		}
	}
	return &c
}

// menuView makes the menu of one machine. m may be nil (a machine this
// instance has not seen, or a request without a MAC).
func (a *App) menuView(m *Machine, mac string, q url.Values, mb *MatchboxData) MenuView {
	v := MenuView{Enabled: a.cfg.Menu, Target: menuTarget(m, mac, q)}
	var known map[string]string
	if m != nil {
		known = m.Labels
	}
	v.Offers = a.menuSources(mb).offers(v.Target, known)
	menuFile := exists(filepath.Join(a.cfg.Paths.TFTP, "ipxe", "menu.ipxe"))
	switch {
	case !a.cfg.Menu && menuFile:
		v.Notes = append(v.Notes, "The menu is off here (UI_MENU=0) although ipxe/menu.ipxe asks for it: /menu.ipxe answers 404 and every boot goes on with the default. This is what it would list.")
	case !a.cfg.Menu:
		v.Notes = append(v.Notes, "The menu is off (UI_MENU=0): /menu.ipxe answers 404 and no machine is shown it. This is what it would list.")
	case !menuFile:
		v.Notes = append(v.Notes, "No boot script asks for the menu: ipxe/menu.ipxe is not in the TFTP root (the ipxe stage writes it unless its UI_MENU is 0). /menu.ipxe answers, but no machine is shown it.")
	}
	if !a.matchboxOn() {
		v.Notes = append(v.Notes, "Matchbox is off, so there are no offers: no menu is shown and every boot goes on with the default.")
	} else if len(v.Offers) == 0 {
		v.Notes = append(v.Notes, "No Matchbox group offers a system: a group with the selector menu=<id> and metadata.menu.arch makes one an entry. Without an entry no menu is shown.")
	} else if !v.any() {
		v.Notes = append(v.Notes, "None of the offers is for this machine now (reasons below), so it is shown no menu: its boot goes on with the default.")
	}
	if mac != "" {
		u := url.Values{"mac": {macHyphen(mac)}}
		if ar := v.Target.buildarch(); ar != "" {
			u.Set("arch", ar)
		}
		v.URL = "/menu.ipxe?" + u.Encode()
	}
	return v
}

// ipxeText makes a string safe for a line of an iPXE script: printable
// ASCII only (the firmware consoles show nothing else reliably), no "${" or
// "$(" that iPXE would expand, clipped to n characters.
func ipxeText(s string, n int) string {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(s), " ") {
		if r < 0x20 || r > 0x7e {
			r = '?'
		}
		b.WriteRune(r)
	}
	out := strings.NewReplacer("${", "$ {", "$(", "$ (").Replace(b.String())
	if len(out) > n {
		out = out[:n-3] + "..."
	}
	return out
}

// any reports whether the machine is offered at least one system. Without one
// there is no menu: /menu.ipxe answers 404 and the boot goes on with the
// default, as it does without the menu.
func (v MenuView) any() bool {
	for _, o := range v.Offers {
		if o.Offered {
			return true
		}
	}
	return false
}

// menuNone is the body of the 404 for a machine that is offered nothing: for
// a person who asks with curl, the same reasons the script ends with.
func menuNone(v MenuView, script string) string {
	out := "# No system of this boot server is offered to this machine (" + v.Target.Describe() + "): no menu, the boot goes on with the default.\n"
	if i := strings.Index(script, "# Not offered to this machine:"); i >= 0 {
		out += script[i:]
	}
	return out
}

// menuScript writes the iPXE script of a menu.
//
// How the script ends, for the script that chained it (ipxe/menu.ipxe of the
// ipxe-build image):
//
//   - an offer that boots does not return;
//   - "default", also what the timeout picks (and Esc), sets ${menu_choice}
//     to "default" and exits with success: the caller goes on with the
//     deployment's default (IPXE_CHAIN_URI), which is what the machine did
//     before there was a menu;
//   - "local" sets ${menu_choice} to "local" and exits with status 1: the
//     caller leaves iPXE, and the firmware goes on with its boot order.
func menuScript(v MenuView, instance, version, defaultChain string, now time.Time) string {
	var lines []string
	w := func(s ...string) { lines = append(lines, strings.Join(s, "")) }
	who := v.Target.MAC
	if who == "" {
		who = "a machine without a MAC in the request"
	}
	w("#!ipxe")
	w("# Boot menu of instance ", ipxeText(instance, 64), " for ", who, " (", v.Target.Describe(), "),")
	w("# made ", now.UTC().Format("2006-01-02 15:04:05"), " UTC by pxe-ui ", ipxeText(version, 40), " from the Matchbox groups with a menu selector.")
	w("# The machine is known from: ", ipxeText(v.Target.From, 200), ".")
	w()
	w(":menu")
	w("menu ", ipxeText(instance, 40), ": systems of boot server ${next-server}")
	type entry struct {
		label string
		o     MenuOffer
	}
	var entries []entry
	n := 0
	section := ""
	for _, o := range v.Offers {
		if !o.Offered || o.Erases {
			continue
		}
		if o.Section != section {
			section = o.Section
			w("item --gap ", ipxeText(section, 70), ":")
		}
		n++
		e := entry{"o" + itoa(n), o}
		entries = append(entries, e)
		w("item ", e.label, " ", ipxeText(o.Name, 72))
	}
	w("item --gap Other:")
	def := "The default of this boot server"
	if strings.Contains(defaultChain, "netbootxyz") || strings.Contains(defaultChain, "netboot.xyz") {
		def = "netboot.xyz (systems and installers from the internet)"
	}
	w("item default ", def)
	w("item shell iPXE shell")
	w("item local Boot from local disk (leave iPXE)")
	first := true
	for _, o := range v.Offers {
		if !o.Offered || !o.Erases {
			continue
		}
		if first {
			first = false
			w("item --gap ", menuErasesSection, ":")
		}
		n++
		e := entry{"o" + itoa(n), o}
		entries = append(entries, e)
		w("item ", e.label, " ", ipxeText(o.Name, 72))
	}
	w("choose --timeout ", itoa(menuTimeoutMS), " --default default selected || goto default")
	w("goto ${selected}")
	for _, e := range entries {
		w()
		w(":", e.label)
		w("# group ", ipxeText(e.o.Group, 80), " (", e.o.File, "), profile ", ipxeText(e.o.Profile, 80))
		if e.o.Erases {
			w("echo")
			w("echo ", ipxeText(e.o.Name, 72))
			w("echo This ERASES a disk of this machine.")
			w("clear confirm")
			w("echo -n Type yes and press Enter to go on, anything else for the menu: ${} && read confirm ||")
			w("iseq ${confirm} yes || goto menu")
		}
		// Free what an entry that failed half-way left loaded: under UEFI it
		// would be handed to the system that boots next.
		w("imgfree ||")
		w("imgfetch tftp://${next-server}/ipxe/log/menu-chose-", e.o.ID, " ||")
		// for the profile's own requests to Matchbox (templateMisses)
		w("set menu_id ", e.o.ID)
		w("chain --autofree http://${next-server}:8080/ipxe?menu=", e.o.ID,
			"&hwaddr=${netX/mac:hexhyp}&uuid=${uuid}&serial=${serial:uristring}&hostname=${hostname:uristring}&domain=${domain:uristring}&arch=${buildarch:uristring} || goto failed")
		w("goto menu")
	}
	w()
	w(":failed")
	w("set menu_err ${errno}")
	w("clear menu_id")
	w("echo")
	w("echo That system did not start (iPXE error ${menu_err}).")
	w("imgfetch tftp://${next-server}/ipxe/log/menu-entry-failed-error-${menu_err} ||")
	w("prompt --timeout 15000 Press a key for the menu (or wait 15 s) ||")
	w("goto menu")
	w()
	w(":shell")
	w("echo Type exit to return to the menu.")
	w("shell")
	w("goto menu")
	w()
	w(":default")
	w("clear menu_id")
	w("set menu_choice default")
	w("exit 0")
	w()
	w(":local")
	w("set menu_choice local")
	w("exit 1")
	left := false
	for _, o := range v.Offers {
		if o.Offered {
			continue
		}
		if !left {
			left = true
			w()
			w("# Not offered to this machine:")
		}
		w("#   ", ipxeText(o.ID, 80), " (", o.File, "): ", ipxeText(strings.Join(o.Reasons, "; "), 600))
	}
	return strings.Join(lines, "\n") + "\n"
}
