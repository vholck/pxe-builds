package main

import (
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Paths inside the container. Fixed, documented in README.md. All but Data
// are only ever opened for reading.
type Paths struct {
	TFTP     string // TFTP root (ipxe/hosts/, build-info/, <serial>/)
	Matchbox string // Matchbox data directory (groups/, profiles/)
	NFS      string // data directory of the nfs service (status.json)
	ISCSI    string // data directory of the iscsi service (status.json)
	SMB      string // data directory of the smb service (only build-info/ is read)
	Proxmox  string // data directory of the proxmox answer service (only build-info/ is read)
	Log      string // dnsmasq.log(.1), matchbox.log(.1)
	Data     string // the ui's own data (read-write)
	Proc     string // /proc (net/arp, net/dev)
}

func defaultPaths() Paths {
	return Paths{TFTP: "/tftp", Matchbox: "/matchbox", NFS: "/nfs", ISCSI: "/iscsi", SMB: "/smb", Proxmox: "/proxmox",
		Log: "/log", Data: "/data", Proc: "/proc"}
}

// Peer is another instance's ui, linked from the bar.
type Peer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Config is everything the environment sets.
type Config struct {
	Enabled      bool
	Port         int
	Instance     string
	Colour       string
	Peers        []Peer
	Clients      []netip.Prefix
	ClientsText  string
	HideMACs     map[string]bool // machines left out of every page and API answer
	Menu         bool            // /menu.ipxe serves the boot menu; on unless UI_MENU=0
	Matchbox     string          // "on", "off" or "auto" (from ipxe/matchbox.ipxe in the TFTP root)
	MatchboxURL  string
	PUID, PGID   int
	Paths        Paths
	PollSeconds  int
	Raw          map[string]string // the ui's own variables as set (settingNames), for the Deployed page
	BootsPerHost int
}

// settingNames: the variables this program reads, in the order the Deployed
// page shows them. None of them is a secret.
var settingNames = []string{"UI_ENABLED", "UI_PORT", "UI_INSTANCE_NAME", "UI_INSTANCE_COLOUR", "UI_PEERS",
	"UI_CLIENTS", "LAN_SUBNET", "UI_HIDE_MACS", "UI_MENU", "MATCHBOX_ENABLED", "UI_MATCHBOX_URL", "PUID", "PGID"}

var colourRE = regexp.MustCompile(`^(#[0-9a-fA-F]{3}|#[0-9a-fA-F]{6}|[a-zA-Z]{3,20})$`)

func loadConfig(getenv func(string) string) (Config, error) {
	c := Config{
		Enabled:      getenv("UI_ENABLED") == "1",
		Menu:         strings.TrimSpace(getenv("UI_MENU")) != "0",
		Port:         8082,
		Instance:     strings.TrimSpace(getenv("UI_INSTANCE_NAME")),
		Colour:       strings.TrimSpace(getenv("UI_INSTANCE_COLOUR")),
		MatchboxURL:  strings.TrimRight(strings.TrimSpace(getenv("UI_MATCHBOX_URL")), "/"),
		PUID:         500,
		PGID:         500,
		Paths:        defaultPaths(),
		PollSeconds:  5,
		BootsPerHost: 50,
	}
	c.Raw = map[string]string{}
	for _, n := range settingNames {
		c.Raw[n] = strings.TrimSpace(getenv(n))
	}
	if c.Instance == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			c.Instance = h
		} else {
			c.Instance = "pxe"
		}
	}
	if c.Colour == "" || !colourRE.MatchString(c.Colour) {
		c.Colour = "#3a6ea5"
	}
	if c.MatchboxURL == "" {
		c.MatchboxURL = "http://127.0.0.1:8080"
	}
	if v := strings.TrimSpace(getenv("UI_PORT")); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return c, fmt.Errorf("UI_PORT=%q is not a port number", v)
		}
		c.Port = p
	}
	for _, kv := range []struct {
		name string
		dst  *int
	}{{"PUID", &c.PUID}, {"PGID", &c.PGID}} {
		if v := strings.TrimSpace(getenv(kv.name)); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return c, fmt.Errorf("%s=%q is not a number", kv.name, v)
			}
			*kv.dst = n
		}
	}
	switch strings.TrimSpace(getenv("MATCHBOX_ENABLED")) {
	case "1":
		c.Matchbox = "on"
	case "0":
		c.Matchbox = "off"
	default:
		c.Matchbox = "auto"
	}
	peers, err := parsePeers(getenv("UI_PEERS"))
	if err != nil {
		return c, err
	}
	c.Peers = peers
	c.ClientsText = strings.TrimSpace(getenv("UI_CLIENTS"))
	if c.ClientsText == "" {
		c.ClientsText = strings.TrimSpace(getenv("LAN_SUBNET"))
	}
	if c.ClientsText == "" {
		return c, fmt.Errorf("set LAN_SUBNET (or UI_CLIENTS): the network allowed to connect")
	}
	cl, err := parseClients(c.ClientsText)
	if err != nil {
		return c, err
	}
	c.Clients = cl
	hide, err := parseHideMACs(getenv("UI_HIDE_MACS"))
	if err != nil {
		return c, err
	}
	c.HideMACs = hide
	return c, nil
}

// parsePeers reads "name=url,name=url".
func parsePeers(s string) ([]Peer, error) {
	var out []Peer
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		name, url, ok := strings.Cut(item, "=")
		name, url = strings.TrimSpace(name), strings.TrimSpace(url)
		if !ok || name == "" || !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
			return nil, fmt.Errorf("UI_PEERS: %q is not name=http(s)://...", item)
		}
		out = append(out, Peer{Name: name, URL: url})
	}
	return out, nil
}

// parseHideMACs reads MAC addresses separated by commas or spaces
// (aa:bb:cc:dd:ee:ff or aa-bb-cc-dd-ee-ff, any case).
func parseHideMACs(s string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		m := normMAC(item)
		if m == "" {
			return nil, fmt.Errorf("UI_HIDE_MACS: %q is not a MAC address", item)
		}
		out[m] = true
	}
	return out, nil
}

// parseClients reads addresses and networks (CIDR), separated by commas or
// spaces. A plain address is a /32 (or /128).
func parseClients(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if strings.Contains(item, "/") {
			p, err := netip.ParsePrefix(item)
			if err != nil {
				return nil, fmt.Errorf("UI_CLIENTS: %q is not an address or network: %v", item, err)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("UI_CLIENTS: %q is not an address or network (host names are not accepted)", item)
		}
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("UI_CLIENTS is empty")
	}
	return out, nil
}

// clientAllowed: the configured networks, and the container's own loopback
// (health check, Matchbox preview tests).
func clientAllowed(clients []netip.Prefix, remote string) bool {
	host := remote
	if h, _, ok := strings.Cut(remote, "]:"); ok && strings.HasPrefix(h, "[") {
		host = h[1:]
	} else if i := strings.LastIndexByte(remote, ':'); i >= 0 && strings.Count(remote, ":") == 1 {
		host = remote[:i]
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	if a.IsLoopback() {
		return true
	}
	for _, p := range clients {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
