package main

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// How the log is turned into machines and boots.
//
// Joining TFTP (client IP, no MAC) to DHCP (MAC, no IP): a TFTP request is
// given to the MAC whose binding to that IP is the latest one that started no
// later than 10 s after the request and was confirmed within 12 h before it.
// Bindings come from, strongest first: the neighbour table (/proc/net/arp,
// valid from when it was read), a DHCP request to port 4011 (IP and MAC in
// one line), a request for ipxe/hosts/<mac>.ipxe or coreos/ignition/<mac>.ign
// (MAC in the path), a Raspberry Pi's <serial>/ folder once the serial is
// known for a MAC (from Matchbox's labels or an earlier join), and last, when
// none of these is known: exactly one MAC got a ProxyDHCP answer from 60 s
// before to 5 s after the request (with two or more the request stays
// unjoined and is listed under its address). A TFTP request that cannot be
// joined is retried for 2 minutes of log time, then listed by address.
// A binding from the neighbour table alone starts no boot: it joins a request
// to a machine that is in a boot (it asked DHCP, or named itself), otherwise
// the request is listed by address like an unjoined one.
//
// Boots: the events of one MAC, in time order, grouped as described in
// README.md ("Boots and stages"): a new boot starts after 15 minutes without
// an event, or at a DHCP request from firmware (not from iPXE) or a fetch of
// an iPXE binary (not the boot's chain target) when the boot so far has
// already gone further than that step by the logs (a status file's sighting
// does not count, see Observe).
//
// A Pi's model: a MAC is one board, so its model cannot change between
// boots, but a file can be joined to the wrong machine (another host's read
// joined by time) or be rightly joined and name another model (a script that
// fetches another board's file). The model is therefore learnt from the
// board's own firmware stage only: a file that names a model, requested
// after the Pi boot ROM's DHCP request and before the next firmware (U-Boot,
// UEFI) or iPXE asks or iPXE is sent, from the board's own address
// (stageAddress: any host's request in those seconds can be joined to the
// board by time, so the order of the requests cannot tell). That model is
// the machine's once the stage has ended or the machine has named its
// address, and the newest such boot wins. A
// file that names a model at any other time is a guess from a file name: it
// is kept, marked, only while nothing better is known, and the boot menu
// does not use it. A boot without a firmware stage of its own shows the
// model the machine's firmware gave, marked as from an earlier boot.

// Where a Pi's model was learnt.
const (
	ModelFirmware = "firmware"     // a file of the board's own firmware stage
	ModelFileName = "file name"    // only a file name outside the firmware stage
	ModelEarlier  = "earlier boot" // a boot without a firmware stage: the machine's model
)

// modelFromFirmware: the model was learnt from a firmware stage (records
// from before ModelBy existed count as that).
func modelFromFirmware(model, by string) bool {
	return model != "" && (by == ModelFirmware || by == "")
}

// inheritModel gives a Pi boot that has no model of its own yet the model the
// machine's firmware gave in an earlier boot.
func inheritModel(m *Machine, b *Boot) {
	if b.Platform == PfPi && b.PiModel == "" && modelFromFirmware(m.PiModel, m.ModelBy) {
		b.PiModel, b.ModelBy = m.PiModel, ModelEarlier
	}
}

// setROMPhase opens (a Pi boot ROM asked) or ends (a later firmware or iPXE
// asked, or iPXE was sent) the boot's firmware stage at t.
func (b *Boot) setROMPhase(on bool, t time.Time) {
	switch {
	case on && !b.ROMPhase:
		if b.stageFrom.IsZero() {
			b.stageFrom = t
		}
		b.stageTo = time.Time{}
	case !on && b.ROMPhase:
		b.stageTo = t
	}
	b.ROMPhase = on
}

// inStage: a request at t falls in the boot's firmware stage (also one
// joined late, after a retry, once the stage has ended).
func (b *Boot) inStage(t time.Time) bool {
	switch {
	case b.stageFrom.IsZero(): // a record saved during the stage
		return b.ROMPhase
	case t.Before(b.stageFrom):
		return false
	case b.stageTo.IsZero():
		return b.ROMPhase
	}
	return t.Before(b.stageTo)
}

// stageModel decides the model of a boot with a firmware stage: the first
// file that names a model among the stage's files from the boot's own
// address (stageAddress). With no such file, or no address to tell, the
// stage gives no model.
func (e *Engine) stageModel(m *Machine, b *Boot) {
	if len(b.stageFiles) == 0 {
		return
	}
	ip, named := e.stageAddress(m.MAC, b)
	b.stageNamed = named
	var model string
	var first time.Time
	for _, f := range b.stageFiles {
		if ip != "" && f.IP == ip && f.Model != "" && (model == "" || f.T.Before(first)) {
			model, first = f.Model, f.T
		}
	}
	switch {
	case model != "":
		b.PiModel, b.ModelBy = model, ModelFirmware
	case b.ModelBy == ModelFirmware:
		b.PiModel, b.ModelBy = "", ""
	}
}

// stageAddress: the address the board read its firmware stage from. A
// machine keeps one address through a boot, and a request is joined to it by
// time alone when nothing else tells (any host's request in the seconds after
// a boot ROM's DHCP request is), so the machine's own word decides: the
// newest binding in force during the boot that does not come from time (its
// IP and MAC in one DHCP line, its MAC in a path, its serial's folder, the
// neighbour table). Without one, the one address that read in the stage, if
// it is one: the stage's files and the requests refused to it there.
// named: the machine's own word gave it.
func (e *Engine) stageAddress(mac string, b *Boot) (ip string, named bool) {
	var x *Binding
	for i := range e.Bindings {
		y := &e.Bindings[i]
		if y.MAC != mac || y.Src == "time" || y.From.After(b.End.Add(bindAhead)) || b.Start.After(y.Last.Add(bindValid)) {
			continue
		}
		if owner, _ := e.lookup(y.IP, b.End); owner != mac {
			continue // the address went to another machine since
		}
		if x == nil || y.From.After(x.From) {
			x = y
		}
	}
	if x != nil {
		return x.IP, true
	}
	ips := map[string]bool{}
	for _, f := range b.stageFiles {
		ips[f.IP] = true
	}
	for _, ip := range b.stageOthers {
		ips[ip] = true
	}
	if len(ips) == 1 {
		for only := range ips {
			ip = only
		}
	}
	return ip, false
}

const (
	bindAhead     = 10 * time.Second
	bindValid     = 12 * time.Hour
	windowBefore  = 60 * time.Second
	windowAfter   = 5 * time.Second
	pendingMax    = 2 * time.Minute
	bootGap       = 15 * time.Minute
	romRepeat     = 20 * time.Second
	firmwareGap   = 60 * time.Second
	eventsPerBoot = 300
	maxBindings   = 2000
	maxUnknown    = 200
)

// Event is one line of a boot's timeline.
type Event struct {
	T     time.Time `json:"t"`
	Stage int       `json:"stage,omitempty"`
	Src   string    `json:"src"` // dhcp, tftp, matchbox, status
	Text  string    `json:"text"`
}

// Boot is one start of a machine, as far as the logs show it.
type Boot struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	IP       string    `json:"ip,omitempty"`
	Platform string    `json:"platform,omitempty"`
	Firmware string    `json:"firmware,omitempty"`
	PiModel  string    `json:"pi_model,omitempty"`
	ModelBy  string    `json:"pi_model_from,omitempty"` // ModelFirmware, ModelFileName or ModelEarlier; empty in older records: firmware
	ROMPhase bool      `json:"rom_phase,omitempty"`     // a Pi's boot ROM asked and no later firmware or iPXE has yet
	Stage    int       `json:"stage"`
	Chain    string    `json:"chain,omitempty"` // the default chain target dnsmasq named to iPXE
	Chained  string    `json:"chained,omitempty"`
	HostRan  bool      `json:"host_script_ran,omitempty"`
	MBAsked  bool      `json:"matchbox_asked,omitempty"`
	MBMatch  *bool     `json:"matchbox_matched,omitempty"`
	Default  bool      `json:"default_chained,omitempty"`
	Menu     string    `json:"menu_entry,omitempty"` // the boot menu entry Matchbox answered with a profile
	MenuAsk  bool      `json:"menu_asked,omitempty"` // ipxe/menu.ipxe was sent: the boot script asked for the boot menu
	Markers  []string  `json:"markers,omitempty"`
	Root     string    `json:"root,omitempty"`
	Events   []Event   `json:"events"`
	Dropped  int       `json:"events_dropped,omitempty"`

	// the firmware stage, while this process saw it: from the boot ROM's
	// request to the next firmware's or iPXE's (stageTo zero while open),
	// the requests joined in it, and the addresses whose requests in it
	// were refused to the machine
	stageFrom, stageTo time.Time
	stageFiles         []stageFile
	stageOthers        []string
	stageNamed         bool // the machine named the stage's address itself
}

// stageFile: a request in a firmware stage, by address.
type stageFile struct {
	T     time.Time
	IP    string
	Path  string
	Stage int
	Model string // the model its name gives, if any
}

// Machine is one MAC this instance has heard from.
type Machine struct {
	MAC        string            `json:"mac"`
	Name       string            `json:"name,omitempty"`
	Note       string            `json:"note,omitempty"`
	NamedAt    time.Time         `json:"named_at,omitzero"`
	Serial     string            `json:"serial,omitempty"`
	Platform   string            `json:"platform,omitempty"`
	Firmware   string            `json:"firmware,omitempty"`
	PiModel    string            `json:"pi_model,omitempty"`
	ModelBy    string            `json:"pi_model_from,omitempty"` // ModelFirmware or ModelFileName; empty in older records: firmware
	FirstSeen  time.Time         `json:"first_seen,omitzero"`
	LastSeen   time.Time         `json:"last_seen,omitzero"`
	IP         string            `json:"ip,omitempty"`
	Labels     map[string]string `json:"matchbox_labels,omitempty"`
	LabelsSeen time.Time         `json:"matchbox_labels_seen,omitzero"`
	Boots      []*Boot           `json:"-"`
}

// Binding: an IP address was used by a MAC.
type Binding struct {
	IP   string    `json:"ip"`
	MAC  string    `json:"mac"`
	From time.Time `json:"from"`
	Last time.Time `json:"last"`
	Src  string    `json:"src"`
}

// Address: TFTP requests and NFS or iSCSI sightings of an IP that could not
// be joined to a MAC.
type Address struct {
	IP       string    `json:"ip"`
	First    time.Time `json:"first"`
	Last     time.Time `json:"last"`
	Requests int       `json:"requests"`
	Paths    []string  `json:"recent_paths"`
	Root     string    `json:"root,omitempty"`          // "NFS client seen (NFSv3)", "iSCSI disk <name> connected (<initiator>)": the last such sighting
	RootSeen time.Time `json:"root_last_seen,omitzero"` // its time: the NFS client's last request, the iscsi status file's time
}

type mbRecent struct {
	T   time.Time
	MAC string
}

// Engine holds the machines and everything learnt from the logs.
type Engine struct {
	mu           sync.RWMutex
	Machines     map[string]*Machine
	Unknown      map[string]*Address
	Bindings     []Binding
	Serials      map[string]string // Pi serial (8 hex digits) -> MAC
	Logs         map[string]*TailState
	DefaultChain string
	BootsCap     int
	ProductName  string

	recentDHCP []DHCPEvent
	recentMB   []mbRecent
	pending    []item
	statusWait map[string]sighting // per NFS client or iSCSI connection: seen in a status file, not yet applied
	dirtyM     bool
	dirtyH     bool
}

// sighting: a status file showed a root in use from an address: the nfs
// status a client with its last request at T, the iscsi status a connection
// in the file written at T.
type sighting struct {
	IP   string
	T    time.Time
	Text string   // "NFS client seen (NFSv3)", "iSCSI disk <name> connected (<initiator>)"
	Note string   // added to Text in the boot's event
	MACs []string // the machines the record itself names, best first (iSCSI: initiator, disk)
}

func newEngine(bootsCap int) *Engine {
	return &Engine{Machines: map[string]*Machine{}, Unknown: map[string]*Address{},
		Serials: map[string]string{}, Logs: map[string]*TailState{}, BootsCap: bootsCap,
		statusWait: map[string]sighting{}}
}

// item is one parsed log event of any kind.
type item struct {
	T    time.Time
	Seq  int64 // order of the log lines, for events in the same second
	dhcp *DHCPEvent
	tftp *TFTPEvent
	mb   *MatchboxEvent
}

func (e *Engine) machine(mac string, t time.Time) *Machine {
	m := e.Machines[mac]
	if m == nil {
		m = &Machine{MAC: mac, FirstSeen: t}
		e.Machines[mac] = m
		e.dirtyM = true
	}
	if m.FirstSeen.IsZero() || t.Before(m.FirstSeen) {
		m.FirstSeen = t
	}
	return m
}

// bind records that ip was used by mac at t.
func (e *Engine) bind(ip, mac string, t time.Time, src string) {
	if ip == "" || mac == "" {
		return
	}
	for i := len(e.Bindings) - 1; i >= 0; i-- {
		b := &e.Bindings[i]
		if b.IP != ip {
			continue
		}
		if b.MAC == mac {
			if b.Src == srcNeighbour && src != srcNeighbour {
				// the machine itself confirmed what the table said
				b.Src = src
				e.dirtyH = true
			}
			if t.Sub(b.Last) > time.Minute || t.Before(b.From) {
				e.dirtyH = true
			}
			if t.After(b.Last) {
				b.Last = t
			}
			if t.Before(b.From) {
				b.From = t
			}
			return
		}
		if !t.After(b.From) {
			// an older binding of another MAC: keep looking
			continue
		}
		break
	}
	e.Bindings = append(e.Bindings, Binding{IP: ip, MAC: mac, From: t, Last: t, Src: src})
	sort.SliceStable(e.Bindings, func(i, j int) bool { return e.Bindings[i].From.Before(e.Bindings[j].From) })
	if len(e.Bindings) > maxBindings {
		e.Bindings = e.Bindings[len(e.Bindings)-maxBindings:]
	}
	e.dirtyH = true
}

// srcNeighbour: a binding read from the neighbour table. It says which
// machine has an address, not that the machine asked this server to boot.
const srcNeighbour = "neighbour table"

// lookup returns the MAC that used ip at t, and where that is known from.
func (e *Engine) lookup(ip string, t time.Time) (mac, src string) {
	best := -1
	for i, b := range e.Bindings {
		if b.IP != ip || b.From.After(t.Add(bindAhead)) || t.After(b.Last.Add(bindValid)) {
			continue
		}
		if best < 0 || b.From.After(e.Bindings[best].From) {
			best = i
		}
	}
	if best < 0 {
		return "", ""
	}
	return e.Bindings[best].MAC, e.Bindings[best].Src
}

// booting: the machine has a boot that an event at t would belong to.
func (e *Engine) booting(mac string, t time.Time) bool {
	m := e.Machines[mac]
	if m == nil || len(m.Boots) == 0 {
		return false
	}
	last := m.Boots[len(m.Boots)-1]
	return !t.After(last.End.Add(bootGap))
}

// ipOf returns the latest IP bound to mac.
func (e *Engine) ipOf(mac string) (string, time.Time) {
	var ip string
	var last time.Time
	for _, b := range e.Bindings {
		if b.MAC == mac && !b.Last.Before(last) {
			ip, last = b.IP, b.Last
		}
	}
	return ip, last
}

// seenElsewhere: mac was bound to an address other than ip, and that binding
// was confirmed within the window before t in which byWindow joins by time.
// A machine keeps one address through a boot, so a request from a second
// address in those seconds is not its own.
func (e *Engine) seenElsewhere(mac, ip string, t time.Time) bool {
	for _, b := range e.Bindings {
		if b.MAC == mac && b.IP != ip && !b.Last.Before(t.Add(-windowBefore)) && !b.From.After(t) {
			return true
		}
	}
	return false
}

// byWindow: the single MAC that got a ProxyDHCP answer near t, if exactly one.
func (e *Engine) byWindow(t time.Time) string {
	macs := map[string]bool{}
	for _, d := range e.recentDHCP {
		if d.T.Before(t.Add(-windowBefore)) || d.T.After(t.Add(windowAfter)) {
			continue
		}
		macs[d.MAC] = true
	}
	if len(macs) != 1 {
		return ""
	}
	for m := range macs {
		return m
	}
	return ""
}

// Ingest takes one batch of parsed events (any order) at wall time now.
// final=true joins or gives up every pending TFTP request (tests, shutdown).
func (e *Engine) Ingest(items []item, now time.Time, final bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// strong bindings first, so that a request is joined by a later line of
	// the same batch (the host script request comes milliseconds after
	// boot.ipxe)
	for _, it := range items {
		switch {
		case it.dhcp != nil && it.dhcp.Port4011 && it.dhcp.IP != "":
			e.bind(it.dhcp.IP, it.dhcp.MAC, it.T, "port 4011")
		case it.tftp != nil:
			in := classifyTFTP(it.tftp)
			if in.hostsMAC != "" {
				e.bind(it.tftp.IP, in.hostsMAC, it.T, "path")
			}
		case it.mb != nil && it.mb.MAC != "":
			if s := it.mb.Labels["serial"]; len(s) >= 8 {
				ser := strings.ToLower(s[len(s)-8:])
				if isHex(ser) && e.Serials[ser] != it.mb.MAC {
					e.Serials[ser] = it.mb.MAC
					e.dirtyH = true
				}
			}
		}
	}
	items = append(items, e.pending...)
	e.pending = nil
	sortItems(items)
	var newest time.Time
	for _, it := range items {
		if it.T.After(newest) {
			newest = it.T
		}
	}
	for _, it := range items {
		switch {
		case it.dhcp != nil:
			e.recentDHCP = append(e.recentDHCP, *it.dhcp)
			e.addDHCP(it.dhcp)
		case it.mb != nil:
			e.addMatchbox(it.mb)
		case it.tftp != nil:
			if !e.addTFTP(it.tftp) {
				if !final && newest.Sub(it.T) < pendingMax {
					e.pending = append(e.pending, it)
				} else {
					e.addUnknown(it.tftp)
				}
			}
		}
	}
	// forget old in-memory helpers
	cut := newest.Add(-10 * time.Minute)
	if now.After(newest) {
		cut = now.Add(-10 * time.Minute)
	}
	e.recentDHCP = filterDHCP(e.recentDHCP, cut)
	var mb []mbRecent
	for _, r := range e.recentMB {
		if r.T.After(cut) {
			mb = append(mb, r)
		}
	}
	e.recentMB = mb
}

func sortItems(items []item) {
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].T.Equal(items[j].T) {
			return items[i].T.Before(items[j].T)
		}
		return items[i].Seq < items[j].Seq
	})
}

func filterDHCP(in []DHCPEvent, cut time.Time) []DHCPEvent {
	out := in[:0]
	for _, d := range in {
		if d.T.After(cut) {
			out = append(out, d)
		}
	}
	return out
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

// startKind tells whether an event may start a new boot.
type startKind int

const (
	skNone     startKind = iota
	skROM                // Pi boot ROM
	skFirmware           // PC firmware, or a Pi's U-Boot or UEFI firmware
	skIPXE               // an iPXE binary sent (not as the boot's chain target)
)

// boot returns the boot an event at t belongs to, starting a new one when
// the grouping rule says so.
func (e *Engine) boot(m *Machine, t time.Time, sk startKind) *Boot {
	var cur *Boot
	if n := len(m.Boots); n > 0 {
		cur = m.Boots[n-1]
	}
	if cur != nil && t.Before(cur.End) {
		// late event (a TFTP request joined after a retry): the boot it falls in
		for i := len(m.Boots) - 1; i >= 0; i-- {
			if !t.Before(m.Boots[i].Start) || i == 0 {
				return m.Boots[i]
			}
		}
	}
	start := cur == nil || t.Sub(cur.End) > bootGap
	if !start && cur != nil {
		// How far the boot went counts by the log only: a status file's
		// sighting is joined by address alone, and an NFS read during the
		// firmware stages can be iPXE's own nfs:// download. So U-Boot's or
		// UEFI's request after a Pi boot ROM's stage stays that boot's next
		// step, whatever a status file showed in between.
		switch sk {
		case skROM:
			// A Pi 3's boot ROM loads bootcode.bin, which asks DHCP again
			// in the same way: that is still the same boot.
			start = (logStage(cur) >= StFirmware && !e.onlyBootcode(m.MAC, cur)) || t.Sub(cur.End) > romRepeat
		case skFirmware:
			start = logStage(cur) >= StIPXE || t.Sub(cur.End) > firmwareGap
		case skIPXE:
			// The firmware fetches the iPXE binary right after its own DHCP
			// request, so after a boot that has run boot.ipxe it is a new
			// start, also when this server does not see the firmware's
			// DHCP (a virtual machine whose DHCP server names this one).
			// The firmware's second fetch of it (UEFI asks for the size
			// first) comes before boot.ipxe.
			start = logStage(cur) >= StBoot || t.Sub(cur.End) > firmwareGap
		}
	}
	if start {
		cur = &Boot{Start: t, End: t}
		m.Boots = append(m.Boots, cur)
		if e.BootsCap > 0 && len(m.Boots) > e.BootsCap {
			m.Boots = m.Boots[len(m.Boots)-e.BootsCap:]
		}
	}
	return cur
}

// logStage: the furthest stage the logs show for the boot, without the
// status files' sightings (all of b.Stage when events were dropped).
func logStage(b *Boot) int {
	if b.Dropped > 0 {
		return b.Stage
	}
	st := StNone
	for _, e := range b.Events {
		if e.Src != srcStatus && e.Stage > st {
			st = e.Stage
		}
	}
	return st
}

// onlyBootcode: the boot has fetched no firmware file but bootcode.bin (a
// status file's sighting is no file the boot fetched). In an open firmware
// stage only the requests from the board's own address count (stageAddress;
// none while it cannot be told): another host's read joined to the stage by
// time is not a file the board fetched.
func (e *Engine) onlyBootcode(mac string, b *Boot) bool {
	if b.ROMPhase && !b.stageFrom.IsZero() {
		ip, _ := e.stageAddress(mac, b)
		for _, f := range b.stageFiles {
			if f.IP == ip && f.Stage >= StFirmware && !strings.HasSuffix(f.Path, "bootcode.bin") {
				return false
			}
		}
		for _, ev := range b.Events {
			if ev.Src != srcStatus && ev.Stage >= StFirmware && ev.T.Before(b.stageFrom) {
				return false
			}
		}
		return true
	}
	for _, e := range b.Events {
		if e.Src != srcStatus && e.Stage >= StFirmware && !strings.Contains(e.Text, "bootcode.bin") {
			return false
		}
	}
	return true
}

func (b *Boot) add(ev Event) {
	if len(b.Events) >= eventsPerBoot {
		b.Dropped++
	} else {
		// in time order; in the same second a log line before a status
		// file's sighting (the log has whole seconds, the status file is
		// read when it is read)
		i := sort.Search(len(b.Events), func(i int) bool {
			x := b.Events[i]
			return x.T.After(ev.T) || x.T.Equal(ev.T) && x.Src == srcStatus && ev.Src != srcStatus
		})
		b.Events = append(b.Events, Event{})
		copy(b.Events[i+1:], b.Events[i:])
		b.Events[i] = ev
	}
	if ev.T.After(b.End) {
		b.End = ev.T
	}
	if ev.T.Before(b.Start) {
		b.Start = ev.T
	}
	if ev.Stage > b.Stage {
		b.Stage = ev.Stage
	}
}

func (e *Engine) touch(m *Machine, b *Boot, t time.Time) {
	if t.After(m.LastSeen) {
		m.LastSeen = t
	}
	if b.Platform != "" && (m.Platform != b.Platform || m.Firmware != b.Firmware && b.Firmware != "") {
		m.Platform = b.Platform
		if b.Firmware != "" {
			m.Firmware = b.Firmware
		}
		e.dirtyM = true
	}
	e.stageModel(m, b)
	inheritModel(m, b)
	// a firmware stage's model becomes the machine's once the stage has
	// ended or the machine has named its address: until then the stage's
	// one address so far can be another host's, the board's own requests
	// still to come or refused
	if b.PiModel != "" && b.ModelBy != ModelEarlier && !(b.ModelBy == ModelFirmware && b.ROMPhase && !b.stageNamed) {
		by := b.ModelBy
		if by == "" {
			by = ModelFirmware
		}
		// a model from a file name never replaces one from firmware
		if (m.PiModel != b.PiModel || m.ModelBy != by) && (by == ModelFirmware || !modelFromFirmware(m.PiModel, m.ModelBy)) {
			m.PiModel, m.ModelBy = b.PiModel, by
			e.dirtyM = true
		}
	}
	e.dirtyH = true
}

func (e *Engine) addDHCP(d *DHCPEvent) {
	k := classifyDHCP(d, e.ProductName)
	m := e.machine(d.MAC, d.T)
	sk := skNone
	switch {
	case k.rom:
		sk = skROM
	case !k.ipxe:
		sk = skFirmware
	}
	b := e.boot(m, d.T, sk)
	st := StDHCP
	if k.ipxe {
		st = StIPXE
		if d.Bootfile != "" {
			b.Chain = d.Bootfile
			e.DefaultChain = d.Bootfile
		}
	}
	if k.platform != "" {
		if b.Platform == "" || (k.platform == PfPi && b.Platform != PfPi) {
			b.Platform = k.platform
		}
	}
	if k.firmware != "" && b.Firmware == "" {
		b.Firmware = k.firmware
	}
	// the files after the boot ROM's request, up to the next firmware's or
	// iPXE's, are the board's firmware stage (a Pi 3's bootcode.bin asks
	// like the boot ROM and keeps it open)
	b.setROMPhase(k.rom && b.Stage < StIPXE, d.T)
	if d.IP != "" {
		// the machine's own word: its address and MAC in one line
		b.IP = d.IP
	}
	b.add(Event{T: d.T, Stage: st, Src: "dhcp", Text: k.desc})
	e.touch(m, b, d.T)
}

func (e *Engine) addTFTP(t *TFTPEvent) bool {
	in := classifyTFTP(t)
	mac, src := e.lookup(t.IP, t.T)
	if src == srcNeighbour && in.hostsMAC == "" && !e.booting(mac, t.T) {
		// Known only from the neighbour table, and that machine is not in a
		// boot: a file fetched over TFTP is no boot by itself (a monitoring
		// or test host that reads the published files was listed as a
		// booting machine, with the platform of the file it fetched). A
		// machine that boots asks DHCP first or names itself in a path.
		mac = ""
	}
	if mac == "" && in.serial != "" {
		if m := e.Serials[in.serial]; m != "" {
			mac = m
			e.bind(t.IP, mac, t.T, "pi serial")
		}
	}
	if mac == "" {
		// Not when that machine has just been seen at another address: the
		// request is then another host's (a test or monitoring host reading
		// the published files while one machine boots; its download of
		// rpi/u-boot-rpi3.bin made a Pi 5 a "Pi 3" until its next boot).
		if m := e.byWindow(t.T); m != "" {
			if !e.seenElsewhere(m, t.IP, t.T) {
				mac = m
				e.bind(t.IP, mac, t.T, "time")
			} else {
				e.refusedInStage(m, t)
			}
		}
	}
	if mac == "" {
		return false
	}
	m := e.machine(mac, t.T)
	if in.serial != "" {
		if m.Serial != in.serial {
			m.Serial = in.serial
			e.dirtyM = true
		}
		if e.Serials[in.serial] == "" {
			e.Serials[in.serial] = mac
		}
	}
	if m.IP != t.IP {
		m.IP = t.IP
		e.dirtyM = true
	}
	sk := skNone
	if in.stage == StIPXE {
		sk = skIPXE
		if n := len(m.Boots); n > 0 && chainPath(m.Boots[n-1].Chain) == t.Path {
			// the default chain target is an iPXE binary: a step of the boot
			sk = skNone
		}
	}
	b := e.boot(m, t.T, sk)
	if b.IP == "" || in.hostsMAC == mac {
		// the first request's address, or the one that names the machine
		b.IP = t.IP
	}
	if in.platform != "" {
		if b.Platform == "" || in.platform == PfPi && b.Platform == PfARM64 {
			b.Platform = in.platform
		}
	}
	if in.firmware != "" && b.Firmware == "" {
		b.Firmware = in.firmware
	}
	if b.Platform == PfPi && b.Firmware == "" && t.Path == "ipxe/snponly-arm64.efi" && t.Result == "sent" {
		b.Firmware = FwUEFI
	}
	inheritModel(m, b)
	stage := b.inStage(t.T)
	if stage && len(b.stageFiles) < eventsPerBoot {
		// the model is decided from the stage's files of the boot's own
		// address (stageModel, in touch)
		b.stageFiles = append(b.stageFiles, stageFile{T: t.T, IP: t.IP, Path: t.Path, Stage: in.stage, Model: in.piModel})
	}
	switch {
	case in.piModel == "", stage:
	case b.PiModel == "":
		b.PiModel, b.ModelBy = in.piModel, ModelFileName
	}
	if in.stage >= StIPXE {
		b.setROMPhase(false, t.T)
	}
	if in.stage == StBoot && (b.Default || b.HostRan || b.MBAsked) {
		// boot.ipxe again in the same boot (chained by hand from the iPXE
		// shell, or by a script that came back): the decision is made anew,
		// and what the earlier round decided no longer says what booted
		b.Default, b.HostRan, b.MBAsked, b.MBMatch, b.Chained = false, false, false, nil, ""
	}
	switch in.decided {
	case "host script":
		b.HostRan = true
	case "Matchbox":
		b.MBAsked = true
	}
	if in.marker != "" {
		b.Markers = append(b.Markers, in.marker)
		in.desc = "marker: " + markerText(in.marker)
	}
	if b.Chain != "" && t.Result == "sent" && chainPath(b.Chain) == t.Path {
		b.Default = true
		in.desc = "default chain target " + t.Path
	}
	if in.stage == StChain && t.Result == "sent" {
		if t.Path == "ipxe/menu.ipxe" {
			b.MenuAsk = true
		} else {
			b.Chained = t.Path
		}
	}
	b.add(Event{T: t.T, Stage: in.stage, Src: "tftp", Text: in.desc})
	e.touch(m, b, t.T)
	return true
}

// refusedInStage notes that a request from another address in the seconds of
// a machine's firmware stage was not joined to it: the stage then had two
// addresses, and which one is the board's is for its own word to tell
// (stageAddress), not for the order of the requests.
func (e *Engine) refusedInStage(mac string, t *TFTPEvent) {
	m := e.Machines[mac]
	if m == nil || len(m.Boots) == 0 {
		return
	}
	b := m.Boots[len(m.Boots)-1]
	if !b.inStage(t.T) {
		return
	}
	for _, ip := range b.stageOthers {
		if ip == t.IP {
			return
		}
	}
	b.stageOthers = append(b.stageOthers, t.IP)
	e.stageModel(m, b)
	e.dirtyH = true
}

// chainPath is the TFTP path of a tftp:// chain target ("" otherwise).
func chainPath(chain string) string {
	u, err := url.Parse(chain)
	if err != nil || u.Scheme != "tftp" {
		return ""
	}
	return strings.TrimPrefix(path.Clean(u.Path), "/")
}

func (e *Engine) addMatchbox(ev *MatchboxEvent) {
	switch {
	case ev.Path == "/ipxe" && ev.MAC != "" && ev.Labels["menu"] != "":
		// an entry picked in the boot menu. Not the machine's own request:
		// its labels are kept as they were, and so is what decided the boot
		// before the menu.
		m := e.machine(ev.MAC, ev.T)
		b := e.boot(m, ev.T, skNone)
		text := "Matchbox: no group for the boot menu entry " + ev.Labels["menu"]
		if ev.Matched {
			text = "Matchbox answered the boot menu entry " + ev.Labels["menu"] + " with a profile"
			b.Menu = ev.Labels["menu"]
			e.recentMB = append(e.recentMB, mbRecent{ev.T, ev.MAC})
		}
		b.add(Event{T: ev.T, Stage: StDecision, Src: "matchbox", Text: text})
		e.touch(m, b, ev.T)
	case ev.Path == "/ipxe" && ev.MAC != "":
		m := e.machine(ev.MAC, ev.T)
		m.Labels = ev.Labels
		m.LabelsSeen = ev.T
		e.dirtyM = true
		b := e.boot(m, ev.T, skNone)
		b.MBAsked = true
		matched := ev.Matched
		b.MBMatch = &matched
		text := "Matchbox: no matching group"
		st := StDecision
		if matched {
			text = "Matchbox answered with a profile"
			e.recentMB = append(e.recentMB, mbRecent{ev.T, ev.MAC})
		}
		if b.Platform == "" {
			switch ev.Labels["arch"] {
			case "arm64":
				b.Platform = PfARM64
			case "x86_64":
				b.Platform = PfX86UEFI
			case "i386":
				b.Platform = PfX86BIOS
			}
		}
		b.add(Event{T: ev.T, Stage: st, Src: "matchbox", Text: text})
		e.touch(m, b, ev.T)
	case ev.MAC != "":
		m := e.machine(ev.MAC, ev.T)
		b := e.boot(m, ev.T, skNone)
		b.add(Event{T: ev.T, Stage: StKernel, Src: "matchbox", Text: "Matchbox " + ev.Path})
		e.touch(m, b, ev.T)
	case strings.HasPrefix(ev.Path, "/assets/"):
		// no MAC or address in the line: given to the one machine that got
		// a profile from Matchbox in the 5 minutes before, if exactly one
		macs := map[string]bool{}
		for _, r := range e.recentMB {
			if !r.T.After(ev.T) && ev.T.Sub(r.T) <= 5*time.Minute {
				macs[r.MAC] = true
			}
		}
		if len(macs) != 1 {
			return
		}
		for mac := range macs {
			m := e.machine(mac, ev.T)
			b := e.boot(m, ev.T, skNone)
			b.add(Event{T: ev.T, Stage: StKernel, Src: "matchbox", Text: "Matchbox " + ev.Path + " (by time: the only machine served then)"})
			e.touch(m, b, ev.T)
		}
	}
}

// address returns the entry of ip among the addresses without a MAC, made
// (first seen at t) when there is none.
func (e *Engine) address(ip string, t time.Time) *Address {
	a := e.Unknown[ip]
	if a == nil {
		if len(e.Unknown) >= maxUnknown {
			var oldest string
			for ip, x := range e.Unknown {
				if oldest == "" || x.Last.Before(e.Unknown[oldest].Last) {
					oldest = ip
				}
			}
			delete(e.Unknown, oldest)
		}
		a = &Address{IP: ip, First: t, Last: t}
		e.Unknown[ip] = a
	}
	return a
}

func (e *Engine) addUnknown(t *TFTPEvent) {
	a := e.address(t.IP, t.T)
	a.Requests++
	if t.T.After(a.Last) {
		a.Last = t.T
	}
	a.Paths = append(a.Paths, t.Path)
	if len(a.Paths) > 10 {
		a.Paths = a.Paths[len(a.Paths)-10:]
	}
	e.dirtyH = true
}

// srcStatus: an event from the nfs or iscsi status file.
const srcStatus = "status"

// Observe applies what the nfs and iscsi status files show: each NFS client
// and each iSCSI connection is a sighting, given to one machine's last boot
// at most (statusBoot). logUpTo is the time up to which the logs have been
// handed to Ingest (zero: all of them). The status files are read as they
// are now, the log only up to a few seconds ago, so a sighting is applied
// only once the log has caught up with it: otherwise it lands before the log
// lines of the same seconds (U-Boot's DHCP request before iPXE's own nfs://
// read), or is joined by the address before the log shows the boot that now
// has it. It also waits while a TFTP request from its address, of its second
// or before, waits to be joined (joinWaits). The first time seen for a client
// or connection waits; one that goes on is seen again later.
func (e *Engine) Observe(nfs *NFSStatus, iscsi *ISCSIStatus, logUpTo time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	wait := func(key string, s sighting) {
		if _, ok := e.statusWait[key]; !ok && s.IP != "" && !s.T.IsZero() {
			e.statusWait[key] = s
		}
	}
	if nfs != nil {
		for _, c := range nfs.Clients {
			wait("nfs "+c.IP, nfsSighting(c.IP, c.NFSv3, c.NFSv4, c.LastSeen))
		}
	}
	if iscsi != nil {
		for _, d := range iscsi.Disks {
			for _, c := range d.Connected {
				wait("iscsi "+d.Name+" "+c.Initiator+" "+c.IP, iscsiSighting(iscsi.Updated, d.Name, c.Initiator, c.IP))
			}
		}
	}
	var ready []string
	for k, s := range e.statusWait {
		if (logUpTo.IsZero() || s.T.Before(logUpTo)) && !e.joinWaits(s.IP, s.T) {
			ready = append(ready, k)
		}
	}
	sort.Slice(ready, func(i, j int) bool {
		a, b := e.statusWait[ready[i]], e.statusWait[ready[j]]
		return a.T.Before(b.T) || a.T.Equal(b.T) && ready[i] < ready[j]
	})
	for _, k := range ready {
		e.seen(e.statusWait[k])
		delete(e.statusWait, k)
	}
}

// nfsSighting: a client of the nfs status, at its last request.
func nfsSighting(ip string, v3, v4 bool, lastSeen time.Time) sighting {
	v := "NFSv4"
	if v3 && !v4 {
		v = "NFSv3"
	}
	return sighting{IP: ip, T: lastSeen, Text: "NFS client seen (" + v + ")",
		Note: ", last request " + lastSeen.Format("15:04:05")}
}

// iscsiSighting: a connection of the iscsi status. It has no time of its
// own: it is there when the file was written.
func iscsiSighting(updated time.Time, disk, initiator, ip string) sighting {
	var macs []string
	for _, n := range []string{initiator, disk} {
		if mac := macInName(n); mac != "" {
			macs = append(macs, mac)
		}
	}
	return sighting{IP: ip, T: updated, Text: "iSCSI disk " + disk + " connected (" + initiator + ")", MACs: macs}
}

// joinWaits: a TFTP request from ip, at t or before, has been handed over but
// waits to be joined (Ingest retries it for pendingMax of log time, until a
// later line names its machine). A sighting from that address waits for it:
// the request can start or extend the boot the sighting belongs to, and the
// log's lines of a second come before a status file's sighting of it.
func (e *Engine) joinWaits(ip string, t time.Time) bool {
	for _, it := range e.pending {
		if it.tftp != nil && it.tftp.IP == ip && !it.T.After(t) {
			return true
		}
	}
	return false
}

// macHyp: a MAC written lower- or upper-case with hyphens, as iPXE's
// ${mac:hexhyp} writes it into disk and initiator names: six groups, not
// part of a longer run of hex groups ("debian-02-00-00-00-00-01" yes,
// "0a-02-00-00-00-00-01" no).
var macHyp = regexp.MustCompile(`(?i)(?:^-?|[^0-9a-f-]|[^0-9a-f]-)([0-9a-f]{2}(?:-[0-9a-f]{2}){5})(?:$|[^0-9a-f-]|-[^0-9a-f]|-$)`)

// macInName: the MAC an iSCSI disk or initiator name carries
// ("debian-02-00-00-00-00-01", "iqn.2026-11.pxe.stack:client-02-00-00-00-00-01"),
// or "".
func macInName(s string) string {
	if m := macHyp.FindStringSubmatch(s); m != nil {
		return normMAC(m[1])
	}
	return ""
}

// seen applies one sighting: to the boot statusBoot picks, or under its
// address when it picks none.
func (e *Engine) seen(s sighting) {
	b, list := e.statusBoot(s)
	switch {
	case b != nil:
		b.Root = s.Text
		b.add(Event{T: s.T, Stage: StRoot, Src: srcStatus, Text: s.Text + s.Note})
		e.dirtyH = true
	case list:
		e.unknownRoot(s)
	}
}

// statusBoot decides which machine a status file's sighting belongs to, for
// the nfs and the iscsi status alike. It returns the boot to add it to; or
// list: give it to no machine and list it under its address; or neither:
// leave it out.
//
// A record that names a machine (an iSCSI initiator or disk named after the
// MAC) is that machine's: it goes to the machine's last boot, however long
// after the boot it is seen (a machine runs from its iSCSI disk for days, and
// its session can log in again). Otherwise only the address is known, and an
// address can be shared (virtual machines that reach the network through the
// host that runs them) or change hands, so the sighting goes to one machine
// at most: the one whose last boot at that address was seen last, and only
// in that boot's time (inBootTime). Either way a sighting from before the
// boot started is an earlier one, already applied or not the boot's, and a
// boot that already shows the sighting keeps it (a root in use for days).
func (e *Engine) statusBoot(s sighting) (b *Boot, list bool) {
	_, b, named := e.statusCandidate(s)
	switch {
	case b == nil:
		return nil, true
	case b.shows(s.Text), s.T.Before(b.Start):
		return nil, false
	case named || inBootTime(b, s.T):
		return b, false
	}
	return nil, true
}

// statusCandidate: the machine a sighting can belong to, and its last boot:
// the first machine the record names that has a boot here (named), else
// none when the record names a machine, else the machine whose last boot at
// the sighting's address was seen last.
func (e *Engine) statusCandidate(s sighting) (m *Machine, b *Boot, named bool) {
	for _, mac := range s.MACs {
		if x := e.Machines[mac]; x != nil && len(x.Boots) > 0 {
			return x, x.Boots[len(x.Boots)-1], true
		}
	}
	if len(s.MACs) > 0 {
		// the record names a machine that has no boot here: not one
		// that had its address
		return nil, nil, false
	}
	for _, x := range e.Machines {
		if len(x.Boots) == 0 {
			continue
		}
		xb := x.Boots[len(x.Boots)-1]
		bip := xb.IP
		if bip == "" {
			bip = x.IP
		}
		if bip != s.IP {
			continue
		}
		if b == nil || xb.End.After(b.End) || xb.End.Equal(b.End) && xb.Start.After(b.Start) ||
			xb.End.Equal(b.End) && xb.Start.Equal(b.Start) && x.MAC > m.MAC {
			m, b = x, xb
		}
	}
	return m, b, false
}

// statusMachine: the machine a client or connection the status files list
// now belongs to, for the pages that list them (the Roots and Disks pages),
// by the rule statusBoot gives it to a boot by: the machine the record
// names; else the machine whose last boot at the address was seen last,
// when the boot shows the sighting already or the sighting falls in the
// boot's time; else none. Not the address's newest binding: an address can
// be shared or have changed hands, and a binding stays the newest however
// old it is.
func (e *Engine) statusMachine(s sighting) *Machine {
	m, b, named := e.statusCandidate(s)
	switch {
	case b == nil:
		return nil
	case named, b.shows(s.Text), inBootTime(b, s.T):
		return m
	}
	return nil
}

// inBootTime: t falls in the boot's time, from its start to bootGap after its
// last event (the gap after which a new boot starts). The one window for a
// status file's sighting that only its address joins to a boot.
func inBootTime(b *Boot, t time.Time) bool {
	return !t.Before(b.Start) && !t.After(b.End.Add(bootGap))
}

// shows: the boot already has this sighting (two disks of one machine, or an
// NFS root beside an iSCSI disk, are each added once and not again in turn).
func (b *Boot) shows(text string) bool {
	if b.Root == text {
		return true
	}
	for _, ev := range b.Events {
		if ev.Src == srcStatus && strings.HasPrefix(ev.Text, text) {
			return true
		}
	}
	return false
}

// unknownRoot lists a sighting that belongs to no machine under its address.
// A client that keeps reading moves its last request on, a connection that
// lasts its time seen: the history is written again when the text changes
// or a minute has passed.
func (e *Engine) unknownRoot(s sighting) {
	a := e.address(s.IP, s.T)
	if a.Root != s.Text || s.T.Sub(a.RootSeen) > time.Minute {
		e.dirtyH = true
	}
	if a.Root != s.Text || s.T.After(a.RootSeen) {
		a.Root, a.RootSeen = s.Text, s.T
	}
	if s.T.After(a.Last) {
		a.Last = s.T
	}
	if s.T.Before(a.First) {
		a.First = s.T
	}
}

// Learn the neighbour table: valid from now.
func (e *Engine) LearnARP(entries []arpEntry, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range entries {
		e.bind(a.IP, a.MAC, now, srcNeighbour)
	}
}

// decidedText: what the boot's log says decided it.
func (b *Boot) decidedText() string {
	var s string
	switch {
	case b.Menu != "":
		s = "boot menu entry " + b.Menu
	case b.MenuAsk && !b.Default:
		s = "boot menu"
		if b.HostRan {
			s += ", after the host script returned"
		}
	case b.Default || (b.Stage >= StChain && !b.HostRan && (b.MBMatch == nil || !*b.MBMatch)):
		s = "default"
		if b.MBMatch != nil && !*b.MBMatch {
			s += " (no Matchbox group)"
		}
		if b.MenuAsk {
			// the log cannot tell these apart: the ui's answer is not in it
			s += ", picked in the boot menu or the ui gave no menu"
		}
		if b.HostRan {
			s += ", after the host script returned"
		}
	case b.MBMatch != nil && *b.MBMatch:
		s = "Matchbox profile"
		if b.HostRan {
			s += ", after the host script returned"
		}
	case b.HostRan:
		s = "host script"
	case b.MBAsked:
		s = "Matchbox asked"
	}
	return s
}

// gotTo: the furthest stage, in words, with the last marker.
func (b *Boot) gotTo() string {
	s := stageNames[b.Stage]
	switch b.Stage {
	case StDecision:
		switch {
		case b.MBMatch != nil && *b.MBMatch:
			s = "Matchbox profile served"
		case b.MBMatch != nil:
			s = "Matchbox asked, no group"
		case b.HostRan:
			s = "host script ran"
		case b.MBAsked:
			s = "Matchbox asked"
		}
	case StChain:
		if b.MenuAsk && !b.Default && b.Chained == "" {
			s = "boot menu asked for"
		} else if b.Default {
			s = "default chain loaded"
		} else if b.Chained != "" {
			s = "chained " + path.Base(b.Chained)
		}
	case StFirmware:
		if b.Firmware != "" {
			s = "firmware files (" + b.Firmware + ")"
		}
	case StRoot:
		s = b.Root
	}
	if n := len(b.Markers); n > 0 {
		s += "; " + markerText(b.Markers[n-1])
	}
	return s
}
