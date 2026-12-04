package main

import (
	"net"
	"strconv"
	"strings"
	"time"
)

// The dnsmasq log as dnsmasq writes it with --log-facility=<file>:
//
//	Dec  4 00:04:05 dnsmasq-dhcp[1]: 1034946332 vendor class: PXEClient:Arch:00011:UNDI:003010
//	Dec  4 00:04:05 dnsmasq-tftp[1]: sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71
//
// Syslog-style time without a year, in the container's time zone (UTC in the
// dnsmasq image). The year is inferred (yearState).

// yearState infers the year of syslog-style times. The first time of a file is
// put in the year of the reference time (the file's modification time), or the
// year before when that would put it more than two days after the reference.
// After that the year goes up by one whenever a time falls more than 180 days
// before the previous one (December to January).
type yearState struct {
	Ref  time.Time `json:"-"`
	Last time.Time `json:"last"`
}

func (y *yearState) resolve(month time.Month, day, hh, mm, ss int) time.Time {
	if !y.Last.IsZero() {
		t := time.Date(y.Last.Year(), month, day, hh, mm, ss, 0, time.UTC)
		if t.Before(y.Last.AddDate(0, 0, -180)) {
			t = t.AddDate(1, 0, 0)
		}
		y.Last = t
		return t
	}
	ref := y.Ref
	if ref.IsZero() {
		ref = time.Now().UTC()
	}
	t := time.Date(ref.Year(), month, day, hh, mm, ss, 0, time.UTC)
	if t.After(ref.Add(48 * time.Hour)) {
		t = t.AddDate(-1, 0, 0)
	}
	y.Last = t
	return t
}

var months = map[string]time.Month{"Jan": 1, "Feb": 2, "Mar": 3, "Apr": 4, "May": 5, "Jun": 6,
	"Jul": 7, "Aug": 8, "Sep": 9, "Oct": 10, "Nov": 11, "Dec": 12}

// dnsLine is one parsed log line.
type dnsLine struct {
	T        time.Time
	Facility string // "dhcp", "tftp" or "" (other dnsmasq lines)
	Msg      string // text after "dnsmasq-xxx[pid]: "
}

func atoi2(s string) (int, bool) {
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// parseDnsmasqLine parses one line of the file format. Lines of other programs
// and unparseable lines return ok=false.
func parseDnsmasqLine(line string, y *yearState) (dnsLine, bool) {
	var l dnsLine
	if len(line) < 16 || line[3] != ' ' || line[15] != ' ' {
		return l, false
	}
	mon, ok := months[line[0:3]]
	if !ok {
		return l, false
	}
	day, ok1 := atoi2(line[4:6])
	hh, ok2 := atoi2(line[7:9])
	mm, ok3 := atoi2(line[10:12])
	ss, ok4 := atoi2(line[13:15])
	if !(ok1 && ok2 && ok3 && ok4) || line[9] != ':' || line[12] != ':' {
		return l, false
	}
	rest := strings.TrimLeft(line[16:], " ")
	// an optional host name before the program name (syslog style)
	if !strings.HasPrefix(rest, "dnsmasq") {
		if i := strings.IndexByte(rest, ' '); i > 0 && strings.HasPrefix(rest[i+1:], "dnsmasq") {
			rest = rest[i+1:]
		} else {
			return l, false
		}
	}
	prog, msg, ok := strings.Cut(rest, ": ")
	if !ok {
		return l, false
	}
	if i := strings.IndexByte(prog, '['); i >= 0 {
		prog = prog[:i]
	}
	switch prog {
	case "dnsmasq-dhcp":
		l.Facility = "dhcp"
	case "dnsmasq-tftp":
		l.Facility = "tftp"
	case "dnsmasq":
	default:
		return l, false
	}
	l.T = y.resolve(mon, day, hh, mm, ss)
	l.Msg = msg
	return l, true
}

// DHCPEvent is one ProxyDHCP answer of dnsmasq (a "PXE(<if>) ..." line) with
// the classes the request carried and the tags and boot file of the answer.
type DHCPEvent struct {
	T        time.Time `json:"t"`
	MAC      string    `json:"mac"`
	IP       string    `json:"ip,omitempty"` // only in requests to port 4011
	Vendor   string    `json:"vendor,omitempty"`
	User     string    `json:"user,omitempty"`
	Arch     int       `json:"arch"` // client architecture from the vendor class; -1 unknown
	Tags     []string  `json:"tags,omitempty"`
	Bootfile string    `json:"bootfile,omitempty"`
	Port4011 bool      `json:"port4011,omitempty"`
	XID      string    `json:"-"`
	Seq      int64     `json:"-"` // line number of the PXE line
}

func (e *DHCPEvent) hasTag(t string) bool {
	for _, x := range e.Tags {
		if x == t {
			return true
		}
	}
	return false
}

// TFTPEvent is one TFTP request result.
type TFTPEvent struct {
	T      time.Time
	IP     string
	Path   string // relative to the TFTP root
	Result string // "sent", "not found", "failed"
}

// dhcpAssembler turns DHCP lines into DHCPEvents. The lines of one request
// share its transaction number (xid); a new request of the same client may
// reuse it, so an event is made at each "PXE(...)" line and the tags and
// boot file lines that follow are added to it.
type dhcpAssembler struct {
	tx map[string]*dhcpTx
}

type dhcpTx struct {
	vendor, user string
	ev           *DHCPEvent
	last         time.Time
}

func newDHCPAssembler() *dhcpAssembler { return &dhcpAssembler{tx: map[string]*dhcpTx{}} }

func parseArch(vendor string) int {
	// PXEClient:Arch:00007:UNDI:003001
	if i := strings.Index(vendor, "Arch:"); i >= 0 && len(vendor) >= i+10 {
		if n, err := strconv.Atoi(vendor[i+5 : i+10]); err == nil {
			return n
		}
	}
	return -1
}

func normMAC(s string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return ""
	}
	return hw.String()
}

// line feeds one DHCP line; finished events are returned.
func (a *dhcpAssembler) line(t time.Time, msg string, seq int64) []DHCPEvent {
	xid, text, ok := strings.Cut(msg, " ")
	if !ok {
		return nil
	}
	if _, err := strconv.ParseUint(xid, 10, 64); err != nil {
		return nil
	}
	tx := a.tx[xid]
	if tx == nil {
		tx = &dhcpTx{}
		a.tx[xid] = tx
	}
	tx.last = t
	var out []DHCPEvent
	flush := func() {
		if tx.ev != nil {
			out = append(out, *tx.ev)
			tx.ev = nil
		}
	}
	switch {
	case strings.HasPrefix(text, "available DHCP subnet"):
		// first line of every request
		flush()
		tx.vendor, tx.user = "", ""
	case strings.HasPrefix(text, "vendor class: "):
		tx.vendor = strings.TrimPrefix(text, "vendor class: ")
	case strings.HasPrefix(text, "user class: "):
		tx.user = strings.TrimPrefix(text, "user class: ")
	case strings.HasPrefix(text, "PXE("):
		flush()
		_, rest, _ := strings.Cut(text, ") ")
		f := strings.Fields(rest)
		ev := &DHCPEvent{T: t, Vendor: tx.vendor, User: tx.user, Arch: parseArch(tx.vendor), XID: xid, Seq: seq}
		for _, w := range f {
			if m := normMAC(w); m != "" && ev.MAC == "" {
				ev.MAC = m
			} else if ip := net.ParseIP(w); ip != nil && ip.To4() != nil && ev.IP == "" {
				ev.IP = ip.String()
			}
		}
		if len(f) >= 3 && ev.IP != "" {
			ev.Port4011 = true
			ev.Bootfile = f[len(f)-1]
		}
		if ev.MAC != "" {
			tx.ev = ev
		}
	case strings.HasPrefix(text, "tags: "):
		if tx.ev != nil {
			for _, tag := range strings.Split(strings.TrimPrefix(text, "tags: "), ",") {
				if tag = strings.TrimSpace(tag); tag != "" {
					tx.ev.Tags = append(tx.ev.Tags, tag)
				}
			}
		}
	case strings.HasPrefix(text, "bootfile name: "):
		if tx.ev != nil {
			tx.ev.Bootfile = strings.TrimPrefix(text, "bootfile name: ")
		}
	}
	return out
}

// flush returns the events whose last line is older than idle before now (or
// all with idle < 0) and forgets idle transactions.
func (a *dhcpAssembler) flush(now time.Time, idle time.Duration) []DHCPEvent {
	var out []DHCPEvent
	for xid, tx := range a.tx {
		if idle >= 0 && now.Sub(tx.last) < idle {
			continue
		}
		if tx.ev != nil {
			out = append(out, *tx.ev)
		}
		delete(a.tx, xid)
	}
	return out
}

const tftpRootInLog = "/var/lib/tftpboot/"

func tftpRel(p string) string {
	if strings.HasPrefix(p, tftpRootInLog) {
		return p[len(tftpRootInLog):]
	}
	return strings.TrimLeft(p, "/")
}

// parseTFTP reads a dnsmasq-tftp message.
func parseTFTP(t time.Time, msg string) (TFTPEvent, bool) {
	e := TFTPEvent{T: t}
	switch {
	case strings.HasPrefix(msg, "sent "):
		p, ip, ok := cutLast(msg[5:], " to ")
		if !ok {
			return e, false
		}
		e.Path, e.IP, e.Result = tftpRel(p), ip, "sent"
	case strings.HasPrefix(msg, "failed sending "):
		p, ip, ok := cutLast(msg[15:], " to ")
		if !ok {
			return e, false
		}
		e.Path, e.IP, e.Result = tftpRel(p), ip, "failed"
	case strings.HasPrefix(msg, "file ") && strings.Contains(msg, " not found for "):
		p, ip, ok := cutLast(msg[5:], " not found for ")
		if !ok {
			return e, false
		}
		e.Path, e.IP, e.Result = tftpRel(p), ip, "not found"
	default:
		return e, false
	}
	if net.ParseIP(e.IP) == nil {
		return e, false
	}
	return e, true
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], strings.TrimSpace(s[i+len(sep):]), true
}
