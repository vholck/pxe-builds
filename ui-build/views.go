package main

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vholck/pxe-builds/ui-build/internal/store"
)

// The data of every page and API answer. Pages are rendered from exactly
// these structures; the API returns them as JSON.

type App struct {
	cfg     Config
	eng     *Engine
	store   *store.Store
	started time.Time
	version string
	now     func() time.Time
}

type Envelope struct {
	Instance  string    `json:"instance"`
	Generated time.Time `json:"generated"`
	Data      any       `json:"data"`
}

type MachineRef struct {
	MAC  string `json:"mac"`
	Name string `json:"name,omitempty"`
	IP   string `json:"ip,omitempty"`
}

type Step struct {
	Text  string `json:"text"`
	State string `json:"state"` // "decides", "passed", "off"
}

type Decision struct {
	Kind          string            `json:"kind"` // host-script, matchbox, menu, default
	By            string            `json:"decided_by"`
	What          string            `json:"boots"`
	Group         string            `json:"group,omitempty"`
	Profile       string            `json:"profile,omitempty"`
	Uses          Uses              `json:"uses"`
	Steps         []Step            `json:"steps"`
	Labels        map[string]string `json:"labels"`
	LabelsFrom    string            `json:"labels_from"`
	MatchboxOn    bool              `json:"matchbox_on"`
	HostScript    string            `json:"host_script,omitempty"`
	HostScriptHas bool              `json:"host_script_exists"`
}

type BootView struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	IP       string    `json:"ip,omitempty"`
	Platform string    `json:"platform"`
	Stage    int       `json:"stage"`
	GotTo    string    `json:"got_to"`
	Decided  string    `json:"decided_in_log,omitempty"`
	Chain    string    `json:"default_chain,omitempty"`
	Markers  []string  `json:"markers,omitempty"`
	Events   []Event   `json:"events,omitempty"`
	Dropped  int       `json:"events_dropped,omitempty"`
}

type MachineRow struct {
	MAC       string    `json:"mac"`
	Name      string    `json:"name,omitempty"`
	Note      string    `json:"note,omitempty"`
	Serial    string    `json:"pi_serial,omitempty"`
	Platform  string    `json:"platform"`
	IP        string    `json:"ip,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	BootCount int       `json:"boots_recorded"`
	Decision  Decision  `json:"decision"`
	LastBoot  *BootView `json:"last_boot,omitempty"`
}

type MachineDetail struct {
	MachineRow
	UEFIDir *SerialDir `json:"pi_serial_dir,omitempty"`
	Preview *Preview   `json:"matchbox_preview,omitempty"`
	Menu    MenuView   `json:"boot_menu"`
	Boots   []BootView `json:"boots"`
}

type MachinesView struct {
	Machines     []MachineRow `json:"machines"`
	Unknown      []*Address   `json:"addresses_without_mac"`
	DefaultChain string       `json:"default_chain,omitempty"`
	LogState     string       `json:"log_state"`
}

func platformLabel(platform, firmware, model, modelBy string) string {
	s := platform
	if s == "" {
		return "unknown"
	}
	if platform == PfPi && model != "" {
		s = "Raspberry Pi " + model
		switch modelBy {
		case ModelFileName:
			s += " (model guessed from a file name)"
		case ModelEarlier:
			s += " (model from an earlier boot)"
		}
	}
	// the firmware is named for a Pi only: the platform of a PC already says it
	if platform == PfPi && firmware != "" {
		s += ", " + firmware
	}
	return s
}

func describeChain(c string) string {
	switch {
	case c == "":
		return "the default chain target (IPXE_CHAIN_URI; not seen in the log yet)"
	case strings.Contains(c, "netbootxyz") || strings.Contains(c, "netboot.xyz"):
		return "netboot.xyz menu (" + c + ")"
	}
	return c
}

func (a *App) matchboxOn() bool {
	switch a.cfg.Matchbox {
	case "on":
		return true
	case "off":
		return false
	}
	return exists(filepath.Join(a.cfg.Paths.TFTP, "ipxe", "matchbox.ipxe"))
}

// bootLabels are the labels ipxe/matchbox.ipxe sends at every boot.
var bootLabels = map[string]bool{"mac": true, "uuid": true, "serial": true, "hostname": true, "domain": true, "arch": true}

// guessArch: iPXE's ${buildarch} for a platform, which Matchbox gets as "arch".
func guessArch(platform string) string {
	switch platform {
	case PfX86BIOS:
		return "i386"
	case PfX86UEFI:
		return "x86_64"
	case PfARM64, PfPi:
		return "arm64"
	}
	return ""
}

// decide works out what decides a machine's boot now, in the order of
// ipxe/boot.ipxe: host script, Matchbox (when on), default.
func (a *App) decide(m *Machine, mb *MatchboxData, defaultChain string) Decision {
	d := Decision{MatchboxOn: a.matchboxOn()}
	hs := "ipxe/hosts/" + macHyphen(m.MAC) + ".ipxe"
	if script, ok := hostScript(a.cfg.Paths.TFTP, m.MAC); ok {
		d.HostScriptHas, d.HostScript = true, script
	}
	if len(m.Labels) > 0 {
		d.Labels = map[string]string{}
		var extra []string
		for k, v := range normLabels(m.Labels) {
			if bootLabels[k] {
				d.Labels[k] = v
			} else {
				extra = append(extra, k+"="+v)
			}
		}
		d.LabelsFrom = "the machine's last request to Matchbox, " + m.LabelsSeen.Format("2006-01-02 15:04 UTC")
		if len(extra) > 0 {
			sort.Strings(extra)
			d.LabelsFrom += "; left out: " + strings.Join(extra, ", ") + " (not sent by ipxe/matchbox.ipxe, so not part of a normal boot)"
		}
	} else {
		d.Labels = map[string]string{"mac": m.MAC}
		if ar := guessArch(m.Platform); ar != "" {
			d.Labels["arch"] = ar
		}
		d.LabelsFrom = "assumed: the machine has not asked Matchbox yet, so only its MAC (and the arch of its platform) are known; a group that selects on uuid, serial or hostname may match it although it is not shown here"
	}
	var g *Group
	var p *Profile
	if d.MatchboxOn {
		g = mb.selectGroup(d.Labels)
		if g != nil {
			p = mb.profile(g.Profile)
		}
	}
	switch {
	case d.HostScriptHas:
		d.Kind, d.By = "host-script", "host script"
		d.What = scriptSummary(d.HostScript)
		d.Uses = findUses(d.HostScript, m.MAC)
		d.Steps = append(d.Steps, Step{hs + " exists: it runs first and decides, unless it fails or returns", "decides"})
	default:
		d.Steps = append(d.Steps, Step{hs + " does not exist", "passed"})
	}
	switch {
	case !d.MatchboxOn:
		d.Steps = append(d.Steps, Step{"Matchbox is off (no ipxe/matchbox.ipxe, or MATCHBOX_ENABLED=0)", "off"})
	case g == nil:
		d.Steps = append(d.Steps, Step{"Matchbox: no group matches these labels (Matchbox answers 404)", "passed"})
	case p == nil:
		d.Steps = append(d.Steps, Step{"Matchbox: group " + g.ID + " matches, but its profile " + g.Profile + " is missing (Matchbox answers 404 and tries no other group)", "passed"})
	default:
		st := "decides"
		if d.HostScriptHas {
			st = "passed"
		}
		d.Steps = append(d.Steps, Step{"Matchbox: group " + g.ID + " (" + selectorText(g) + ") matches: profile " + p.ID, st})
		if d.Kind == "" {
			d.Kind, d.By = "matchbox", "group "+g.ID
			d.Group, d.Profile = g.ID, p.ID
			d.What = p.Name
			if d.What == "" {
				d.What = p.ID
			}
			d.Uses = findUses(p.text(), m.MAC)
		}
	}
	// the boot menu: asked for by ipxe/menu.ipxe (written by the ipxe stage
	// unless its UI_MENU is 0), served by this program unless UI_MENU is 0,
	// and only to a machine that is offered at least one system. It is a
	// stop on the way, not an end: without a key the default runs.
	menuFile := exists(filepath.Join(a.cfg.Paths.TFTP, "ipxe", "menu.ipxe"))
	switch {
	case menuFile && a.cfg.Menu && a.menuView(m, m.MAC, nil, mb).any():
		st := "passed"
		if d.Kind == "" {
			st = "decides"
			d.Kind, d.By = "menu", "boot menu"
			d.What = "the boot menu (listed below); without a key for 30 s the default: " + describeChain(defaultChain)
		}
		d.Steps = append(d.Steps, Step{"boot menu (ipxe/menu.ipxe asks this ui): the machine picks a system, the default or the local disk; no key for 30 s: the default", st})
	case menuFile && a.cfg.Menu:
		d.Steps = append(d.Steps, Step{"boot menu: no system is offered to this machine, so no menu is shown (ipxe/menu.ipxe asks this ui, which answers 404)", "passed"})
	case menuFile:
		d.Steps = append(d.Steps, Step{"boot menu: ipxe/menu.ipxe asks this ui, whose menu is off (UI_MENU=0), so it answers 404 and the boot goes on", "off"})
	default:
		d.Steps = append(d.Steps, Step{"boot menu: off (no ipxe/menu.ipxe: UI_MENU of the ipxe stage is 0)", "off"})
	}
	st := "passed"
	text := "default: " + describeChain(defaultChain)
	switch d.Kind {
	case "":
		st = "decides"
		d.Kind, d.By, d.What = "default", "default", describeChain(defaultChain)
	case "menu":
		text += " (when it is picked in the menu, or the ui gives no menu)"
	}
	d.Steps = append(d.Steps, Step{text, st})
	return d
}

func selectorText(g *Group) string {
	if len(g.Selector) == 0 {
		return "no selectors: matches every machine"
	}
	return g.selectorString()
}

// scriptSummary: the first comment of a script, else its first command.
func scriptSummary(s string) string {
	var first string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l == "#!ipxe" {
			continue
		}
		if strings.HasPrefix(l, "#") {
			t := strings.TrimSpace(strings.TrimLeft(l, "#"))
			if t != "" {
				return clip(t, 100)
			}
			continue
		}
		if first == "" {
			first = l
		}
	}
	if first == "" {
		return "empty script"
	}
	return clip(first, 100)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func bootView(b *Boot, withEvents bool) *BootView {
	v := &BootView{Start: b.Start, End: b.End, IP: b.IP, Platform: platformLabel(b.Platform, b.Firmware, b.PiModel, b.ModelBy),
		Stage: b.Stage, GotTo: b.gotTo(), Decided: b.decidedText(), Chain: b.Chain, Dropped: b.Dropped}
	for _, m := range b.Markers {
		v.Markers = append(v.Markers, markerText(m))
	}
	if withEvents {
		v.Events = append([]Event(nil), b.Events...)
	}
	return v
}

// snapshot copies the machines under the read lock. Machines in UI_HIDE_MACS
// are left out here, so no page and no API answer shows them; the engine
// still records them, so their requests are not taken for another machine's.
func (a *App) snapshot() ([]Machine, []*Address, string) {
	a.eng.mu.RLock()
	defer a.eng.mu.RUnlock()
	ms := make([]Machine, 0, len(a.eng.Machines))
	for _, m := range a.eng.Machines {
		if a.cfg.HideMACs[m.MAC] {
			continue
		}
		c := *m
		c.Boots = make([]*Boot, len(m.Boots))
		for i, b := range m.Boots {
			bc := *b
			bc.Events = append([]Event(nil), b.Events...)
			bc.Markers = append([]string(nil), b.Markers...)
			c.Boots[i] = &bc
		}
		if c.Labels != nil {
			l := map[string]string{}
			for k, v := range c.Labels {
				l[k] = v
			}
			c.Labels = l
		}
		ms = append(ms, c)
	}
	var un []*Address
	for _, u := range a.eng.Unknown {
		c := *u
		c.Paths = append([]string(nil), u.Paths...)
		un = append(un, &c)
	}
	return ms, un, a.eng.DefaultChain
}

func (a *App) row(m *Machine, mb *MatchboxData, chain string) MachineRow {
	r := MachineRow{MAC: m.MAC, Name: m.Name, Note: m.Note, Serial: m.Serial,
		Platform: platformLabel(m.Platform, m.Firmware, m.PiModel, m.ModelBy), IP: m.IP,
		FirstSeen: m.FirstSeen, LastSeen: m.LastSeen, BootCount: len(m.Boots)}
	r.Decision = a.decide(m, mb, chain)
	if n := len(m.Boots); n > 0 {
		r.LastBoot = bootView(m.Boots[n-1], false)
	}
	return r
}

func (a *App) machinesView() MachinesView {
	ms, un, chain := a.snapshot()
	mb := loadMatchbox(a.cfg.Paths.Matchbox)
	v := MachinesView{DefaultChain: chain, Unknown: un, Machines: []MachineRow{}}
	if v.Unknown == nil {
		v.Unknown = []*Address{}
	}
	for i := range ms {
		v.Machines = append(v.Machines, a.row(&ms[i], &mb, chain))
	}
	sort.Slice(v.Machines, func(i, j int) bool { return v.Machines[i].LastSeen.After(v.Machines[j].LastSeen) })
	sort.Slice(v.Unknown, func(i, j int) bool { return v.Unknown[i].Last.After(v.Unknown[j].Last) })
	l := logFile(a.cfg.Paths.Log, "dnsmasq.log")
	switch {
	case !l.Present:
		v.LogState = "No dnsmasq log at " + filepath.Join(a.cfg.Paths.Log, "dnsmasq.log") + ": dnsmasq does not copy its log there yet, so no boots are seen (see the README of the ui image)."
	case len(v.Machines) == 0:
		v.LogState = "The dnsmasq log has no network boot yet."
	}
	return v
}

func (a *App) machineDetail(mac string, preview bool) (*MachineDetail, bool) {
	ms, _, chain := a.snapshot()
	var m *Machine
	for i := range ms {
		if ms[i].MAC == mac {
			m = &ms[i]
		}
	}
	if m == nil {
		return nil, false
	}
	mb := loadMatchbox(a.cfg.Paths.Matchbox)
	d := &MachineDetail{MachineRow: a.row(m, &mb, chain)}
	for i := len(m.Boots) - 1; i >= 0; i-- {
		d.Boots = append(d.Boots, *bootView(m.Boots[i], true))
	}
	if m.Serial != "" {
		for _, s := range serialDirs(a.cfg.Paths.TFTP) {
			if s.Serial == m.Serial {
				s := s
				d.UEFIDir = &s
			}
		}
	}
	if preview && d.Decision.MatchboxOn {
		p := fetchPreview(a.cfg.MatchboxURL, d.Decision.Labels)
		d.Preview = &p
	}
	d.Menu = a.menuView(m, m.MAC, nil, &mb)
	if why, ok := map[string]string{"host-script": "host script", "matchbox": "own Matchbox group"}[d.Decision.Kind]; ok {
		d.Menu.Notes = append(d.Menu.Notes, "This machine does not get to the menu: its boot is decided by its "+why+", which ipxe/boot.ipxe tries first.")
	}
	return d, true
}

// Roots

type RootRow struct {
	Name          string       `json:"name"`
	LayeredOn     string       `json:"layered_on,omitempty"`
	ChangesBytes  *int64       `json:"changes_bytes"`
	ConfiguredFor []MachineRef `json:"configured_for"`
}

type CleanRow struct {
	Name          string       `json:"name"`
	Versioned     bool         `json:"versioned"`
	Current       string       `json:"current,omitempty"`
	Versions      []string     `json:"versions"`
	MountedBelow  []string     `json:"mounted_below"`
	ConfiguredFor []MachineRef `json:"configured_for"`
}

type NFSClientRow struct {
	IP       string      `json:"ip"`
	Machine  *MachineRef `json:"machine,omitempty"`
	NFSv3    bool        `json:"nfsv3"`
	NFSv4    bool        `json:"nfsv4"`
	LastSeen time.Time   `json:"last_seen"`
}

type RootsView struct {
	State   string         `json:"state"`
	Note    string         `json:"note,omitempty"`
	Updated time.Time      `json:"updated,omitzero"`
	Clean   []CleanRow     `json:"clean"`
	Roots   []RootRow      `json:"machine_roots"`
	Clients []NFSClientRow `json:"clients"`
	// configured roots that the status file does not list
	Missing map[string][]MachineRef `json:"configured_but_missing,omitempty"`
}

// uses maps every root and disk named by a machine's current decision to the
// machines.
func (a *App) usesMap() (roots, disks map[string][]MachineRef, ipRef func(string) *MachineRef) {
	v := a.machinesView()
	roots, disks = map[string][]MachineRef{}, map[string][]MachineRef{}
	byIP := map[string]MachineRef{}
	for _, r := range v.Machines {
		ref := MachineRef{MAC: r.MAC, Name: r.Name, IP: r.IP}
		for _, x := range r.Decision.Uses.NFSRoots {
			roots[x] = append(roots[x], ref)
		}
		for _, x := range r.Decision.Uses.Disks {
			disks[x] = append(disks[x], ref)
		}
		if r.IP != "" {
			if old, ok := byIP[r.IP]; !ok || old.MAC == "" {
				byIP[r.IP] = ref
			}
		}
	}
	// the current owner of an address, from the bindings
	a.eng.mu.RLock()
	cur := map[string]string{}
	last := map[string]time.Time{}
	for _, b := range a.eng.Bindings {
		if !b.Last.Before(last[b.IP]) {
			cur[b.IP], last[b.IP] = b.MAC, b.Last
		}
	}
	a.eng.mu.RUnlock()
	ipRef = func(ip string) *MachineRef {
		if mac, ok := cur[ip]; ok {
			for _, r := range v.Machines {
				if r.MAC == mac {
					return &MachineRef{MAC: r.MAC, Name: r.Name, IP: ip}
				}
			}
		}
		if r, ok := byIP[ip]; ok {
			return &r
		}
		return nil
	}
	return roots, disks, ipRef
}

func (a *App) rootsView() RootsView {
	var st NFSStatus
	v := RootsView{State: readStatus(a.cfg.Paths.NFS, &st)}
	roots, _, ipRef := a.usesMap()
	switch v.State {
	case "missing":
		v.Note = "No status.json in " + a.cfg.Paths.NFS + ": the nfs service is off, older than its status file, or its data directory is not mounted here."
		return v
	case "invalid":
		v.Note = "status.json in " + a.cfg.Paths.NFS + " could not be read."
		return v
	}
	v.Updated = st.Updated
	listed := map[string]bool{}
	for _, c := range st.Clean {
		r := CleanRow{Name: c.Name, Versioned: c.Versioned, Versions: c.Versions, MountedBelow: c.MountedBelow,
			ConfiguredFor: roots["ro/"+c.Name]}
		if c.Current != nil {
			r.Current = *c.Current
		}
		listed["ro/"+c.Name] = true
		v.Clean = append(v.Clean, r)
	}
	for _, m := range st.Machine {
		r := RootRow{Name: m.Name, ChangesBytes: m.ChangesBytes, ConfiguredFor: roots["rw/"+m.Name]}
		if m.LayeredOn != nil {
			r.LayeredOn = *m.LayeredOn
		}
		listed["rw/"+m.Name] = true
		v.Roots = append(v.Roots, r)
	}
	for _, c := range st.Clients {
		v.Clients = append(v.Clients, NFSClientRow{IP: c.IP, Machine: ipRef(c.IP), NFSv3: c.NFSv3, NFSv4: c.NFSv4, LastSeen: c.LastSeen})
	}
	for r, ms := range roots {
		if !listed[r] {
			if v.Missing == nil {
				v.Missing = map[string][]MachineRef{}
			}
			v.Missing[r] = ms
		}
	}
	return v
}

// Disks

type ConnRow struct {
	Initiator string      `json:"initiator"`
	IP        string      `json:"ip"`
	Machine   *MachineRef `json:"machine,omitempty"`
}

type DiskRow struct {
	Name          string       `json:"name"`
	Size          int64        `json:"size"`
	Used          int64        `json:"used"`
	Target        string       `json:"target,omitempty"`
	Connected     []ConnRow    `json:"connected"`
	ConfiguredFor []MachineRef `json:"configured_for"`
}

type BaseRow struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Used int64  `json:"used"`
}

type DisksView struct {
	State   string                  `json:"state"`
	Note    string                  `json:"note,omitempty"`
	Updated time.Time               `json:"updated,omitzero"`
	Bases   []BaseRow               `json:"bases"`
	Disks   []DiskRow               `json:"disks"`
	Missing map[string][]MachineRef `json:"configured_but_missing,omitempty"`
}

func (a *App) disksView() DisksView {
	var st ISCSIStatus
	v := DisksView{State: readStatus(a.cfg.Paths.ISCSI, &st)}
	_, disks, ipRef := a.usesMap()
	switch v.State {
	case "missing":
		v.Note = "No status.json in " + a.cfg.Paths.ISCSI + ": the iscsi service is off, older than its status file, or its data directory is not mounted here."
		return v
	case "invalid":
		v.Note = "status.json in " + a.cfg.Paths.ISCSI + " could not be read."
		return v
	}
	v.Updated = st.Updated
	for _, b := range st.Bases {
		v.Bases = append(v.Bases, BaseRow{b.Name, b.Size, b.Used})
	}
	listed := map[string]bool{}
	for _, d := range st.Disks {
		r := DiskRow{Name: d.Name, Size: d.Size, Used: d.Used, ConfiguredFor: disks[d.Name]}
		if d.Target != nil {
			r.Target = *d.Target
		}
		for _, c := range d.Connected {
			r.Connected = append(r.Connected, ConnRow{c.Initiator, c.IP, ipRef(c.IP)})
		}
		listed[d.Name] = true
		v.Disks = append(v.Disks, r)
	}
	for d, ms := range disks {
		if !listed[d] {
			if v.Missing == nil {
				v.Missing = map[string][]MachineRef{}
			}
			v.Missing[d] = ms
		}
	}
	return v
}

// Deployed

type ServiceRow struct {
	Name  string `json:"name"`
	State string `json:"state"`
	How   string `json:"how_known"`
}

type SerialRow struct {
	SerialDir
	Machine *MachineRef `json:"machine,omitempty"`
}

type SpaceRow struct {
	Path  string `json:"path"`
	Total uint64 `json:"total_bytes"`
	Free  uint64 `json:"free_bytes"`
}

// SettingRow: one of the ui's own variables, as set and as used.
type SettingRow struct {
	Name   string `json:"name"`
	Set    bool   `json:"set"`
	Value  string `json:"value"`
	Effect string `json:"in_effect"`
}

// settings lists the ui's own variables. The settings of the other services
// are not known to this program.
func (a *App) settings() []SettingRow {
	c := a.cfg
	peers := []string{}
	for _, p := range c.Peers {
		peers = append(peers, p.Name+"="+p.URL)
	}
	hidden := []string{}
	for m := range c.HideMACs {
		hidden = append(hidden, m)
	}
	sort.Strings(hidden)
	orNone := func(s []string) string {
		if len(s) == 0 {
			return "none"
		}
		return strings.Join(s, ", ")
	}
	mb := "off"
	if a.matchboxOn() {
		mb = "on"
	}
	if c.Matchbox == "auto" {
		mb += " (from ipxe/matchbox.ipxe in the TFTP root)"
	}
	enabled := "off"
	if c.Enabled {
		enabled = "on"
	}
	menu := "off: /menu.ipxe answers 404"
	if c.Menu {
		menu = "on: /menu.ipxe serves the boot menu to a machine that is offered a system"
	}
	effect := map[string]string{
		"UI_ENABLED": enabled, "UI_PORT": itoa(c.Port), "UI_INSTANCE_NAME": c.Instance, "UI_INSTANCE_COLOUR": c.Colour,
		"UI_PEERS": orNone(peers), "UI_CLIENTS": c.ClientsText, "LAN_SUBNET": c.Raw["LAN_SUBNET"],
		"UI_HIDE_MACS": orNone(hidden), "UI_MENU": menu, "MATCHBOX_ENABLED": mb, "UI_MATCHBOX_URL": c.MatchboxURL,
		"PUID": itoa(c.PUID), "PGID": itoa(c.PGID),
	}
	if c.Raw["UI_CLIENTS"] != "" {
		effect["LAN_SUBNET"] = "not used: UI_CLIENTS is set"
	}
	out := []SettingRow{}
	for _, n := range settingNames {
		out = append(out, SettingRow{Name: n, Set: c.Raw[n] != "", Value: c.Raw[n], Effect: effect[n]})
	}
	return out
}

type DeployedView struct {
	Settings []SettingRow `json:"ui_settings"`
	Images   []ImageInfo  `json:"images"`
	Services []ServiceRow `json:"services"`
	Pis      []SerialRow  `json:"pi_serial_dirs"`
	Space    []SpaceRow   `json:"disk_space"`
	Logs     []LogFile    `json:"logs"`
	TFTP     string       `json:"tftp_state"`
}

func ageText(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return relAge(now.Sub(t))
}

func (a *App) deployedView() DeployedView {
	p := a.cfg.Paths
	now := a.now()
	v := DeployedView{Settings: a.settings(), Images: buildInfo(p.recordDirs()...), TFTP: dirState(p.TFTP)}
	mbHow := "MATCHBOX_ENABLED=" + map[string]string{"on": "1", "off": "0", "auto": " not set: ipxe/matchbox.ipxe in the TFTP root"}[a.cfg.Matchbox]
	mbState := "off"
	if a.matchboxOn() {
		mb := loadMatchbox(p.Matchbox)
		mbState = "on: " + itoa(len(mb.Groups)) + " groups, " + itoa(len(mb.Profiles)) + " profiles"
		if len(mb.Errors) > 0 {
			mbState += "; " + itoa(len(mb.Errors)) + " files not readable: " + strings.Join(mb.Errors, "; ")
		}
	}
	v.Services = append(v.Services, ServiceRow{"Matchbox", mbState, mbHow})
	var ns NFSStatus
	switch readStatus(p.NFS, &ns) {
	case "ok":
		state := "status file updated " + ageText(ns.Updated, now)
		if now.Sub(ns.Updated) > 2*time.Minute {
			state += " (written every 30 s while the server runs: off or stopped)"
		} else {
			state = "running; " + state
		}
		v.Services = append(v.Services, ServiceRow{"NFS", state, p.NFS + "/status.json"})
	default:
		v.Services = append(v.Services, ServiceRow{"NFS", "no status file", p.NFS + "/status.json"})
	}
	var is ISCSIStatus
	switch readStatus(p.ISCSI, &is) {
	case "ok":
		state := "status file updated " + ageText(is.Updated, now)
		if now.Sub(is.Updated) > 2*time.Minute {
			state += " (written every 30 s while the target runs: off or stopped)"
		} else {
			state = "running; " + state
		}
		v.Services = append(v.Services, ServiceRow{"iSCSI", state, p.ISCSI + "/status.json"})
	default:
		v.Services = append(v.Services, ServiceRow{"iSCSI", "no status file", p.ISCSI + "/status.json"})
	}
	ms, _, _ := a.snapshot()
	for _, s := range serialDirs(p.TFTP) {
		r := SerialRow{SerialDir: s}
		for _, m := range ms {
			if m.Serial == s.Serial {
				r.Machine = &MachineRef{MAC: m.MAC, Name: m.Name, IP: m.IP}
			}
		}
		v.Pis = append(v.Pis, r)
	}
	for _, path := range []string{p.TFTP, p.Matchbox, p.NFS, p.ISCSI, p.Data} {
		if t, f, ok := diskFree(path); ok && exists(path) {
			v.Space = append(v.Space, SpaceRow{path, t, f})
		}
	}
	for _, n := range []string{"dnsmasq.log", "dnsmasq.log.1", "matchbox.log", "matchbox.log.1"} {
		v.Logs = append(v.Logs, logFile(p.Log, n))
	}
	return v
}

// Instance

type SourceRow struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	State string `json:"state"`
}

type InstanceView struct {
	Name     string      `json:"name"`
	Colour   string      `json:"colour"`
	Peers    []Peer      `json:"peers"`
	Version  string      `json:"version"`
	Started  time.Time   `json:"started"`
	Port     int         `json:"port"`
	Clients  string      `json:"clients"`
	Matchbox string      `json:"matchbox"`
	Menu     bool        `json:"boot_menu"`
	Hidden   []string    `json:"hidden_macs"`
	Sources  []SourceRow `json:"sources"`
}

func (a *App) instanceView() InstanceView {
	p := a.cfg.Paths
	v := InstanceView{Name: a.cfg.Instance, Colour: a.cfg.Colour, Peers: a.cfg.Peers, Version: a.version,
		Started: a.started, Port: a.cfg.Port, Clients: a.cfg.ClientsText, Menu: a.cfg.Menu}
	v.Hidden = []string{}
	for m := range a.cfg.HideMACs {
		v.Hidden = append(v.Hidden, m)
	}
	sort.Strings(v.Hidden)
	v.Matchbox = "off"
	if a.matchboxOn() {
		v.Matchbox = "on"
	}
	for _, s := range []struct{ n, p string }{{"TFTP root", p.TFTP}, {"Matchbox data", p.Matchbox},
		{"NFS data", p.NFS}, {"iSCSI data", p.ISCSI}, {"logs", p.Log}, {"ui data", p.Data}} {
		v.Sources = append(v.Sources, SourceRow{s.n, s.p, dirState(s.p)})
	}
	return v
}

func validMAC(s string) (string, bool) {
	m := normMAC(s)
	return m, m != ""
}
