// Command pxe-ui shows a network-boot deployment (dnsmasq ProxyDHCP and TFTP,
// optional Matchbox, NFS and iSCSI services) as web pages and a JSON API:
// the machines that boot from it, what decides each machine's boot, how far
// its boots got, the NFS roots, the iSCSI disks and the deployed versions.
// It only reads the deployment's data; the one thing it writes is its own
// data directory (machine names and notes, the boot history).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/vholck/pxe-builds/ui-build/internal/store"
)

var version = "dev" // set at build time (-ldflags -X main.version=...)

// What built this program, for its own build record (records.go). Set at
// build time like version; the defaults are those of a build by hand.
var (
	builtRepository = "unknown"
	builtCommit     = "unknown"
	builtRun        = "by hand"
)

const (
	machinesFileName = "machines.json"
	historyFileName  = "history.json"
)

// machinesSaved is machines.json: the machine list.
type machinesSaved struct {
	Version  int                 `json:"version"`
	Machines map[string]*Machine `json:"machines"`
}

// historySaved is history.json: boots and what is needed to go on reading.
type historySaved struct {
	Version      int                   `json:"version"`
	Boots        map[string][]*Boot    `json:"boots"`
	Unknown      map[string]*Address   `json:"addresses_without_mac"`
	Bindings     []Binding             `json:"bindings"`
	Serials      map[string]string     `json:"pi_serials"`
	Logs         map[string]*TailState `json:"logs"`
	DefaultChain string                `json:"default_chain,omitempty"`
}

// machinesFile copies the machine list; call with the engine locked.
func (a *App) machinesFile() machinesSaved {
	s := machinesSaved{Version: 1, Machines: map[string]*Machine{}}
	for k, m := range a.eng.Machines {
		c := *m
		s.Machines[k] = &c
	}
	return s
}

func (a *App) historyFile() historySaved {
	h := historySaved{Version: 1, Boots: map[string][]*Boot{}, Unknown: a.eng.Unknown,
		Bindings: a.eng.Bindings, Serials: a.eng.Serials, Logs: a.eng.Logs, DefaultChain: a.eng.DefaultChain}
	for k, m := range a.eng.Machines {
		if len(m.Boots) > 0 {
			h.Boots[k] = m.Boots
		}
	}
	return h
}

func (a *App) load() {
	var ms machinesSaved
	if err := a.store.Load(machinesFileName, &ms); err != nil && !store.IsNotExist(err) {
		log.Printf("[ui] %s: %v (starting with an empty machine list)", machinesFileName, err)
	}
	var h historySaved
	if err := a.store.Load(historyFileName, &h); err != nil && !store.IsNotExist(err) {
		log.Printf("[ui] %s: %v (reading the logs again from the start)", historyFileName, err)
		h = historySaved{}
	}
	e := a.eng
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, m := range ms.Machines {
		if m == nil {
			continue
		}
		m.MAC = k
		e.Machines[k] = m
	}
	for k, bs := range h.Boots {
		m := e.Machines[k]
		if m == nil {
			m = &Machine{MAC: k}
			e.Machines[k] = m
		}
		m.Boots = bs
	}
	if h.Unknown != nil {
		e.Unknown = h.Unknown
	}
	e.Bindings = h.Bindings
	if h.Serials != nil {
		e.Serials = h.Serials
	}
	if h.Logs != nil {
		e.Logs = h.Logs
	}
	e.DefaultChain = h.DefaultChain
}

// save writes what changed.
func (a *App) save() {
	e := a.eng
	e.mu.Lock()
	var ms *machinesSaved
	var hs *historySaved
	if e.dirtyM {
		x := a.machinesFile()
		ms = &x
		e.dirtyM = false
	}
	if e.dirtyH {
		x := a.historyFile()
		hs = &x
		e.dirtyH = false
	}
	// encode under the lock: the maps are shared with the engine
	var err1, err2 error
	if ms != nil {
		err1 = a.store.Save(machinesFileName, ms)
	}
	if hs != nil {
		err2 = a.store.Save(historyFileName, hs)
	}
	e.mu.Unlock()
	for _, err := range []error{err1, err2} {
		if err != nil {
			log.Printf("[ui] saving state: %v", err)
		}
	}
}

// poller reads the logs, the neighbour table and the status files.
type poller struct {
	a        *App
	dnsTail  *tailer
	mbTail   *tailer
	dhcp     *dhcpAssembler
	mbParser *matchboxParser
	seq      int64
	buf      []item // parsed, waiting until every earlier line is complete
}

func newPoller(a *App) *poller {
	p := &poller{a: a, dhcp: newDHCPAssembler(), mbParser: &matchboxParser{}}
	e := a.eng
	e.mu.Lock()
	for _, n := range []string{"dnsmasq", "matchbox"} {
		if e.Logs[n] == nil {
			e.Logs[n] = &TailState{}
		}
	}
	p.dnsTail = &tailer{dir: a.cfg.Paths.Log, name: "dnsmasq.log", st: *e.Logs["dnsmasq"]}
	p.mbTail = &tailer{dir: a.cfg.Paths.Log, name: "matchbox.log", st: *e.Logs["matchbox"]}
	e.mu.Unlock()
	return p
}

// once runs one poll. final=true flushes everything pending (tests).
func (p *poller) once(final bool) {
	a := p.a
	now := a.now()
	if pn := productName(a.cfg.Paths.TFTP); pn != "" {
		a.eng.mu.Lock()
		a.eng.ProductName = pn
		a.eng.mu.Unlock()
	}
	a.eng.LearnARP(readARP(a.cfg.Paths.Proc), now)

	items := p.buf
	p.buf = nil
	for _, c := range p.dnsTail.poll() {
		y := &p.dnsTail.st.Year
		if y.Last.IsZero() {
			y.Ref = c.modTime.UTC()
		}
		for _, line := range c.lines {
			p.seq++
			l, ok := parseDnsmasqLine(line, y)
			if !ok {
				continue
			}
			switch l.Facility {
			case "dhcp":
				for _, ev := range p.dhcp.line(l.T, l.Msg, p.seq) {
					ev := ev
					items = append(items, item{T: ev.T, Seq: ev.Seq, dhcp: &ev})
				}
			case "tftp":
				if ev, ok := parseTFTP(l.T, l.Msg); ok {
					items = append(items, item{T: ev.T, Seq: p.seq, tftp: &ev})
				}
			}
		}
	}
	idle := 3 * time.Second
	if final {
		idle = -1
	}
	// dnsmasq writes all lines of a request at once: a transaction quiet
	// for 3 s (wall time) is complete
	for _, ev := range p.dhcp.flush(now, idle) {
		ev := ev
		items = append(items, item{T: ev.T, Seq: ev.Seq, dhcp: &ev})
	}
	for _, c := range p.mbTail.poll() {
		for _, line := range c.lines {
			p.seq++
			for _, ev := range p.mbParser.line(line) {
				ev := ev
				items = append(items, item{T: ev.T, Seq: p.seq, mb: &ev})
			}
		}
	}
	for _, ev := range p.mbParser.flush(now, idle) {
		ev := ev
		items = append(items, item{T: ev.T, Seq: p.seq, mb: &ev})
	}
	// Hand over only events older than every request still open, so the
	// engine sees them in log order (a boot's first DHCP request before the
	// TFTP requests that follow it). The status files wait for the same
	// mark (zero: everything was handed over).
	var wm time.Time
	if !final {
		wm = now.Add(-5 * time.Second)
		for _, tx := range p.dhcp.tx {
			if tx.ev != nil && tx.ev.T.Before(wm) {
				wm = tx.ev.T
			}
		}
		if p.mbParser.pending != nil && p.mbParser.pending.T.Before(wm) {
			wm = p.mbParser.pending.T
		}
		var ready []item
		for _, it := range items {
			// (a log time far ahead of the clock, a dnsmasq not logging
			// in UTC, is not held back)
			if it.T.Before(wm) || it.T.After(now.Add(2*time.Minute)) {
				ready = append(ready, it)
			} else {
				p.buf = append(p.buf, it)
			}
		}
		items = ready
	}
	a.eng.Ingest(items, now, final)

	var nfs NFSStatus
	var iscsi ISCSIStatus
	var np *NFSStatus
	var ip *ISCSIStatus
	if readStatus(a.cfg.Paths.NFS, &nfs) == "ok" {
		np = &nfs
	}
	if readStatus(a.cfg.Paths.ISCSI, &iscsi) == "ok" {
		ip = &iscsi
	}
	a.eng.Observe(np, ip, wm)

	a.eng.mu.Lock()
	ds, ms := p.dnsTail.st, p.mbTail.st
	if *a.eng.Logs["dnsmasq"] != ds || *a.eng.Logs["matchbox"] != ms {
		a.eng.dirtyH = true
	}
	*a.eng.Logs["dnsmasq"], *a.eng.Logs["matchbox"] = ds, ms
	a.eng.mu.Unlock()
	a.save()
}

func newApp(cfg Config) (*App, error) {
	st, err := store.Open(cfg.Paths.Data, cfg.PUID, cfg.PGID)
	if err != nil {
		return nil, err
	}
	a := &App{cfg: cfg, eng: newEngine(cfg.BootsPerHost), store: st, started: time.Now().UTC(), version: version,
		now: func() time.Time { return time.Now().UTC() }}
	a.load()
	return a, nil
}

func healthcheck() int {
	if os.Getenv("UI_ENABLED") != "1" {
		return 0
	}
	port := os.Getenv("UI_PORT")
	if port == "" {
		port = "8082"
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return 1
	}
	return 0
}

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if os.Getenv("UI_ENABLED") != "1" {
		v := os.Getenv("UI_ENABLED")
		if v == "" {
			v = "0"
		}
		log.Printf("[ui] UI_ENABLED=%s: not started", v)
		<-ctx.Done()
		return
	}
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("[ui] %v", err)
	}
	a, err := newApp(cfg)
	if err != nil {
		log.Fatalf("[ui] data directory %s: %v", cfg.Paths.Data, err)
	}
	if err := dropPrivileges(cfg.PUID, cfg.PGID); err != nil {
		log.Fatalf("[ui] switching to %d:%d: %v", cfg.PUID, cfg.PGID, err)
	}
	// after the switch, so that the files belong to PUID:PGID; never fatal
	if err := a.writeOwnRecords(); err != nil {
		log.Printf("[ui] could not write the records in %s/build-info/%s: %v", cfg.Paths.Data, ownImage, err)
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		log.Fatalf("[ui] %v", err)
	}
	log.Printf("[ui] pxe-ui %s, instance %q, port %d, clients %s, running as %d:%d", version, cfg.Instance, cfg.Port, cfg.ClientsText, os.Getuid(), os.Getgid())
	srv := &http.Server{Handler: a.handler(), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[ui] %v", err)
		}
	}()

	p := newPoller(a)
	p.once(false)
	tick := time.NewTicker(time.Duration(cfg.PollSeconds) * time.Second)
	defer tick.Stop()
	netTick := 0
	exit := 0
loop:
	for {
		select {
		case <-ctx.Done():
			log.Printf("[ui] stopping")
			break loop
		case <-tick.C:
			p.once(false)
			netTick++
			// in another container's network (network_mode: service:dnsmasq):
			// when that container restarts, this one keeps only lo; exit so
			// the restart policy starts it in the new network
			if netTick%2 == 0 && !netAlive(cfg.Paths.Proc) {
				log.Printf("[ui] shared network gone (its container restarted); restarting to rejoin it")
				exit = 1
				break loop
			}
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	a.save()
	os.Exit(exit)
}
