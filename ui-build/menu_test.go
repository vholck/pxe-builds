package main

import (
	"net/url"
	"sort"
	"strings"
	"testing"
)

// The boot menu, for every platform the images serve: x86 BIOS, x86-64 UEFI,
// Raspberry Pi 3, 4 and 5 under U-Boot and under UEFI, and an arm64 machine
// that is not a Pi. All addresses and names are invented.

const menuNow = "2026-12-03T21:00:00Z"

// menuDeployment: offers of every kind, and what their profiles need.
func menuDeployment(t *testing.T) (*deployment, *App) {
	t.Helper()
	d := newDeployment(t)
	d.write(t, "tftp/ipxe/matchbox.ipxe", "#!ipxe\n")
	group := func(file, body string) { d.write(t, "matchbox/groups/"+file+".json", body) }
	profile := func(id, rest string) {
		d.write(t, "matchbox/profiles/"+id+".json", `{"id": "`+id+`", "name": "profile `+id+`", `+rest+`}`)
	}
	nfsBoot := func(root string) string {
		return `"boot": {"kernel": "nfs://${next-server}/` + root + `/boot/vmlinuz", "initrd": ["nfs://${next-server}/` + root + `/boot/initrd.img\nisset ${efi/FdtFile:string} && fdt tftp://${next-server}/rpi/upstream/${efi/FdtFile:string} ||"], "args": ["root=/dev/nfs", "nfsroot=${next-server}:/` + root + `,vers=3"]}`
	}
	assetBoot := func(dir string) string {
		return `"boot": {"kernel": "http://${next-server}:8080/assets/` + dir + `/vmlinuz", "initrd": ["http://${next-server}:8080/assets/` + dir + `/initrd.img"], "args": []}`
	}

	// arm64, every model and firmware; shared root that exists
	group("menu-debian-arm", `{"id": "menu-debian-arm", "name": "Debian 13, shared root", "profile": "debian-shared-arm",
	 "selector": {"menu": "debian-shared-arm"}, "metadata": {"menu": {"arch": ["arm64"]}}}`)
	profile("debian-shared-arm", nfsBoot("ro/debian-arm64"))
	// per kernel: Pi 5, and Pi 4 with Pi 3
	group("menu-raspios-5", `{"id": "menu-raspios-5", "name": "Raspberry Pi OS (Pi 5)", "profile": "raspios-5",
	 "selector": {"menu": "raspios-5"}, "metadata": {"menu": {"arch": ["arm64"], "models": ["rpi5"], "section": "Raspberry Pi"}}}`)
	profile("raspios-5", nfsBoot("ro/raspios"))
	group("menu-raspios-4", `{"id": "menu-raspios-4", "name": "Raspberry Pi OS (Pi 4 and Pi 3)", "profile": "raspios-4",
	 "selector": {"menu": "raspios-4"}, "metadata": {"menu": {"arch": ["arm64"], "models": ["rpi4", "rpi3"], "section": "Raspberry Pi"}}}`)
	profile("raspios-4", nfsBoot("ro/raspios"))
	// needs UEFI on arm64 (a Pi under U-Boot is left out)
	group("menu-arm-uefi", `{"id": "menu-arm-uefi", "name": "A system that needs UEFI", "profile": "arm-uefi",
	 "selector": {"menu": "arm-uefi"}, "metadata": {"menu": {"arch": ["arm64"], "firmware": ["uefi"]}}}`)
	profile("arm-uefi", `"boot": {"kernel": "https://example.org/vmlinuz", "initrd": ["tftp://${next-server}/coreos/initrd/extra.cpio"], "args": []}`)
	d.write(t, "tftp/coreos/initrd/extra.cpio", "x")
	// the machine's own root: there for one machine only
	group("menu-own-root", `{"id": "menu-own-root", "name": "Debian 13, the machine's own root", "profile": "debian-own",
	 "selector": {"menu": "debian-own"}, "metadata": {"menu": {"arch": ["arm64", "x86_64"], "section": "own"}}}`)
	profile("debian-own", nfsBoot("rw/debian-${mac:hexhyp}"))
	// the machine's own iSCSI disk: there for the x86-64 UEFI machine only
	group("menu-own-disk", `{"id": "menu-own-disk", "name": "Raspberry Pi OS on the machine's own disk", "profile": "own-disk",
	 "selector": {"menu": "own-disk"}, "metadata": {"menu": {"arch": ["x86_64"]}}}`)
	profile("own-disk", `"boot": {"kernel": "https://example.org/k", "initrd": [], "args": ["iscsi_target_name=iqn.2026-11.pxe.stack:debian-${mac:hexhyp}"]}`)
	// x86-64, assets there; with a template that names the menu entry
	group("menu-live-x86", `{"id": "menu-live-x86", "name": "Debian live", "profile": "live-x86",
	 "selector": {"menu": "live-x86"}, "metadata": {"menu": {"arch": ["x86_64"], "section": "live"}}}`)
	d.write(t, "matchbox/profiles/live-x86.json", `{"id": "live-x86", "generic_id": "hook.tmpl", `+
		`"boot": {"kernel": "http://${next-server}:8080/assets/live/vmlinuz", "initrd": ["http://${next-server}:8080/assets/live/initrd.img"], "args": ["hooks='http://${next-server}:8080/generic?mac=${mac:hexhyp}&menu=${menu_id}'"]}}`)
	d.write(t, "matchbox/assets/live/vmlinuz", "k")
	d.write(t, "matchbox/assets/live/initrd.img", "i")
	d.write(t, "matchbox/generic/hook.tmpl", "#!/bin/sh\n")
	// x86-64 UEFI only
	group("menu-x86-uefi", `{"id": "menu-x86-uefi", "name": "UEFI only", "profile": "x86-uefi",
	 "selector": {"menu": "x86-uefi"}, "metadata": {"menu": {"arch": ["x86_64"], "firmware": ["uefi"]}}}`)
	profile("x86-uefi", assetBoot("live"))
	// an installer that erases a disk
	group("menu-install", `{"id": "menu-install", "name": "Installer ${not_expanded}", "profile": "install-x86",
	 "selector": {"menu": "install-x86"}, "metadata": {"menu": {"arch": ["x86_64"], "erases_disk": true, "section": "ignored for an installer"}}}`)
	profile("install-x86", assetBoot("live"))

	// offers that no machine gets
	group("bad-asset", `{"id": "bad-asset", "profile": "no-asset", "selector": {"menu": "no-asset"}, "metadata": {"menu": {"arch": ["x86_64", "arm64"]}}}`)
	profile("no-asset", assetBoot("absent"))
	group("bad-noarch", `{"id": "bad-noarch", "profile": "live-x86", "selector": {"menu": "noarch"}}`)
	group("bad-arch", `{"id": "bad-arch", "profile": "live-x86", "selector": {"menu": "badarch"}, "metadata": {"menu": {"arch": ["amd64"]}}}`)
	group("bad-meta", `{"id": "bad-meta", "profile": "live-x86", "selector": {"menu": "badmeta"}, "metadata": {"menu": {"arch": ["x86_64"], "erases_disk": "no"}}}`)
	group("bad-id", `{"id": "bad-id", "profile": "live-x86", "selector": {"menu": "a b&c"}, "metadata": {"menu": {"arch": ["x86_64"]}}}`)
	group("bad-two", `{"id": "bad-two", "profile": "live-x86", "selector": {"menu": "two", "arch": "x86_64"}, "metadata": {"menu": {"arch": ["x86_64"]}}}`)
	group("bad-profile", `{"id": "bad-profile", "profile": "gone", "selector": {"menu": "gone"}, "metadata": {"menu": {"arch": ["x86_64", "arm64"]}}}`)
	group("bad-root", `{"id": "bad-root", "profile": "no-root", "selector": {"menu": "no-root"}, "metadata": {"menu": {"arch": ["x86_64", "arm64"]}}}`)
	profile("no-root", `"boot": {"kernel": "https://example.org/k", "initrd": [], "args": ["root=${next-server}:/ro/absent"]}`)
	group("bad-template", `{"id": "bad-template", "profile": "by-mac", "selector": {"menu": "by-mac"}, "metadata": {"menu": {"arch": ["x86_64", "arm64"]}}}`)
	profile("by-mac", `"ignition_id": "absent.yaml", "boot": {"kernel": "https://example.org/k", "initrd": [], "args": ["ignition.config.url=http://${next-server}:8080/ignition?mac=${mac:hexhyp}"]}`)
	// a machine's own group is no offer
	group("own", `{"id": "own", "profile": "live-x86", "selector": {"mac": "52:54:00:00:00:77"}}`)

	d.write(t, "nfs/status.json", `{"updated": "2026-12-03T20:59:50Z",
	 "clean": [{"name": "debian-arm64", "versioned": false, "current": null, "versions": [], "mounted_below": []},
	           {"name": "raspios", "versioned": false, "current": null, "versions": [], "mounted_below": []}],
	 "machine": [{"name": "debian-dc-a6-32-00-00-04", "layered_on": null, "changes_bytes": null}], "clients": []}`)
	d.write(t, "iscsi/status.json", `{"updated": "2026-12-03T20:59:50Z", "bases": [],
	 "disks": [{"name": "debian-52-54-00-00-00-11", "size": 1, "used": 1, "target": null, "connected": []}]}`)
	a := d.app(t, mustTime(menuNow))
	a.cfg.Menu = true
	return d, a
}

func offered(v MenuView) string {
	var ids []string
	for _, o := range v.Offers {
		if o.Offered {
			ids = append(ids, o.ID)
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, " ")
}

func reasons(v MenuView, id string) string {
	for _, o := range v.Offers {
		if o.ID == id {
			return strings.Join(o.Reasons, " | ")
		}
	}
	return "no such offer"
}

func TestMenuPerPlatform(t *testing.T) {
	_, a := menuDeployment(t)
	mb := loadMatchbox(a.cfg.Paths.Matchbox)
	pi := func(mac, model, fw string) *Machine {
		return &Machine{MAC: mac, Platform: PfPi, PiModel: model, Firmware: fw}
	}
	cases := []struct {
		name string
		m    *Machine
		q    string // what ipxe/menu.ipxe sends beside the MAC
		want string
	}{
		{"x86 BIOS", &Machine{MAC: "52:54:00:00:00:10", Platform: PfX86BIOS}, "arch=i386&platform=pcbios",
			"install-x86 live-x86"},
		{"x86-64 UEFI", &Machine{MAC: "52:54:00:00:00:11", Platform: PfX86UEFI}, "arch=x86_64&platform=efi",
			"install-x86 live-x86 own-disk x86-uefi"},
		{"Pi 3, U-Boot", pi("b8:27:eb:00:00:03", "3", FwUBoot), "arch=arm64&platform=efi", "debian-shared-arm raspios-4"},
		{"Pi 3, UEFI", pi("b8:27:eb:00:00:03", "3", FwUEFI), "arch=arm64&platform=efi", "arm-uefi debian-shared-arm raspios-4"},
		{"Pi 4, U-Boot", pi("dc:a6:32:00:00:04", "4", FwUBoot), "arch=arm64&platform=efi", "debian-own debian-shared-arm raspios-4"},
		{"Pi 4, UEFI", pi("dc:a6:32:00:00:04", "4", FwUEFI), "arch=arm64&platform=efi", "arm-uefi debian-own debian-shared-arm raspios-4"},
		{"Pi 5, U-Boot", pi("2c:cf:67:00:00:05", "5", FwUBoot), "arch=arm64&platform=efi", "debian-shared-arm raspios-5"},
		{"Pi 5, UEFI", pi("2c:cf:67:00:00:05", "5", FwUEFI), "arch=arm64&platform=efi", "arm-uefi debian-shared-arm raspios-5"},
		{"arm64 UEFI, not a Pi", &Machine{MAC: "52:54:00:00:00:12", Platform: PfARM64}, "arch=arm64&platform=efi",
			"arm-uefi debian-shared-arm"},
		// machines the ui has not seen boot: only what iPXE says
		{"unseen x86 BIOS", nil, "mac=52-54-00-00-00-20&arch=i386&platform=pcbios", "install-x86 live-x86"},
		{"unseen x86 BIOS, no platform", nil, "mac=52-54-00-00-00-20&arch=i386", "install-x86 live-x86"},
		{"unseen x86-64 UEFI", nil, "mac=52-54-00-00-00-21&arch=x86_64&platform=efi", "install-x86 live-x86 x86-uefi"},
		{"unseen arm64, not a Pi", nil, "mac=52-54-00-00-00-22&arch=arm64&platform=efi", "arm-uefi debian-shared-arm"},
		// a Pi by its MAC prefix, model and firmware not known: only what fits every Pi
		{"unseen Pi", nil, "mac=d8-3a-dd-00-00-06&arch=arm64&platform=efi", "debian-shared-arm"},
		{"unseen Pi, told by hand", nil, "mac=d8-3a-dd-00-00-06&arch=arm64&model=rpi5&firmware=uefi", "arm-uefi debian-shared-arm raspios-5"},
		// what iPXE says now wins over an older boot: the same MAC as a UEFI machine before, a BIOS one now
		{"BIOS now, UEFI before", &Machine{MAC: "52:54:00:00:00:11", Platform: PfX86UEFI}, "arch=i386&platform=pcbios",
			"install-x86 live-x86 own-disk"},
		{"no arch at all", nil, "", ""},
		{"an architecture no offer is for", nil, "arch=riscv64", ""},
	}
	for _, c := range cases {
		q, _ := url.ParseQuery(c.q)
		mac := ""
		if c.m != nil {
			mac = c.m.MAC
		} else if v := q.Get("mac"); v != "" {
			mac = normMAC(v)
		}
		v := a.menuView(c.m, mac, q, &mb)
		if got := offered(v); got != c.want {
			t.Errorf("%s (%s):\n got  %s\n want %s", c.name, v.Target.Describe(), got, c.want)
		}
	}

	// the reasons of what is left out
	q, _ := url.ParseQuery("arch=arm64&platform=efi")
	v := a.menuView(pi("2c:cf:67:00:00:05", "5", FwUBoot), "2c:cf:67:00:00:05", q, &mb)
	for id, want := range map[string]string{
		"raspios-4":    "wrong model: for rpi4, rpi3, this machine is rpi5",
		"arm-uefi":     "wrong firmware: for uefi, this machine runs uboot",
		"live-x86":     "wrong architecture: for x86_64, this machine is arm64",
		"debian-own":   "this machine's own NFS root rw/debian-2c-cf-67-00-00-05 does not exist yet",
		"no-asset":     "Matchbox asset assets/absent/vmlinuz is missing",
		"noarch":       "no architecture",
		"badarch":      "amd64, which is not x86_64 or arm64",
		"badmeta":      "metadata.menu of the group could not be read",
		"two":          "other selectors beside menu",
		"a b&c":        "must be 1 to 64 letters, digits, dots, hyphens or underscores",
		"gone":         "profile gone is missing",
		"no-root":      "NFS root ro/absent is missing",
		"by-mac":       "template ignition/absent.yaml is not in Matchbox's data directory",
		"install-x86":  "wrong architecture",
		"no such menu": "no such offer",
	} {
		if got := reasons(v, id); !strings.Contains(got, want) {
			t.Errorf("Pi 5 U-Boot, %s: reasons %q lack %q", id, got, want)
		}
	}
	if got := reasons(v, "by-mac"); !strings.Contains(got, "fetches /ignition?mac=2c-cf-67-00-00-05, which no group answers") {
		t.Errorf("template by MAC: %q", got)
	}
	// the same profile under a machine's own group and under two offers: the
	// template address reaches whichever entry was picked
	for _, o := range v.Offers {
		if o.Profile == "live-x86" && strings.Contains(strings.Join(o.Reasons, " "), "fetches /generic") {
			t.Errorf("%s: template address with ${menu_id} not followed: %v", o.ID, o.Reasons)
		}
	}
	// a machine with its own group on that profile: Matchbox takes the offer
	// for a request with both labels, the machine's group for mac alone
	if g := mb.selectGroup(map[string]string{"mac": "52:54:00:00:00:77", "menu": "live-x86"}); g == nil || g.ID != "menu-live-x86" {
		t.Errorf("mac and menu: %v", g)
	}
	if g := mb.selectGroup(map[string]string{"mac": "52:54:00:00:00:77", "menu": ""}); g == nil || g.ID != "own" {
		t.Errorf("mac and an empty menu: %v", g)
	}
	if got := reasons(v, "debian-shared-arm"); got != "" {
		t.Errorf("offered entry has reasons: %q", got)
	}
	// a Pi whose model is not known is not guessed
	q, _ = url.ParseQuery("arch=arm64")
	v = a.menuView(nil, "d8:3a:dd:00:00:06", q, &mb)
	if got := reasons(v, "raspios-5"); !strings.Contains(got, "this Pi's model is not known") {
		t.Errorf("unknown model: %q", got)
	}
	if got := reasons(v, "arm-uefi"); !strings.Contains(got, "this machine's firmware is not known") {
		t.Errorf("unknown firmware: %q", got)
	}
	// without a MAC a machine's own root cannot be named
	v = a.menuView(nil, "", q, &mb)
	if got := reasons(v, "debian-own"); !strings.Contains(got, "the request names no MAC") {
		t.Errorf("own root without MAC: %q", got)
	}
}

func TestMenuNeedsRunningServices(t *testing.T) {
	d, a := menuDeployment(t)
	q, _ := url.ParseQuery("arch=arm64")
	// the nfs service stopped: its status file is old
	d.write(t, "nfs/status.json", `{"updated": "2026-12-03T20:00:00Z", "clean": [{"name": "debian-arm64", "versioned": false, "current": null, "versions": [], "mounted_below": []}], "machine": [], "clients": []}`)
	mb := loadMatchbox(a.cfg.Paths.Matchbox)
	v := a.menuView(nil, "52:54:00:00:00:30", q, &mb)
	if got := reasons(v, "debian-shared-arm"); !strings.Contains(got, "which is not running") {
		t.Errorf("stale nfs status: %q", got)
	}
	// Matchbox off: no offer can boot
	a.cfg.Matchbox = "off"
	v = a.menuView(nil, "52:54:00:00:00:30", q, &mb)
	if offered(v) != "" || !strings.Contains(reasons(v, "arm-uefi"), "Matchbox is off") {
		t.Errorf("Matchbox off: offered %q, %q", offered(v), reasons(v, "arm-uefi"))
	}
	// a group that Matchbox would pick before the offer's
	a.cfg.Matchbox = "on"
	d.write(t, "matchbox/groups/steals.json", `{"id": "steals", "profile": "live-x86", "selector": {"uuid": "u-1"}}`)
	mb = loadMatchbox(a.cfg.Paths.Matchbox)
	m := &Machine{MAC: "52:54:00:00:00:31", Platform: PfX86UEFI, Labels: map[string]string{"mac": "52:54:00:00:00:31", "uuid": "u-1", "arch": "x86_64"}}
	v = a.menuView(m, m.MAC, nil, &mb)
	if got := reasons(v, "live-x86"); !strings.Contains(got, "Matchbox would answer this entry with group steals") {
		t.Errorf("tie: %q", got)
	}
}

func TestMenuScript(t *testing.T) {
	_, a := menuDeployment(t)
	h := a.handler()
	w := do(t, h, "GET", "/menu.ipxe?mac=52-54-00-00-00-21&arch=x86_64&platform=efi", lanClient, nil, nil)
	s := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(s, "#!ipxe\n") || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %s\n%s", w.Code, w.Header().Get("Content-Type"), s)
	}
	for _, want := range []string{
		"# Boot menu of instance test-lab for 52:54:00:00:00:21 (x86_64, uefi)",
		"menu test-lab: systems of boot server ${next-server}",
		// a section key becomes its heading; no section is the plain heading, after it
		"item --gap Live systems (run from RAM or a shared root, nothing is kept):\nitem o1 Debian live\n",
		"item --gap Systems of this server:\nitem o2 UEFI only\n",
		"item o1 Debian live\n",
		"item o2 UEFI only\n",
		"item default The default of this boot server\n",
		"item local Boot from local disk (leave iPXE)\n",
		"item --gap Installers that ERASE a disk",
		// iPXE must not expand what a group's name holds
		"item o3 Installer $ {not_expanded}\n",
		"choose --timeout 30000 --default default selected || goto default\n",
		"chain --autofree http://${next-server}:8080/ipxe?menu=live-x86&hwaddr=${netX/mac:hexhyp}&uuid=${uuid}&serial=${serial:uristring}&hostname=${hostname:uristring}&domain=${domain:uristring}&arch=${buildarch:uristring} || goto failed\n",
		":default\nclear menu_id\nset menu_choice default\nexit 0\n",
		"set menu_id live-x86\nchain --autofree",
		":local\nset menu_choice local\nexit 1\n",
		"# Not offered to this machine:",
		"#   debian-shared-arm (groups/menu-debian-arm.json): wrong architecture",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	// the machine's own request must never be answered by an offer: no mac label
	for _, l := range strings.Split(s, "\n") {
		if !strings.HasPrefix(l, "#") && (strings.Contains(l, "?mac=") || strings.Contains(l, "&mac=")) {
			t.Errorf("an entry sends mac: %s", l)
		}
	}
	// an installer asks before anything is loaded; the others do not ask
	inst := s[strings.Index(s, "\n:o3\n"):]
	inst = inst[:strings.Index(inst, "\n:failed\n")]
	ask, chain := strings.Index(inst, "iseq ${confirm} yes || goto menu"), strings.Index(inst, "chain --autofree")
	if ask < 0 || chain < 0 || ask > chain || !strings.Contains(inst, "This ERASES a disk") || !strings.Contains(inst, "clear confirm") {
		t.Errorf("installer entry does not ask first:\n%s", inst)
	}
	if strings.Count(s, "read confirm") != 1 {
		t.Errorf("entries that ask: %d, want 1", strings.Count(s, "read confirm"))
	}
	// every item has its label, and the default entry is not an installer
	for _, l := range []string{":o1\n", ":o2\n", ":o3\n", ":failed\n", ":shell\n", ":menu\n"} {
		if strings.Count(s, "\n"+l) != 1 {
			t.Errorf("label %q: %d times", l, strings.Count(s, "\n"+l))
		}
	}

	// no offer for the machine: no menu (404, so the boot script goes on with
	// the default), and the reasons for a person who asks
	w = do(t, h, "GET", "/menu.ipxe", lanClient, nil, nil)
	if w.Code != 404 || strings.Contains(w.Body.String(), "item ") || strings.Contains(w.Body.String(), "#!ipxe") ||
		!strings.Contains(w.Body.String(), "no menu, the boot goes on with the default") ||
		!strings.Contains(w.Body.String(), "#   live-x86 (groups/menu-live-x86.json): this machine's architecture is not known") {
		t.Errorf("no arch: %d\n%s", w.Code, w.Body.String())
	}
	if w := do(t, h, "GET", "/menu.ipxe?mac=nonsense", lanClient, nil, nil); w.Code != 400 {
		t.Errorf("bad MAC: %d", w.Code)
	}
	if w := do(t, h, "GET", "/menu.ipxe?arch=arm64", "198.51.100.9:40000", nil, nil); w.Code != 403 {
		t.Errorf("client outside UI_CLIENTS: %d", w.Code)
	}
	// netboot.xyz as the deployment's default is named
	a.eng.DefaultChain = "tftp://192.0.2.10/ipxe/netbootxyz.ipxe"
	if w := do(t, h, "GET", "/menu.ipxe?arch=arm64", lanClient, nil, nil); !strings.Contains(w.Body.String(), "item default netboot.xyz (") {
		t.Errorf("default entry:\n%s", w.Body.String())
	}
	// off: no script, so that the boot script goes on with the default
	a.cfg.Menu = false
	h = a.handler()
	if w := do(t, h, "GET", "/menu.ipxe?arch=arm64", lanClient, nil, nil); w.Code != 404 || strings.Contains(w.Body.String(), "#!ipxe") {
		t.Errorf("menu off: %d %s", w.Code, w.Body.String())
	}
}

// A boot through a menu entry: the request names the machine as hwaddr. It
// is shown in the boot, and does not replace the labels of the machine's own
// request, which decide what the machine boots by itself.
func TestMenuBootInLog(t *testing.T) {
	d := newDeployment(t)
	mac := "52:54:00:00:00:40"
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 PXE(eth0) "+mac+" proxy",
		"Dec  3 20:00:02 dnsmasq-tftp[1]: sent @ipxe/menu-probe to 192.0.2.40",
	))
	d.write(t, "log/matchbox.log", strings.Join([]string{
		`time="2026-12-03T20:00:05Z" level=info msg="HTTP GET /ipxe?mac=52-54-00-00-00-40&uuid=u-40&serial=&hostname=&domain=&arch=x86_64"`,
		`time="2026-12-03T20:00:05Z" level=info msg="No matching profile" labels="map[arch:x86_64 mac:52:54:00:00:00:40]"`,
		`time="2026-12-03T20:00:20Z" level=info msg="HTTP GET /ipxe?menu=live-x86&hwaddr=52-54-00-00-00-40&uuid=u-40&serial=&hostname=&domain=&arch=x86_64"`,
		`time="2026-12-03T20:00:21Z" level=info msg="HTTP GET /assets/live/vmlinuz"`,
	}, "\n")+"\n")
	a := d.app(t, mustTime(menuNow))
	newPoller(a).once(true)
	m, b := lastBoot(t, a, mac)
	if b.Menu != "live-x86" || b.decidedText() != "boot menu entry live-x86" {
		t.Errorf("menu boot: entry %q, decided %q", b.Menu, b.decidedText())
	}
	if m.Labels["mac"] != mac || m.Labels["menu"] != "" || m.Labels["uuid"] != "u-40" {
		t.Errorf("labels replaced by the menu request: %v", m.Labels)
	}
	var texts []string
	for _, e := range b.Events {
		texts = append(texts, e.Text)
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, "Matchbox answered the boot menu entry live-x86 with a profile") || !strings.Contains(all, "/assets/live/vmlinuz") {
		t.Errorf("events:\n%s", all)
	}
	if b.MenuAsk {
		t.Errorf("menu asked for without ipxe/menu.ipxe in the log")
	}
	if markerText("chain-target-is-this-ipxe") == "chain-target-is-this-ipxe" || markerText("matchbox-answer-not-a-script") == "matchbox-answer-not-a-script" || markerText("menu-answer-not-a-script") == "menu-answer-not-a-script" || markerText("menu-local-leaving-ipxe") == "menu-local-leaving-ipxe" || markerText("menu-chose-live-x86") != "boot menu: live-x86 picked" || !strings.Contains(markerText("menu-entry-failed-error-0x2d126001"), "0x2d126001") {
		t.Errorf("markers")
	}
}

// A machine that asked for the menu and left it for the local disk; and
// what decides its boot, with the menu on, half on and off.
func TestMenuDecidesBoot(t *testing.T) {
	d := newDeployment(t)
	mac := "52:54:00:00:00:41"
	d.write(t, "tftp/ipxe/menu.ipxe", "#!ipxe\n")
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 PXE(eth0) "+mac+" proxy",
		"Dec  3 20:00:00 dnsmasq-dhcp[1]: 101 PXE(eth0) 192.0.2.41 "+mac+" ipxe/ipxe.kpxe",
		"Dec  3 20:00:02 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to 192.0.2.41",
		"Dec  3 20:00:04 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.41",
		"Dec  3 20:00:04 dnsmasq-tftp[1]: file @ipxe/hosts/52-54-00-00-00-41.ipxe not found for 192.0.2.41",
		"Dec  3 20:00:05 dnsmasq-tftp[1]: sent @ipxe/menu.ipxe to 192.0.2.41",
	))
	a := d.app(t, mustTime(menuNow))
	a.cfg.Menu = true
	p := newPoller(a)
	p.once(true)
	_, b := lastBoot(t, a, mac)
	if !b.MenuAsk || b.decidedText() != "boot menu" || b.gotTo() != "boot menu asked for" {
		t.Errorf("in the menu: asked %v, decided %q, got to %q", b.MenuAsk, b.decidedText(), b.gotTo())
	}
	d.appendTo(t, "log/dnsmasq.log", fileLog("Dec  3 20:00:36 dnsmasq-tftp[1]: file @ipxe/log/menu-local-leaving-ipxe not found for 192.0.2.41"))
	p.once(true)
	_, b = lastBoot(t, a, mac)
	if got := b.gotTo(); !strings.Contains(got, "boot menu: local disk") {
		t.Errorf("left for the local disk: got to %q", got)
	}
	if got := (&Boot{Stage: StChain, MenuAsk: true, Default: true}).decidedText(); !strings.Contains(got, "default") || !strings.Contains(got, "picked in the boot menu or the ui gave no menu") {
		t.Errorf("default after the menu was asked for: decided %q", got)
	}
	kind := func() (string, string) {
		for _, r := range a.machinesView().Machines {
			if r.MAC == mac {
				var steps []string
				for _, s := range r.Decision.Steps {
					steps = append(steps, s.State+": "+s.Text)
				}
				return r.Decision.Kind, strings.Join(steps, "\n")
			}
		}
		return "", ""
	}
	// this deployment offers nothing: the menu is on, but no menu is shown
	if k, steps := kind(); k != "default" || !strings.Contains(steps, "passed: boot menu: no system is offered to this machine, so no menu is shown") || !strings.Contains(steps, "decides: default:") {
		t.Errorf("menu on, nothing offered: %s\n%s", k, steps)
	}
	a.cfg.Menu = false
	if k, steps := kind(); k != "default" || !strings.Contains(steps, "off: boot menu: ipxe/menu.ipxe asks this ui, whose menu is off") {
		t.Errorf("ui's menu off: %s\n%s", k, steps)
	}
	d2, a2 := fullDeployment(t)
	_ = d2
	a2.cfg.Menu = true
	for _, r := range a2.machinesView().Machines {
		if r.MAC == macPi5 && (r.Decision.Kind != "default" || !strings.Contains(r.Decision.Steps[2].Text, "no ipxe/menu.ipxe")) {
			t.Errorf("no ipxe/menu.ipxe: %+v", r.Decision)
		}
	}
}

// With an offer for the machine the menu is what its boot comes to, and the
// default is what runs without a key.
func TestMenuDecidesBootWithOffers(t *testing.T) {
	d, a := menuDeployment(t)
	mac := "52:54:00:00:00:42"
	d.write(t, "tftp/ipxe/menu.ipxe", "#!ipxe\n")
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 PXE(eth0) "+mac+" proxy",
		"Dec  3 20:00:00 dnsmasq-dhcp[1]: 101 PXE(eth0) 192.0.2.42 "+mac+" ipxe/ipxe.kpxe",
		"Dec  3 20:00:02 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to 192.0.2.42",
		"Dec  3 20:00:04 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.42",
	))
	newPoller(a).once(true)
	for _, r := range a.machinesView().Machines {
		if r.MAC != mac {
			continue
		}
		var steps []string
		for _, s := range r.Decision.Steps {
			steps = append(steps, s.State+": "+s.Text)
		}
		all := strings.Join(steps, "\n")
		if r.Decision.Kind != "menu" || !strings.Contains(all, "decides: boot menu (ipxe/menu.ipxe asks this ui)") ||
			!strings.Contains(all, "no key for 30 s: the default") || !strings.Contains(all, "passed: default:") ||
			!strings.Contains(r.Decision.What, "without a key for 30 s the default") {
			t.Errorf("menu with offers: %s, %q\n%s", r.Decision.Kind, r.Decision.What, all)
		}
		return
	}
	t.Errorf("machine %s not listed", mac)
}

// The menu is on unless UI_MENU is 0.
func TestMenuOnByDefault(t *testing.T) {
	for v, want := range map[string]bool{"": true, "1": true, "0": false, " 0 ": false, "yes": true} {
		c, err := loadConfig(func(k string) string {
			switch k {
			case "UI_MENU":
				return v
			case "LAN_SUBNET":
				return "192.0.2.0/24"
			}
			return ""
		})
		if err != nil {
			t.Fatalf("UI_MENU=%q: %v", v, err)
		}
		if c.Menu != want {
			t.Errorf("UI_MENU=%q: menu %v, want %v", v, c.Menu, want)
		}
	}
}

func TestMenuOnMachinePage(t *testing.T) {
	_, a := fullDeployment(t)
	a.cfg.Menu = false
	h := a.handler()
	w := do(t, h, "GET", "/machines/"+macPi5, lanClient, nil, nil)
	body := w.Body.String()
	for _, want := range []string{"<h2>Boot menu</h2>", "arm64, Raspberry Pi 5, uefi", "The menu is off (UI_MENU=0)", "No Matchbox group offers a system"} {
		if !strings.Contains(body, want) {
			t.Errorf("Pi 5 page lacks %q", want)
		}
	}
	// a machine with its own group does not get to the menu
	w = do(t, h, "GET", "/machines/"+macPi4, lanClient, nil, nil)
	if !strings.Contains(w.Body.String(), "does not get to the menu: its boot is decided by its own Matchbox group") {
		t.Errorf("Pi 4 page: no note about its own group")
	}
	w = do(t, h, "GET", "/machines/"+macUEFI, lanClient, nil, nil)
	if !strings.Contains(w.Body.String(), "decided by its host script") {
		t.Errorf("UEFI page: no note about its host script")
	}
}

func TestFindUsesOtherArguments(t *testing.T) {
	u := findUses("kernel nfs://${next-server}/ro/libreelec-rpi4/KERNEL boot=NFS=${next-server}:/ro/libreelec-rpi4,vers=4.2 disk=NFS=${next-server}:/rw/libreelec-storage,vers=4.2 root=nfs:${next-server}:/ro/ubuntu:vers=3,tcp pxe.state=${next-server}:/rw/nixos-state/${mac:hexhyp}", "02:00:00:00:00:01")
	if got := strings.Join(u.NFSRoots, " "); got != "ro/libreelec-rpi4 rw/libreelec-storage ro/ubuntu rw/nixos-state" {
		t.Fatalf("%q", got)
	}
}
