package main

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// Boot sequences of the four platform kinds, modelled on real dnsmasq logs
// of this stack (order, classes, tags and files as they appear), with
// invented MACs, serials and addresses.

const (
	macBIOS  = "02:00:00:00:00:10"
	macUEFI  = "02:00:00:00:00:11"
	macPi4   = "dc:a6:32:00:00:01" // Pi 4 under U-Boot, serial 10000000abcdef01
	macPi5   = "2c:cf:67:00:00:02" // Pi 5 under UEFI, serial 100000009abcdef0
	serPi4   = "abcdef01"
	serPi5   = "9abcdef0"
	ipBIOS   = "192.0.2.50"
	ipUEFI   = "192.0.2.51"
	ipPi4    = "192.0.2.71"
	ipPi5    = "192.0.2.72"
	chainURI = "tftp://192.0.2.10/ipxe/netbootxyz.ipxe"
)

// x86 BIOS: firmware request and its port 4011 request, ipxe.kpxe, iPXE,
// boot.ipxe, no host script, no Matchbox, the netboot.xyz menu, which ends
// after five minutes by leaving iPXE.
var seqBIOS = []string{
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 vendor class: PXEClient:Arch:00000:UNDI:002001",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 PXE(eth0) " + macBIOS + " proxy",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 100 tags: pxearch0, eth0",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 101 vendor class: PXEClient:Arch:00000:UNDI:002001",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 101 PXE(eth0) " + ipBIOS + " " + macBIOS + " ipxe/ipxe.kpxe",
	"Dec  3 20:00:00 dnsmasq-dhcp[1]: 101 bootfile name: ipxe/ipxe.kpxe",
	"Dec  3 20:00:01 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to " + ipBIOS,
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 vendor class: PXEClient:Arch:00000:UNDI:003001",
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 user class: iPXE-mod",
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 PXE(eth0) " + macBIOS + " proxy",
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 tags: custom, pxearch0, eth0",
	"Dec  3 20:00:03 dnsmasq-dhcp[1]: 102 bootfile name: " + chainURI,
	"Dec  3 20:00:04 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ipBIOS,
	"Dec  3 20:00:04 dnsmasq-tftp[1]: file @ipxe/hosts/02-00-00-00-00-10.ipxe not found for " + ipBIOS,
	"Dec  3 20:00:04 dnsmasq-tftp[1]: sent @ipxe/netbootxyz.ipxe to " + ipBIOS,
	"Dec  3 20:05:04 dnsmasq-tftp[1]: file @ipxe/log/chain-ended-leaving-ipxe not found for " + ipBIOS,
}

// x86-64 UEFI: no port 4011 request (the TFTP requests are joined by time),
// a host script that boots an iSCSI disk.
var seqUEFI = []string{
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 200 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 200 vendor class: PXEClient:Arch:00007:UNDI:003001",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 200 PXE(eth0) " + macUEFI + " proxy",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 200 tags: eth0",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 201 vendor class: PXEClient:Arch:00007:UNDI:003001",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 201 PXE(eth0) " + macUEFI + " proxy",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 201 tags: eth0",
	"Dec  3 20:10:00 dnsmasq-dhcp[1]: 201 bootfile name: ipxe/snponly-x86_64.efi",
	"Dec  3 20:10:01 dnsmasq-tftp[1]: sent @ipxe/snponly-x86_64.efi to " + ipUEFI,
	"Dec  3 20:10:03 dnsmasq-dhcp[1]: 202 vendor class: PXEClient:Arch:00007:UNDI:003001",
	"Dec  3 20:10:03 dnsmasq-dhcp[1]: 202 user class: iPXE-mod",
	"Dec  3 20:10:03 dnsmasq-dhcp[1]: 202 PXE(eth0) " + macUEFI + " proxy",
	"Dec  3 20:10:03 dnsmasq-dhcp[1]: 202 tags: custom, eth0",
	"Dec  3 20:10:03 dnsmasq-dhcp[1]: 202 bootfile name: " + chainURI,
	"Dec  3 20:10:03 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ipUEFI,
	"Dec  3 20:10:03 dnsmasq-tftp[1]: sent @ipxe/hosts/02-00-00-00-00-11.ipxe to " + ipUEFI,
}

// Pi 4 under U-Boot: boot ROM request (delayed reply), firmware files from
// the root after the <serial>/ folder is not found, U-Boot's request,
// snponly-arm64-rpi.efi, iPXE, boot.ipxe, Matchbox (answers with a profile),
// a kernel from Matchbox's assets; later the NFS server sees it.
var seqPi4 = []string{
	"Dec  3 20:20:00 dnsmasq-dhcp[1]: 300 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:20:00 dnsmasq-dhcp[1]: 300 vendor class: PXEClient:Arch:00000:UNDI:002001",
	"Dec  3 20:20:00 dnsmasq-dhcp[1]: 300 PXE(eth0) " + macPi4 + " proxy",
	"Dec  3 20:20:00 dnsmasq-dhcp[1]: 300 tags: pxearch0, pi, eth0",
	"Dec  3 20:20:00 dnsmasq-dhcp[1]: 300 reply delay: 2",
	"Dec  3 20:20:02 dnsmasq-tftp[1]: file @" + serPi4 + "/start4.elf not found for " + ipPi4,
	"Dec  3 20:20:02 dnsmasq-tftp[1]: sent @start4.elf to " + ipPi4,
	"Dec  3 20:20:02 dnsmasq-tftp[1]: sent @config.txt to " + ipPi4,
	"Dec  3 20:20:03 dnsmasq-tftp[1]: sent @fixup4.dat to " + ipPi4,
	"Dec  3 20:20:03 dnsmasq-tftp[1]: sent @rpi/bcm2711-rpi-4-b.dtb to " + ipPi4,
	"Dec  3 20:20:03 dnsmasq-tftp[1]: sent @rpi/overlays/vc4-kms-v3d-pi4.dtbo to " + ipPi4,
	"Dec  3 20:20:04 dnsmasq-tftp[1]: sent @rpi/bl31-rpi4.bin to " + ipPi4,
	"Dec  3 20:20:04 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi4.bin to " + ipPi4,
	"Dec  3 20:20:09 dnsmasq-dhcp[1]: 301 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:20:09 dnsmasq-dhcp[1]: 301 vendor class: PXEClient",
	"Dec  3 20:20:09 dnsmasq-dhcp[1]: 301 PXE(eth0) " + macPi4 + " proxy",
	"Dec  3 20:20:09 dnsmasq-dhcp[1]: 301 tags: pi, eth0",
	"Dec  3 20:20:09 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to " + ipPi4,
	"Dec  3 20:20:10 dnsmasq-dhcp[1]: 302 vendor class: PXEClient:Arch:00011:UNDI:003010",
	"Dec  3 20:20:10 dnsmasq-dhcp[1]: 302 user class: iPXE-mod",
	"Dec  3 20:20:10 dnsmasq-dhcp[1]: 302 PXE(eth0) " + macPi4 + " proxy",
	"Dec  3 20:20:10 dnsmasq-dhcp[1]: 302 tags: custom, pi, eth0",
	"Dec  3 20:20:10 dnsmasq-dhcp[1]: 302 bootfile name: " + chainURI,
	"Dec  3 20:20:10 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ipPi4,
	"Dec  3 20:20:10 dnsmasq-tftp[1]: file @ipxe/hosts/dc-a6-32-00-00-01.ipxe not found for " + ipPi4,
	"Dec  3 20:20:10 dnsmasq-tftp[1]: sent @ipxe/matchbox.ipxe to " + ipPi4,
}

var mbPi4 = []string{
	`time="2026-12-03T20:20:10Z" level=info msg="HTTP GET /ipxe?mac=dc-a6-32-00-00-01&uuid=30303031-3030-3030-6162-636465663031&serial=10000000abcdef01&hostname=&domain=localdomain&arch=arm64"`,
	`time="2026-12-03T20:20:11Z" level=info msg="HTTP GET /assets/debian/vmlinuz"`,
}

// Pi 5 under UEFI: boot ROM, <serial>/config.txt and RPI_EFI.fd, the UEFI
// firmware's request, snponly-arm64.efi, iPXE, Matchbox without a group,
// the default menu; then the Pi starts again.
var seqPi5 = []string{
	"Dec  3 20:30:00 dnsmasq-dhcp[1]: 400 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:30:00 dnsmasq-dhcp[1]: 400 vendor class: PXEClient:Arch:00000:UNDI:002001",
	"Dec  3 20:30:00 dnsmasq-dhcp[1]: 400 PXE(eth0) " + macPi5 + " proxy",
	"Dec  3 20:30:00 dnsmasq-dhcp[1]: 400 tags: pxearch0, pi, eth0",
	"Dec  3 20:30:02 dnsmasq-tftp[1]: sent @" + serPi5 + "/config.txt to " + ipPi5,
	"Dec  3 20:30:02 dnsmasq-tftp[1]: failed sending @" + serPi5 + "/RPI_EFI.fd to " + ipPi5,
	"Dec  3 20:30:03 dnsmasq-tftp[1]: sent @" + serPi5 + "/RPI_EFI.fd to " + ipPi5,
	"Dec  3 20:30:03 dnsmasq-tftp[1]: sent @" + serPi5 + "/bcm2712-rpi-5-b.dtb to " + ipPi5,
	"Dec  3 20:30:12 dnsmasq-dhcp[1]: 401 vendor class: PXEClient:Arch:00011:UNDI:003000",
	"Dec  3 20:30:12 dnsmasq-dhcp[1]: 401 PXE(eth0) " + macPi5 + " proxy",
	"Dec  3 20:30:12 dnsmasq-dhcp[1]: 401 tags: pi, eth0",
	"Dec  3 20:30:20 dnsmasq-dhcp[1]: 402 vendor class: PXEClient:Arch:00011:UNDI:003000",
	"Dec  3 20:30:20 dnsmasq-dhcp[1]: 402 PXE(eth0) " + macPi5 + " proxy",
	"Dec  3 20:30:20 dnsmasq-dhcp[1]: 402 tags: pi, eth0",
	"Dec  3 20:30:20 dnsmasq-dhcp[1]: 402 bootfile name: ipxe/snponly-arm64.efi",
	"Dec  3 20:30:21 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64.efi to " + ipPi5,
	"Dec  3 20:30:25 dnsmasq-dhcp[1]: 403 vendor class: PXEClient:Arch:00011:UNDI:003010",
	"Dec  3 20:30:25 dnsmasq-dhcp[1]: 403 user class: iPXE-mod",
	"Dec  3 20:30:25 dnsmasq-dhcp[1]: 403 PXE(eth0) " + macPi5 + " proxy",
	"Dec  3 20:30:25 dnsmasq-dhcp[1]: 403 tags: custom, pi, eth0",
	"Dec  3 20:30:25 dnsmasq-dhcp[1]: 403 bootfile name: " + chainURI,
	"Dec  3 20:30:25 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ipPi5,
	"Dec  3 20:30:25 dnsmasq-tftp[1]: file @ipxe/hosts/2c-cf-67-00-00-02.ipxe not found for " + ipPi5,
	"Dec  3 20:30:25 dnsmasq-tftp[1]: sent @ipxe/matchbox.ipxe to " + ipPi5,
	"Dec  3 20:30:25 dnsmasq-tftp[1]: sent @ipxe/netbootxyz.ipxe to " + ipPi5,
	// a restart: the boot ROM again
	"Dec  3 20:33:00 dnsmasq-dhcp[1]: 404 available DHCP subnet: 192.0.2.1/255.255.255.0",
	"Dec  3 20:33:00 dnsmasq-dhcp[1]: 404 vendor class: PXEClient:Arch:00000:UNDI:002001",
	"Dec  3 20:33:00 dnsmasq-dhcp[1]: 404 PXE(eth0) " + macPi5 + " proxy",
	"Dec  3 20:33:00 dnsmasq-dhcp[1]: 404 tags: pxearch0, pi, eth0",
	"Dec  3 20:33:02 dnsmasq-tftp[1]: sent @" + serPi5 + "/config.txt to " + ipPi5,
}

var mbPi5 = []string{
	`time="2026-12-03T20:30:25Z" level=info msg="HTTP GET /ipxe?mac=2c-cf-67-00-00-02&uuid=00d03115-0000-0000-1000-00009abcdef0&serial=100000009ABCDEF0&hostname=&domain=localdomain&arch=arm64"`,
	`time="2026-12-03T20:30:25Z" level=info msg="No matching profile" labels="map[arch:arm64 mac:2c:cf:67:00:00:02]"`,
}

const nfsStatusPi4 = `{"updated": "2026-12-03T20:21:30Z", "clean": [{"name": "debian-arm64", "versioned": true, "current": "debian-arm64@20261202-0000000", "versions": ["debian-arm64@20261202-0000000", "debian-arm64@20261201-1111111"], "mounted_below": []}],
 "machine": [{"name": "debian-dc-a6-32-00-00-01", "layered_on": null, "changes_bytes": null}],
 "clients": [{"ip": "192.0.2.71", "nfsv3": true, "nfsv4": false, "last_seen": "2026-12-03T20:21:25Z"}]}`

const iscsiStatusUEFI = `{"updated": "2026-12-03T20:11:00Z", "bases": [{"name": "debian", "size": 4294967296, "used": 1000}],
 "disks": [{"name": "debian-02-00-00-00-00-11", "size": 4294967296, "used": 2000, "target": "iqn.2026-11.pxe.stack:debian-02-00-00-00-00-11",
   "connected": [{"initiator": "iqn.2026-11.pxe.stack:client-02-00-00-00-00-11", "ip": "192.0.2.51"}]}]}`

const hostScriptUEFI = "#!ipxe\n# iSCSI disk of this machine\nsanboot iscsi:${next-server}:::1:iqn.2026-11.pxe.stack:debian-${mac:hexhyp} ||\n"

const groupPi4 = `{"id": "debian-nfs-pi4", "name": "Debian over NFS", "profile": "debian-nfs-aarch64", "selector": {"mac": "DC:A6:32:00:00:01"}}`
const profileNFS = `{"id": "debian-nfs-aarch64", "name": "Debian 13 arm64, root on NFS",
 "boot": {"kernel": "nfs://${next-server}/rw/debian-${mac:hexhyp}/boot/vmlinuz", "initrd": ["nfs://${next-server}/rw/debian-${mac:hexhyp}/boot/initrd.img"],
 "args": ["root=/dev/nfs", "nfsroot=${next-server}:/rw/debian-${mac:hexhyp},vers=3,tcp,nolock", "rw"]}}`

// fullDeployment writes the four sequences, Matchbox, the status files and
// the host script, and reads everything once.
func fullDeployment(t *testing.T) (*deployment, *App) {
	t.Helper()
	d := newDeployment(t)
	var all []string
	all = append(all, seqBIOS...)
	all = append(all, seqUEFI...)
	all = append(all, seqPi4...)
	all = append(all, seqPi5...)
	d.write(t, "log/dnsmasq.log", fileLog(all...))
	d.write(t, "log/matchbox.log", strings.Join(append(append([]string{}, mbPi4...), mbPi5...), "\n")+"\n")
	d.write(t, "tftp/ipxe/matchbox.ipxe", "#!ipxe\n")
	d.write(t, "tftp/ipxe/hosts/02-00-00-00-00-11.ipxe", hostScriptUEFI)
	d.write(t, "matchbox/groups/debian-nfs-pi4.json", groupPi4)
	d.write(t, "matchbox/profiles/debian-nfs-aarch64.json", profileNFS)
	d.write(t, "nfs/status.json", nfsStatusPi4)
	d.write(t, "iscsi/status.json", iscsiStatusUEFI)
	d.write(t, "tftp/"+serPi5+"/.rpi-uefi-stage", "rpi5\n")
	d.write(t, "tftp/"+serPi5+"/rpi5-uefi.txt", "model=rpi5\nbuilt=2026-12-01T00:00:00Z\n")
	d.write(t, "tftp/"+serPi5+"/RPI_EFI.fd", "")
	a := d.app(t, mustTime("2026-12-03T21:00:00Z"))
	newPoller(a).once(true)
	return d, a
}

func lastBoot(t *testing.T, a *App, mac string) (*Machine, *Boot) {
	t.Helper()
	m := a.eng.Machines[mac]
	if m == nil {
		t.Fatalf("machine %s not seen; have %v", mac, keys(a.eng.Machines))
	}
	if len(m.Boots) == 0 {
		t.Fatalf("%s has no boots", mac)
	}
	return m, m.Boots[len(m.Boots)-1]
}

func keys(m map[string]*Machine) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestBootsPerPlatform(t *testing.T) {
	_, a := fullDeployment(t)
	if len(a.eng.Machines) != 4 {
		t.Fatalf("machines %v", keys(a.eng.Machines))
	}

	m, b := lastBoot(t, a, macBIOS)
	if len(m.Boots) != 1 || b.Platform != PfX86BIOS || b.IP != ipBIOS || b.Stage != StChain || !b.Default {
		t.Errorf("BIOS boot %+v", b)
	}
	if got := b.gotTo(); !strings.Contains(got, "default chain loaded") || !strings.Contains(got, "left iPXE") {
		t.Errorf("BIOS got to %q", got)
	}
	if b.decidedText() != "default" {
		t.Errorf("BIOS decided %q", b.decidedText())
	}

	m, b = lastBoot(t, a, macUEFI)
	if len(m.Boots) != 1 || b.Platform != PfX86UEFI || b.IP != ipUEFI || !b.HostRan {
		t.Errorf("UEFI boot %+v", b)
	}
	if b.Stage != StRoot || !strings.Contains(b.Root, "debian-02-00-00-00-00-11") {
		t.Errorf("UEFI: iSCSI connection not seen: stage %d root %q", b.Stage, b.Root)
	}
	if b.decidedText() != "host script" {
		t.Errorf("UEFI decided %q", b.decidedText())
	}

	m, b = lastBoot(t, a, macPi4)
	if len(m.Boots) != 1 || b.Platform != PfPi || b.Firmware != FwUBoot || b.PiModel != "4" {
		t.Errorf("Pi 4 boot %s/%s/%s, %d boots", b.Platform, b.Firmware, b.PiModel, len(m.Boots))
	}
	if m.Serial != serPi4 {
		t.Errorf("Pi 4 serial %q", m.Serial)
	}
	if b.MBMatch == nil || !*b.MBMatch || b.decidedText() != "Matchbox profile" {
		t.Errorf("Pi 4 Matchbox: %v %q", b.MBMatch, b.decidedText())
	}
	if b.Stage != StRoot || !strings.Contains(b.Root, "NFS") {
		t.Errorf("Pi 4: NFS client not seen: %d %q", b.Stage, b.Root)
	}
	foundAsset := false
	for _, e := range b.Events {
		if strings.Contains(e.Text, "/assets/debian/vmlinuz") && e.Stage == StKernel {
			foundAsset = true
		}
	}
	if !foundAsset {
		t.Errorf("Pi 4: Matchbox asset not given to the boot: %+v", b.Events)
	}

	m, b = lastBoot(t, a, macPi5)
	if len(m.Boots) != 2 {
		t.Fatalf("Pi 5: %d boots, want 2 (restart by the boot ROM)", len(m.Boots))
	}
	first := m.Boots[0]
	if first.Platform != PfPi || first.Firmware != FwUEFI || first.PiModel != "5" || first.Stage != StChain || !first.Default {
		t.Errorf("Pi 5 first boot %+v", first)
	}
	if first.MBMatch == nil || *first.MBMatch {
		t.Errorf("Pi 5: Matchbox should have had no group")
	}
	if !strings.HasPrefix(first.decidedText(), "default (no Matchbox group)") {
		t.Errorf("Pi 5 decided %q", first.decidedText())
	}
	if b.Stage != StFirmware {
		t.Errorf("Pi 5 second boot stage %d", b.Stage)
	}
	if m.Serial != serPi5 || a.eng.Serials[serPi5] != macPi5 {
		t.Errorf("Pi 5 serial %q / %q", m.Serial, a.eng.Serials[serPi5])
	}
	if len(a.eng.Unknown) != 0 {
		t.Errorf("unjoined addresses: %+v", a.eng.Unknown)
	}
}

// boot.ipxe twice in one boot: the first round found no Matchbox group and
// loaded the default, then boot.ipxe was chained again (from the iPXE shell)
// and Matchbox answered with a profile. The boot was decided by Matchbox.
func TestDecisionMadeAgain(t *testing.T) {
	d := newDeployment(t)
	var seq []string
	for _, l := range seqPi5 {
		if strings.Contains(l, " 404 ") {
			break
		}
		seq = append(seq, l)
	}
	seq = append(seq,
		"Dec  3 20:31:00 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to "+ipPi5,
		"Dec  3 20:31:00 dnsmasq-tftp[1]: file @ipxe/hosts/2c-cf-67-00-00-02.ipxe not found for "+ipPi5,
		"Dec  3 20:31:00 dnsmasq-tftp[1]: sent @ipxe/matchbox.ipxe to "+ipPi5,
	)
	mb := append(append([]string{}, mbPi5...),
		`time="2026-12-03T20:31:00Z" level=info msg="HTTP GET /ipxe?mac=2c-cf-67-00-00-02&uuid=00d03115-0000-0000-1000-00009abcdef0&serial=100000009ABCDEF0&hostname=&domain=localdomain&arch=arm64"`,
		`time="2026-12-03T20:31:01Z" level=info msg="HTTP GET /assets/debian/vmlinuz"`,
	)
	d.write(t, "log/dnsmasq.log", fileLog(seq...))
	d.write(t, "log/matchbox.log", strings.Join(mb, "\n")+"\n")
	d.write(t, "tftp/ipxe/matchbox.ipxe", "#!ipxe\n")
	a := d.app(t, mustTime("2026-12-03T21:00:00Z"))
	newPoller(a).once(true)
	m, b := lastBoot(t, a, macPi5)
	if len(m.Boots) != 1 {
		t.Fatalf("%d boots, want 1", len(m.Boots))
	}
	if b.Default || b.MBMatch == nil || !*b.MBMatch {
		t.Errorf("default %v, Matchbox match %v: want the second round's answer", b.Default, b.MBMatch)
	}
	if got := b.decidedText(); got != "Matchbox profile" {
		t.Errorf("decided %q, want %q", got, "Matchbox profile")
	}
}

func TestDecisions(t *testing.T) {
	_, a := fullDeployment(t)
	v := a.machinesView()
	got := map[string]Decision{}
	for _, r := range v.Machines {
		got[r.MAC] = r.Decision
	}
	if d := got[macUEFI]; d.Kind != "host-script" || len(d.Uses.Disks) != 1 || d.Uses.Disks[0] != "debian-02-00-00-00-00-11" {
		t.Errorf("UEFI decision %+v", d)
	}
	if d := got[macPi4]; d.Kind != "matchbox" || d.Group != "debian-nfs-pi4" || d.Profile != "debian-nfs-aarch64" ||
		len(d.Uses.NFSRoots) != 1 || d.Uses.NFSRoots[0] != "rw/debian-dc-a6-32-00-00-01" {
		t.Errorf("Pi 4 decision %+v", d)
	}
	if d := got[macPi5]; d.Kind != "default" || !strings.Contains(d.What, "netboot.xyz") {
		t.Errorf("Pi 5 decision %+v", d)
	}
	if d := got[macBIOS]; d.Kind != "default" || !strings.HasPrefix(d.LabelsFrom, "assumed") || d.Labels["arch"] != "i386" {
		t.Errorf("BIOS decision %+v", d)
	}
	// without Matchbox the group does not count
	a.cfg.Matchbox = "off"
	for _, r := range a.machinesView().Machines {
		if r.MAC == macPi4 && r.Decision.Kind != "default" {
			t.Errorf("Matchbox off, Pi 4 decided by %s", r.Decision.By)
		}
	}
	// the roots page links the configured root to the machine
	a.cfg.Matchbox = "on"
	rv := a.rootsView()
	if len(rv.Roots) != 1 || len(rv.Roots[0].ConfiguredFor) != 1 || rv.Roots[0].ConfiguredFor[0].MAC != macPi4 {
		t.Errorf("roots %+v", rv.Roots)
	}
	if len(rv.Clients) != 1 || rv.Clients[0].Machine == nil || rv.Clients[0].Machine.MAC != macPi4 {
		t.Errorf("NFS client not linked: %+v", rv.Clients)
	}
	dv := a.disksView()
	if len(dv.Disks) != 1 || len(dv.Disks[0].Connected) != 1 || dv.Disks[0].Connected[0].Machine == nil ||
		dv.Disks[0].Connected[0].Machine.MAC != macUEFI || len(dv.Disks[0].ConfiguredFor) != 1 {
		t.Errorf("disks %+v", dv.Disks)
	}
}

func TestJoinByNeighbourTable(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "proc/net/arp", "IP address       HW type     Flags       HW address            Mask     Device\n"+
		"192.0.2.60       0x1         0x2         02:00:00:00:00:20     *        eth0\n"+
		"192.0.2.61       0x1         0x0         00:00:00:00:00:00     *        eth0\n"+
		"192.0.2.62       0x1         0x2         02:00:00:00:00:22     *        eth0\n")
	now := mustTime("2026-12-03T21:00:00Z")
	a := d.app(t, now)
	p := newPoller(a)
	p.once(true)
	// after the table was read: a machine asks ProxyDHCP (the line has no
	// address) and fetches a file; two other addresses fetch files and never
	// asked DHCP
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  3 21:00:04 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00007:UNDI:003001",
		"Dec  3 21:00:04 dnsmasq-dhcp[1]: 1 PXE(eth0) 02:00:00:00:00:20 proxy",
		"Dec  3 21:00:05 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.60",
		"Dec  3 21:02:00 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.61",
		"Dec  3 21:02:00 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to 192.0.2.62",
		"Dec  3 21:02:00 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.62"))
	p.once(true)
	if m := a.eng.Machines["02:00:00:00:00:20"]; m == nil || len(m.Boots) != 1 || m.Boots[0].Stage != StBoot {
		t.Fatalf("not joined by the neighbour table: %+v", m)
	}
	if a.eng.Unknown["192.0.2.61"] == nil {
		t.Errorf("incomplete neighbour entry was used")
	}
	// a host that only reads files (monitoring, a test) is not a booting
	// machine, although the neighbour table knows its MAC
	if m := a.eng.Machines["02:00:00:00:00:22"]; m != nil {
		t.Errorf("TFTP requests alone made a machine: %+v, boots %d", m, len(m.Boots))
	}
	if u := a.eng.Unknown["192.0.2.62"]; u == nil || u.Requests != 2 {
		t.Errorf("requests of the reading host not listed by address: %+v", a.eng.Unknown)
	}
	for _, r := range a.machinesView().Machines {
		if r.MAC == "02:00:00:00:00:22" {
			t.Errorf("the reading host has a row on the Machines page")
		}
	}
}

// The request for boot.ipxe comes milliseconds before the one that names the
// MAC (ipxe/hosts/<mac>.ipxe): with the address known from the neighbour
// table only and no DHCP line (the network's own DHCP server pointed the
// machine here), both still make one boot of that machine.
func TestNeighbourTableAndNamingPath(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "proc/net/arp", "IP address       HW type     Flags       HW address            Mask     Device\n"+
		"192.0.2.63       0x1         0x2         02:00:00:00:00:23     *        eth0\n")
	a := d.app(t, mustTime("2026-12-03T21:00:00Z"))
	p := newPoller(a)
	p.once(true)
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  3 21:00:05 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.63",
		"Dec  3 21:00:05 dnsmasq-tftp[1]: file @ipxe/hosts/02-00-00-00-00-23.ipxe not found for 192.0.2.63"))
	p.once(true)
	m := a.eng.Machines["02:00:00:00:00:23"]
	if m == nil || len(m.Boots) != 1 || m.Boots[0].Stage < StBoot || len(m.Boots[0].Events) != 2 {
		t.Fatalf("boot.ipxe and the host script request are not one boot: %+v", m)
	}
	if len(a.eng.Unknown) != 0 {
		t.Errorf("listed by address: %+v", a.eng.Unknown)
	}
}

func TestJoinAmbiguousWindowAndAddressReuse(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(
		// two machines answered in the same second: the TFTP request of an
		// unknown address stays unjoined
		"Dec  3 21:00:00 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00007:UNDI:003001",
		"Dec  3 21:00:00 dnsmasq-dhcp[1]: 1 PXE(eth0) 02:00:00:00:00:30 proxy",
		"Dec  3 21:00:00 dnsmasq-dhcp[1]: 2 vendor class: PXEClient:Arch:00007:UNDI:003001",
		"Dec  3 21:00:00 dnsmasq-dhcp[1]: 2 PXE(eth0) 02:00:00:00:00:31 proxy",
		"Dec  3 21:00:01 dnsmasq-tftp[1]: sent @ipxe/snponly-x86_64.efi to 192.0.2.90",
		// one address, two machines one after the other (port 4011 lines)
		"Dec  3 21:10:00 dnsmasq-dhcp[1]: 3 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  3 21:10:00 dnsmasq-dhcp[1]: 3 PXE(eth0) 192.0.2.80 02:00:00:00:00:40 ipxe/ipxe.kpxe",
		"Dec  3 21:10:01 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to 192.0.2.80",
		"Dec  3 21:40:00 dnsmasq-dhcp[1]: 4 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  3 21:40:00 dnsmasq-dhcp[1]: 4 PXE(eth0) 192.0.2.80 02:00:00:00:00:41 ipxe/ipxe.kpxe",
		"Dec  3 21:40:01 dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to 192.0.2.80",
		// a request naming the MAC in its path joins the address
		"Dec  3 21:50:00 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.95",
		"Dec  3 21:50:00 dnsmasq-tftp[1]: file @ipxe/hosts/02-00-00-00-00-50.ipxe not found for 192.0.2.95",
	))
	a := d.app(t, mustTime("2026-12-03T22:00:00Z"))
	newPoller(a).once(true)
	if u := a.eng.Unknown["192.0.2.90"]; u == nil || u.Requests != 1 {
		t.Errorf("ambiguous request joined: %+v", a.eng.Unknown)
	}
	for _, mac := range []string{"02:00:00:00:00:40", "02:00:00:00:00:41"} {
		m := a.eng.Machines[mac]
		if m == nil || len(m.Boots) != 1 || m.Boots[0].Stage != StIPXE {
			t.Errorf("%s: %+v", mac, m)
		}
	}
	if m := a.eng.Machines["02:00:00:00:00:50"]; m == nil || len(m.Boots) != 1 || m.Boots[0].Stage != StBoot {
		t.Errorf("boot.ipxe before the host script request not joined: %+v", m)
	}
}

// A host that reads published files over TFTP while exactly one machine
// boots (a test, monitoring): the machine was seen at its own address seconds
// before, so the other address's requests are not joined to its boot by time.
// Seen on a deployment: a Pi 5 restarted from its OS (no boot ROM stage in the
// boot), a test host fetched rpi/u-boot-rpi3.bin 16 s later, and the machine
// was a "Raspberry Pi 3" with a Pi 3's menu until its next power-on.
func TestOtherHostsDownloadIsNotTheBootingMachines(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 1 vendor class: PXEClient",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 1 PXE(eth0) 2c:cf:67:00:00:05 proxy",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 1 tags: pi, eth0",
		"Dec  7 04:28:33 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to 192.0.2.75",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 2 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 2 user class: iPXE-mod",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 2 PXE(eth0) 192.0.2.75 2c:cf:67:00:00:05 tftp://192.0.2.1/ipxe/netbootxyz.ipxe",
		"Dec  7 04:28:34 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to 192.0.2.75",
		"Dec  7 04:28:49 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi3.bin to 192.0.2.99",
		"Dec  7 04:28:55 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi4.bin to 192.0.2.99",
	))
	a := d.app(t, mustTime("2026-12-07T04:40:00Z"))
	newPoller(a).once(true)
	m, b := lastBoot(t, a, "2c:cf:67:00:00:05")
	if b.PiModel != "" || m.PiModel != "" || b.IP != "192.0.2.75" {
		t.Errorf("the other host's downloads set the model: boot %q, machine %q, address %s", b.PiModel, m.PiModel, b.IP)
	}
	for _, ev := range b.Events {
		if strings.Contains(ev.Text, "u-boot-rpi") {
			t.Errorf("the other host's download is an event of the boot: %s", ev.Text)
		}
	}
	if u := a.eng.Unknown["192.0.2.99"]; u == nil || u.Requests != 2 {
		t.Errorf("the other host's requests are not listed by address: %+v", a.eng.Unknown)
	}
}

// A Pi 5 that the ui saw boot through its boot ROM is restarted from its OS
// and the boot is seen from U-Boot on (no firmware stage in it). Files that
// name another model are then joined to that boot from the machine's own
// address (a script fetching another board's file, or another host's read
// joined to it). Seen on a deployment with rpi/u-boot-rpi3.bin and
// rpi/u-boot-rpi4.bin: the first file name with a model in it set the model,
// the machine became a "Raspberry Pi 3", and the boot menu offered it a Pi 3's
// entries and refused its own as "wrong model".
func TestBootWithoutFirmwareStageKeepsModel(t *testing.T) {
	const mac, ip = "02:00:00:00:00:05", "192.0.2.75"
	romBoot := []string{
		// the boot ROM and the Pi 5's own firmware files, then U-Boot and iPXE
		"Dec  7 04:20:00 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  7 04:20:00 dnsmasq-dhcp[1]: 1 PXE(eth0) " + mac + " proxy",
		"Dec  7 04:20:00 dnsmasq-dhcp[1]: 1 tags: pxearch0, pi, eth0",
		"Dec  7 04:20:02 dnsmasq-tftp[1]: sent @config.txt to " + ip,
		"Dec  7 04:20:02 dnsmasq-tftp[1]: sent @rpi/bcm2712-rpi-5-b.dtb to " + ip,
		"Dec  7 04:20:03 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi5.bin to " + ip,
		"Dec  7 04:20:08 dnsmasq-dhcp[1]: 2 vendor class: PXEClient",
		"Dec  7 04:20:08 dnsmasq-dhcp[1]: 2 PXE(eth0) " + mac + " proxy",
		"Dec  7 04:20:08 dnsmasq-dhcp[1]: 2 tags: pi, eth0",
		"Dec  7 04:20:08 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to " + ip,
		"Dec  7 04:20:09 dnsmasq-dhcp[1]: 3 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  7 04:20:09 dnsmasq-dhcp[1]: 3 user class: iPXE-mod",
		"Dec  7 04:20:09 dnsmasq-dhcp[1]: 3 PXE(eth0) " + ip + " " + mac + " tftp://192.0.2.1/ipxe/netbootxyz.ipxe",
		"Dec  7 04:20:09 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ip,
	}
	restart := []string{
		// the restart, seen from U-Boot on; the two reads are joined to it
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 4 vendor class: PXEClient",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 4 PXE(eth0) " + mac + " proxy",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 4 tags: pi, eth0",
		"Dec  7 04:28:33 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to " + ip,
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 5 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 5 user class: iPXE-mod",
		"Dec  7 04:28:33 dnsmasq-dhcp[1]: 5 PXE(eth0) " + ip + " " + mac + " tftp://192.0.2.1/ipxe/netbootxyz.ipxe",
		"Dec  7 04:28:34 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ip,
		"Dec  7 04:28:49 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi3.bin to " + ip,
		"Dec  7 04:28:55 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi4.bin to " + ip,
	}
	menuQuery := url.Values{"arch": {"arm64"}, "platform": {"efi"}}

	t.Run("known from an earlier boot ROM stage", func(t *testing.T) {
		d := newDeployment(t)
		d.write(t, "log/dnsmasq.log", fileLog(append(append([]string{}, romBoot...), restart...)...))
		a := d.app(t, mustTime("2026-12-07T04:40:00Z"))
		newPoller(a).once(true)
		m, b := lastBoot(t, a, mac)
		if len(m.Boots) != 2 || m.Boots[0].PiModel != "5" {
			t.Fatalf("%d boots; first boot model %q", len(m.Boots), m.Boots[0].PiModel)
		}
		if m.Boots[0].ModelBy != ModelFirmware {
			t.Errorf("first boot: model from %q, want from firmware", m.Boots[0].ModelBy)
		}
		n := 0
		for _, ev := range b.Events {
			if strings.Contains(ev.Text, "u-boot-rpi") {
				n++
			}
		}
		if n != 2 {
			t.Fatalf("the replay does not join both reads to the restart (%d joined); it tests nothing", n)
		}
		if m.PiModel != "5" || m.ModelBy != ModelFirmware {
			t.Errorf("machine model %q from %q, want 5 from firmware", m.PiModel, m.ModelBy)
		}
		if b.PiModel != "5" || b.ModelBy != ModelEarlier {
			t.Errorf("restart model %q from %q, want 5 from an earlier boot", b.PiModel, b.ModelBy)
		}
		if mt := menuTarget(m, mac, menuQuery); mt.Model != "rpi5" {
			t.Errorf("boot menu for %s", mt.Describe())
		}
		if got := platformLabel(m.Platform, m.Firmware, m.PiModel, m.ModelBy); got != "Raspberry Pi 5, U-Boot" {
			t.Errorf("machine shown as %q", got)
		}
		if v := bootView(b, false); v.Platform != "Raspberry Pi 5 (model from an earlier boot), U-Boot" {
			t.Errorf("restart shown as %q", v.Platform)
		}
	})

	t.Run("not known yet, then the boot ROM stage", func(t *testing.T) {
		d := newDeployment(t)
		d.write(t, "log/dnsmasq.log", fileLog(restart...))
		a := d.app(t, mustTime("2026-12-07T04:40:00Z"))
		p := newPoller(a)
		p.once(true)
		m, b := lastBoot(t, a, mac)
		// the file name is all there is: kept as a guess, not used by the menu
		if m.PiModel != "3" || m.ModelBy != ModelFileName || b.ModelBy != ModelFileName {
			t.Errorf("machine model %q from %q, boot from %q; want 3 from a file name", m.PiModel, m.ModelBy, b.ModelBy)
		}
		if mt := menuTarget(m, mac, menuQuery); mt.Model != "" || !mt.Pi {
			t.Errorf("boot menu used a guessed model: %s", mt.Describe())
		}
		if got := platformLabel(m.Platform, m.Firmware, m.PiModel, m.ModelBy); got != "Raspberry Pi 3 (model guessed from a file name), U-Boot" {
			t.Errorf("machine shown as %q", got)
		}
		// the next boot through the boot ROM sets the model from firmware
		d.appendTo(t, "log/dnsmasq.log", fileLog(strings.NewReplacer("04:20:", "04:50:").Replace(strings.Join(romBoot, "\n"))))
		p.once(true)
		m, _ = lastBoot(t, a, mac)
		if m.PiModel != "5" || m.ModelBy != ModelFirmware {
			t.Errorf("after the boot ROM stage: machine model %q from %q, want 5 from firmware", m.PiModel, m.ModelBy)
		}
		if mt := menuTarget(m, mac, menuQuery); mt.Model != "rpi5" {
			t.Errorf("boot menu after the boot ROM stage: %s", mt.Describe())
		}
	})

	t.Run("older record without a source", func(t *testing.T) {
		d := newDeployment(t)
		d.write(t, "log/dnsmasq.log", fileLog(restart...))
		a := d.app(t, mustTime("2026-12-07T04:40:00Z"))
		// as saved before the source of the model was recorded
		a.eng.Machines[mac] = &Machine{MAC: mac, Platform: PfPi, Firmware: FwUBoot, PiModel: "5",
			FirstSeen: mustTime("2026-12-06T00:00:00Z"), LastSeen: mustTime("2026-12-06T00:00:00Z")}
		newPoller(a).once(true)
		m, b := lastBoot(t, a, mac)
		if m.PiModel != "5" || b.PiModel != "5" {
			t.Errorf("machine model %q, boot model %q; want 5 kept", m.PiModel, b.PiModel)
		}
	})
}

// One power-on of a Pi 5 under U-Boot whose host script loads the kernel over
// nfs://: U-Boot's DHCP request, the iPXE binary, iPXE's requests, boot.ipxe,
// the host script and iPXE's own NFS read all fall in one second. The nfs
// status file is read every poll, the log only up to a few seconds ago, so
// the status showed the NFS client before the log showed U-Boot's request.
// Seen on a deployment (replayed here with documentation addresses): the NFS
// sighting raised the boot to "root in use", U-Boot's request then counted as
// a firmware request after a boot that had gone past iPXE, and the power-on
// was recorded as two boots, the second without the firmware stage and model.
func TestNFSSightingBeforeFirmwareRequestIsOneBoot(t *testing.T) {
	const mac, ip, ser = "02:00:00:00:00:06", "192.0.2.76", "1234abcd"
	boot := []string{
		"Dec  4 02:18:16 dnsmasq-dhcp[1]: 1 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:18:16 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  4 02:18:16 dnsmasq-dhcp[1]: 1 PXE(eth0) " + mac + " proxy",
		"Dec  4 02:18:16 dnsmasq-dhcp[1]: 1 tags: pxearch0, pi, eth0",
		"Dec  4 02:18:19 dnsmasq-tftp[1]: sent @" + ser + "/config.txt to " + ip,
		"Dec  4 02:18:19 dnsmasq-tftp[1]: file @" + ser + "/pieeprom.sig not found for " + ip,
		"Dec  4 02:18:19 dnsmasq-tftp[1]: sent @" + ser + "/bcm2712-rpi-5-b.dtb to " + ip,
		"Dec  4 02:18:19 dnsmasq-tftp[1]: sent @" + ser + "/u-boot.bin to " + ip,
		"Dec  4 02:18:20 dnsmasq-tftp[1]: sent @" + ser + "/bl31-rpi5.bin to " + ip,
		"Dec  4 02:18:20 dnsmasq-tftp[1]: sent @" + ser + "/u-boot.bin to " + ip,
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 2 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 2 vendor class: PXEClient",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 2 PXE(eth0) " + mac + " proxy",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 2 tags: pi, eth0",
		"Dec  4 02:18:26 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to " + ip,
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 3 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 3 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 3 user class: iPXE-mod",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 3 PXE(eth0) " + mac + " proxy",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 3 tags: custom, pi, eth0",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 4 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 4 user class: iPXE-mod",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 4 PXE(eth0) " + ip + " " + mac + " tftp://192.0.2.10/ipxe/netbootxyz.ipxe",
		"Dec  4 02:18:26 dnsmasq-dhcp[1]: 4 tags: custom, pi, eth0",
		"Dec  4 02:18:26 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to " + ip,
		"Dec  4 02:18:26 dnsmasq-tftp[1]: sent @ipxe/hosts/02-00-00-00-00-06.ipxe to " + ip,
		"Dec  4 02:18:28 dnsmasq-tftp[1]: sent @rpi/upstream/broadcom/bcm2712-rpi-5-b.dtb to " + ip,
	}
	status := func(lastSeen string) string {
		return `{"updated": "` + lastSeen + `", "clean": [], "machine": [],
 "clients": [{"ip": "` + ip + `", "nfsv3": true, "nfsv4": false, "last_seen": "` + lastSeen + `"}]}`
	}
	describe := func(m *Machine) string {
		var s []string
		for _, b := range m.Boots {
			var ev []string
			for _, e := range b.Events {
				ev = append(ev, e.T.Format("15:04:05")+" "+e.Text)
			}
			s = append(s, b.Start.Format("15:04:05")+" ["+strings.Join(ev, "; ")+"]")
		}
		return strings.Join(s, "\n")
	}

	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(boot...))
	d.write(t, "nfs/status.json", status("2026-12-04T02:18:26Z"))
	clock := mustTime("2026-12-04T02:18:27Z")
	a := d.app(t, clock)
	a.now = func() time.Time { return clock }
	p := newPoller(a)
	// a poll one second after the NFS read: the log is handed over up to 5 s
	// ago, the status file as it is now
	p.once(false)
	if m := a.eng.Machines[mac]; m != nil {
		for _, b := range m.Boots {
			for _, e := range b.Events {
				if e.Src == "status" {
					t.Errorf("the NFS sighting was applied before the log reached its second:\n%s", describe(m))
				}
			}
		}
	}
	clock = mustTime("2026-12-04T02:18:40Z")
	p.once(false)
	m, b := lastBoot(t, a, mac)
	if len(m.Boots) != 1 {
		t.Fatalf("one power-on recorded as %d boots:\n%s", len(m.Boots), describe(m))
	}
	if b.PiModel != "5" || b.ModelBy != ModelFirmware || b.Firmware != FwUBoot || !b.HostRan || b.Stage != StRoot {
		t.Errorf("boot: model %q from %q, firmware %q, host script %v, stage %d", b.PiModel, b.ModelBy, b.Firmware, b.HostRan, b.Stage)
	}
	// the sighting is shown after the log's events of its second
	uboot, nfs := -1, -1
	for i, e := range b.Events {
		switch {
		case e.Text == "DHCP from U-Boot":
			uboot = i
		case e.Src == "status":
			nfs = i
		}
	}
	if uboot < 0 || nfs < uboot {
		t.Errorf("NFS sighting at %d, U-Boot's request at %d:\n%s", nfs, uboot, describe(m))
	}

	// What must still start a new boot: a warm restart from iPXE back to
	// U-Boot without the boot ROM (an EFI program exits, U-Boot resets),
	// and a restart from the running OS through the boot ROM.
	d.appendTo(t, "log/dnsmasq.log", fileLog(
		"Dec  4 02:18:50 dnsmasq-dhcp[1]: 5 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:18:50 dnsmasq-dhcp[1]: 5 vendor class: PXEClient",
		"Dec  4 02:18:50 dnsmasq-dhcp[1]: 5 PXE(eth0) "+mac+" proxy",
		"Dec  4 02:18:50 dnsmasq-dhcp[1]: 5 tags: pi, eth0",
		"Dec  4 02:18:50 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to "+ip,
		"Dec  4 02:18:51 dnsmasq-dhcp[1]: 6 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:18:51 dnsmasq-dhcp[1]: 6 vendor class: PXEClient:Arch:00011:UNDI:003010",
		"Dec  4 02:18:51 dnsmasq-dhcp[1]: 6 user class: iPXE-mod",
		"Dec  4 02:18:51 dnsmasq-dhcp[1]: 6 PXE(eth0) "+ip+" "+mac+" tftp://192.0.2.10/ipxe/netbootxyz.ipxe",
		"Dec  4 02:18:51 dnsmasq-dhcp[1]: 6 tags: custom, pi, eth0",
		"Dec  4 02:18:51 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to "+ip,
		"Dec  4 02:20:00 dnsmasq-dhcp[1]: 7 available DHCP subnet: 192.0.2.1/255.255.255.0",
		"Dec  4 02:20:00 dnsmasq-dhcp[1]: 7 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  4 02:20:00 dnsmasq-dhcp[1]: 7 PXE(eth0) "+mac+" proxy",
		"Dec  4 02:20:00 dnsmasq-dhcp[1]: 7 tags: pxearch0, pi, eth0",
		"Dec  4 02:20:02 dnsmasq-tftp[1]: sent @"+ser+"/config.txt to "+ip,
	))
	clock = mustTime("2026-12-04T02:21:00Z")
	p.once(true)
	m, _ = lastBoot(t, a, mac)
	if len(m.Boots) != 3 || !m.Boots[1].Start.Equal(mustTime("2026-12-04T02:18:50Z")) || !m.Boots[2].Start.Equal(mustTime("2026-12-04T02:20:00Z")) {
		t.Errorf("restarts: %d boots, want 3:\n%s", len(m.Boots), describe(m))
	}
}

// Three machines that had one address (two virtual machines that reach the
// network through the PC that runs them, and that PC), each with its last
// boot days ago; then the nfs status lists the address with a request 29
// hours after the newest of those boots. Seen on a deployment (replayed here
// with documentation addresses): the sighting was added to the last boot of
// all three. It belongs to none of them, and is listed under the address.
// Within a boot's time it goes to the one machine last seen there.
func TestNFSSightingOnSharedAddress(t *testing.T) {
	const ip = "192.0.2.59"
	const pc, vmBIOS, vmUEFI = "02:00:00:00:00:01", "02:00:00:00:00:02", "02:00:00:00:00:03"
	status := func(lastSeen string) string {
		return `{"updated": "` + lastSeen + `", "clean": [], "machine": [],
 "clients": [{"ip": "` + ip + `", "nfsv3": true, "nfsv4": false, "last_seen": "` + lastSeen + `"}]}`
	}
	biosBoot := func(ts, xid, mac string) []string {
		return []string{
			ts + " dnsmasq-dhcp[1]: " + xid + "0 available DHCP subnet: 192.0.2.1/255.255.255.0",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 PXE(eth0) " + mac + " proxy",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 tags: pxearch0, eth0",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 PXE(eth0) " + ip + " " + mac + " ipxe/ipxe.kpxe",
			ts + " dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to " + ip,
		}
	}
	var log []string
	log = append(log, biosBoot("Dec  3 03:34:25", "1", pc)...)
	log = append(log, "Dec  3 03:34:26 dnsmasq-tftp[1]: sent @ipxe/boot.ipxe to "+ip)
	// the UEFI VM's DHCP goes to another server; it names itself in a path
	log = append(log,
		"Dec  6 01:20:26 dnsmasq-tftp[1]: sent @ipxe/fcos.ipxe to "+ip,
		"Dec  6 01:20:30 dnsmasq-tftp[1]: file @coreos/ignition/02-00-00-00-00-03.ign not found for "+ip)
	log = append(log, biosBoot("Dec  6 01:22:08", "2", vmBIOS)...)
	log = append(log,
		"Dec  6 01:31:39 dnsmasq-tftp[1]: sent @ipxe/fcos.ipxe to "+ip,
		"Dec  6 01:31:48 dnsmasq-tftp[1]: file @coreos/ignition/02-00-00-00-00-03.ign not found for "+ip)

	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(log...))
	d.write(t, "nfs/status.json", status("2026-12-07T06:39:38Z"))
	clock := mustTime("2026-12-07T06:40:00Z")
	a := d.app(t, clock)
	a.now = func() time.Time { return clock }
	p := newPoller(a)
	p.once(true)
	sighted := func(mac string) bool {
		_, b := lastBoot(t, a, mac)
		for _, e := range b.Events {
			if e.Src == "status" {
				return true
			}
		}
		return false
	}
	for _, mac := range []string{pc, vmBIOS, vmUEFI} {
		if sighted(mac) {
			_, b := lastBoot(t, a, mac)
			t.Errorf("%s: a sighting 29 h after its last boot was added to it (boot %s to %s, got to %q)", mac,
				b.Start.Format(time.RFC3339), b.End.Format(time.RFC3339), b.gotTo())
		}
	}
	if u := a.eng.Unknown[ip]; u == nil || !strings.Contains(u.Root, "NFS client seen") || !u.RootSeen.Equal(mustTime("2026-12-07T06:39:38Z")) {
		t.Errorf("the sighting is not listed under its address: %+v", u)
	}

	// The BIOS VM boots again; a sighting a few seconds later is its own,
	// and only its own.
	d.appendTo(t, "log/dnsmasq.log", fileLog(biosBoot("Dec  7 06:41:00", "3", vmBIOS)...))
	d.write(t, "nfs/status.json", status("2026-12-07T06:41:20Z"))
	clock = mustTime("2026-12-07T06:42:00Z")
	p.once(true)
	if !sighted(vmBIOS) {
		_, b := lastBoot(t, a, vmBIOS)
		t.Errorf("the BIOS VM's sighting is not in its boot: %+v", b.Events)
	}
	for _, mac := range []string{pc, vmUEFI} {
		if sighted(mac) {
			t.Errorf("%s: the BIOS VM's sighting was added to it too", mac)
		}
	}
}

// The iscsi status names an address, an initiator and a disk, and a
// connection lasts as long as the machine runs from the disk. Two machines
// had one address at different times; a connection from it days later whose
// record names no MAC belongs to neither (it is listed under the address),
// one whose disk is named after a machine's MAC is that machine's, and a
// machine that boots and connects seconds later gets its connection, once the
// log has been handed over past it, and keeps it while it stays connected.
func TestISCSIConnectionOnSharedAddress(t *testing.T) {
	const ip = "192.0.2.61"
	const first, second = "02:00:00:00:00:01", "02:00:00:00:00:02"
	const ipxeIQN, osIQN = "iqn.2010-04.org.ipxe:0123abcd", "iqn.1993-08.org.debian:01:0123456789ab"
	status := func(updated string, conns ...[2]string) string {
		var disks []string
		for _, c := range conns {
			disks = append(disks, `{"name": "`+c[0]+`", "size": 1, "used": 1, "target": "iqn.2026-11.pxe.stack:`+c[0]+
				`", "connected": [{"initiator": "`+c[1]+`", "ip": "`+ip+`"}]}`)
		}
		return `{"updated": "` + updated + `", "bases": [], "disks": [` + strings.Join(disks, ", ") + `]}`
	}
	biosBoot := func(ts, xid, mac string) []string {
		return []string{
			ts + " dnsmasq-dhcp[1]: " + xid + "0 available DHCP subnet: 192.0.2.1/255.255.255.0",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 PXE(eth0) " + mac + " proxy",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 tags: pxearch0, eth0",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 PXE(eth0) " + ip + " " + mac + " ipxe/ipxe.kpxe",
			ts + " dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to " + ip,
		}
	}
	var log []string
	log = append(log, biosBoot("Dec  3 10:00:00", "1", first)...)
	log = append(log, biosBoot("Dec  5 10:00:00", "2", second)...)

	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(log...))
	d.write(t, "iscsi/status.json", status("2026-12-08T12:00:00Z", [2]string{"test", ipxeIQN}))
	clock := mustTime("2026-12-08T12:00:30Z")
	a := d.app(t, clock)
	a.now = func() time.Time { return clock }
	p := newPoller(a)
	sightings := func(mac string) []string {
		_, b := lastBoot(t, a, mac)
		var s []string
		for _, e := range b.Events {
			if e.Src == "status" {
				s = append(s, e.T.Format(time.RFC3339)+" "+e.Text)
			}
		}
		return s
	}

	// days after both boots, a record that names no machine
	p.once(true)
	for _, mac := range []string{first, second} {
		if s := sightings(mac); len(s) != 0 {
			t.Errorf("%s: a connection days after its last boot was added to it: %v", mac, s)
		}
	}
	if u := a.eng.Unknown[ip]; u == nil || !strings.Contains(u.Root, "iSCSI disk test connected") {
		t.Errorf("the connection is not listed under its address: %+v", u)
	}

	// the disk is named after the first machine's MAC: its own, however long
	// after its boot, and not the second machine's
	d.write(t, "iscsi/status.json", status("2026-12-08T12:10:00Z", [2]string{"debian-02-00-00-00-00-01", osIQN}))
	clock = mustTime("2026-12-08T12:10:30Z")
	p.once(true)
	if s := sightings(first); len(s) != 1 || !strings.Contains(s[0], "debian-02-00-00-00-00-01") {
		t.Errorf("the connection to the first machine's disk is not in its boot: %v", s)
	}
	if s := sightings(second); len(s) != 0 {
		t.Errorf("the first machine's disk was added to the second machine: %v", s)
	}

	// the second machine boots and connects seconds later (its initiator and
	// disk name no MAC); the connection waits for the log to reach it
	d.appendTo(t, "log/dnsmasq.log", fileLog(biosBoot("Dec  8 12:20:00", "3", second)...))
	d.write(t, "iscsi/status.json", status("2026-12-08T12:20:05Z", [2]string{"test", ipxeIQN}))
	clock = mustTime("2026-12-08T12:20:06Z")
	p.once(false)
	if s := sightings(second); len(s) != 0 {
		t.Errorf("the connection was applied before the log reached its second: %v", s)
	}
	clock = mustTime("2026-12-08T12:20:40Z")
	p.once(false)
	if s := sightings(second); len(s) != 1 || !strings.HasPrefix(s[0], "2026-12-08T12:20:05Z iSCSI disk test connected") {
		t.Errorf("the second machine's connection is not in its new boot: %v", s)
	}
	if s := sightings(first); len(s) != 1 {
		t.Errorf("the second machine's connection was added to the first machine: %v", s)
	}

	// still connected two days later: kept, not added again, not listed
	// under the address
	u0 := a.eng.Unknown[ip]
	if u0 == nil {
		t.Fatalf("no entry for the address")
	}
	before := *u0
	d.write(t, "iscsi/status.json", status("2026-12-10T12:20:00Z", [2]string{"test", ipxeIQN}))
	clock = mustTime("2026-12-10T12:20:30Z")
	p.once(true)
	if s := sightings(second); len(s) != 1 {
		t.Errorf("a connection that lasts was added again: %v", s)
	}
	if u := a.eng.Unknown[ip]; !u.RootSeen.Equal(before.RootSeen) {
		t.Errorf("a connection the boot shows was listed under its address: %+v", u)
	}
}

func TestMACInName(t *testing.T) {
	for in, want := range map[string]string{
		"debian-02-00-00-00-00-01":                       "02:00:00:00:00:01",
		"iqn.2026-11.pxe.stack:client-02-00-00-00-00-0A": "02:00:00:00:00:0a",
		"raspios-02-00-00-00-00-01-old":                  "02:00:00:00:00:01",
		"02-00-00-00-00-01":                              "02:00:00:00:00:01",
		"iqn.2010-04.org.ipxe:0123abcd":                  "",
		"iqn.1993-08.org.debian:01:0123456789ab":         "",
		"test":                                           "",
		"0a-02-00-00-00-00-01":                           "",
		"02-00-00-00-00-01-0b":                           "",
	} {
		if got := macInName(in); got != want {
			t.Errorf("macInName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHistorySurvivesRestartAndCap(t *testing.T) {
	d, a := fullDeployment(t)
	a.save()
	// a new process on the same data directory, the log file gone (rotated
	// away twice): the boots are still there
	d.write(t, "log/dnsmasq.log", "")
	b := d.app(t, mustTime("2026-12-03T22:00:00Z"))
	newPoller(b).once(true)
	if m := b.eng.Machines[macPi5]; m == nil || len(m.Boots) != 2 {
		t.Fatalf("history lost: %+v", m)
	}
	// cap: at most BootsCap boots per machine
	e := newEngine(3)
	m := e.machine(macBIOS, time.Time{})
	t0 := mustTime("2026-12-03T00:00:00Z")
	for i := 0; i < 10; i++ {
		e.boot(m, t0.Add(time.Duration(i)*time.Hour), skFirmware)
	}
	if len(m.Boots) != 3 || !m.Boots[0].Start.Equal(t0.Add(7*time.Hour)) {
		t.Fatalf("cap: %d boots, first %v", len(m.Boots), m.Boots[0].Start)
	}
}

// Pi 3 under U-Boot: the boot ROM loads bootcode.bin from the root, and
// bootcode.bin asks DHCP again before it loads start.elf: one boot, not two.
func TestPi3BootcodeIsOneBoot(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  4 00:33:16 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  4 00:33:16 dnsmasq-dhcp[1]: 1 PXE(eth0) b8:27:eb:00:00:03 proxy",
		"Dec  4 00:33:16 dnsmasq-dhcp[1]: 1 tags: pxearch0, pi, eth0",
		"Dec  4 00:33:18 dnsmasq-tftp[1]: file @bootsig.bin not found for 192.0.2.73",
		"Dec  4 00:33:18 dnsmasq-tftp[1]: sent @bootcode.bin to 192.0.2.73",
		"Dec  4 00:33:23 dnsmasq-dhcp[1]: 2 vendor class: PXEClient:Arch:00000:UNDI:002001",
		"Dec  4 00:33:23 dnsmasq-dhcp[1]: 2 PXE(eth0) b8:27:eb:00:00:03 proxy",
		"Dec  4 00:33:23 dnsmasq-dhcp[1]: 2 tags: pxearch0, pi, eth0",
		"Dec  4 00:33:25 dnsmasq-tftp[1]: file @12345678/start.elf not found for 192.0.2.73",
		"Dec  4 00:33:27 dnsmasq-tftp[1]: sent @start.elf to 192.0.2.73",
		"Dec  4 00:33:29 dnsmasq-tftp[1]: sent @rpi/u-boot-rpi3.bin to 192.0.2.73",
		"Dec  4 00:33:36 dnsmasq-dhcp[1]: 3 vendor class: PXEClient",
		"Dec  4 00:33:36 dnsmasq-dhcp[1]: 3 PXE(eth0) b8:27:eb:00:00:03 proxy",
		"Dec  4 00:33:36 dnsmasq-dhcp[1]: 3 tags: pi, eth0",
		"Dec  4 00:33:43 dnsmasq-tftp[1]: sent @ipxe/snponly-arm64-rpi.efi to 192.0.2.73",
	))
	a := d.app(t, mustTime("2026-12-04T01:00:00Z"))
	newPoller(a).once(true)
	m, b := lastBoot(t, a, "b8:27:eb:00:00:03")
	if len(m.Boots) != 1 || b.PiModel != "3" || b.Firmware != FwUBoot || b.Stage != StIPXE || m.Serial != "12345678" {
		t.Fatalf("%d boots, last %+v, serial %q", len(m.Boots), b, m.Serial)
	}
}

// A Pi's first boot that the ui sees, with another host reading published
// files in the seconds of the board's firmware stage, before the board's own
// first file: nothing is known about the board's address yet, so the other
// host's first read is joined to it by time, and with "the first file that
// names a model decides" its model was the other host's. The model must come
// from the board's own address, which the board names itself later in the
// boot (its address and MAC in iPXE's DHCP line, or its MAC in the host
// script's path); a model must not reach the machine before that settles it.
// For a Pi 3, Pi 4 and Pi 5, the log read at once and as it is written; and
// an x86-64 UEFI machine, whose boot keeps its own address.
func TestForeignReadInFirstFirmwareStage(t *testing.T) {
	const other = "192.0.2.99"
	type board struct {
		name, mac, ip, model string
		log                  []string
		foreign              []string // other model files the other host reads
	}
	dhcp := func(ts, xid, mac, vendor, tags string, extra ...string) []string {
		l := []string{ts + " dnsmasq-dhcp[1]: " + xid + " available DHCP subnet: 192.0.2.1/255.255.255.0",
			ts + " dnsmasq-dhcp[1]: " + xid + " vendor class: " + vendor}
		l = append(l, extra...)
		return append(l, ts+" dnsmasq-dhcp[1]: "+xid+" PXE(eth0) "+mac+" proxy",
			ts+" dnsmasq-dhcp[1]: "+xid+" tags: "+tags)
	}
	tftp := func(ts, file, ip string) string {
		return ts + " dnsmasq-tftp[1]: sent @" + file + " to " + ip
	}
	cat := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	// iPXE after U-Boot: with its address in the DHCP line (port 4011), or
	// without (the address then only from the host script's path)
	ipxe := func(ts, mac, ip string, port4011 bool) []string {
		l := dhcp(ts, "9", mac, "PXEClient:Arch:00011:UNDI:003010", "custom, pi, eth0",
			ts+" dnsmasq-dhcp[1]: 9 user class: iPXE-mod")
		if port4011 {
			l = append(l,
				ts+" dnsmasq-dhcp[1]: 10 vendor class: PXEClient:Arch:00011:UNDI:003010",
				ts+" dnsmasq-dhcp[1]: 10 user class: iPXE-mod",
				ts+" dnsmasq-dhcp[1]: 10 PXE(eth0) "+ip+" "+mac+" "+chainURI,
				ts+" dnsmasq-dhcp[1]: 10 tags: custom, pi, eth0")
		}
		return append(l, tftp(ts, "ipxe/boot.ipxe", ip),
			ts+" dnsmasq-tftp[1]: file @ipxe/hosts/"+strings.ReplaceAll(mac, ":", "-")+".ipxe not found for "+ip)
	}
	boards := []board{
		{name: "Pi 5", mac: "02:00:00:00:00:07", ip: "192.0.2.77", model: "5", foreign: []string{"rpi/u-boot-rpi3.bin", "rpi/u-boot-rpi4.bin"},
			log: cat(
				dhcp("Dec  4 02:18:16", "1", "02:00:00:00:00:07", "PXEClient:Arch:00000:UNDI:002001", "pxearch0, pi, eth0"),
				[]string{
					tftp("Dec  4 02:18:19", "1234abcd/config.txt", "192.0.2.77"),
					tftp("Dec  4 02:18:19", "1234abcd/bcm2712-rpi-5-b.dtb", "192.0.2.77"),
					tftp("Dec  4 02:18:20", "1234abcd/u-boot.bin", "192.0.2.77"),
				},
				dhcp("Dec  4 02:18:26", "2", "02:00:00:00:00:07", "PXEClient", "pi, eth0"),
				[]string{tftp("Dec  4 02:18:26", "ipxe/snponly-arm64-rpi.efi", "192.0.2.77")},
				ipxe("Dec  4 02:18:27", "02:00:00:00:00:07", "192.0.2.77", true))},
		{name: "Pi 4", mac: "02:00:00:00:00:08", ip: "192.0.2.78", model: "4", foreign: []string{"rpi/u-boot-rpi3.bin", "rpi/u-boot-rpi5.bin"},
			log: cat(
				dhcp("Dec  4 02:18:16", "1", "02:00:00:00:00:08", "PXEClient:Arch:00000:UNDI:002001", "pxearch0, pi, eth0"),
				[]string{
					"Dec  4 02:18:19 dnsmasq-tftp[1]: file @1234abce/start4.elf not found for 192.0.2.78",
					tftp("Dec  4 02:18:19", "start4.elf", "192.0.2.78"),
					tftp("Dec  4 02:18:19", "config.txt", "192.0.2.78"),
					tftp("Dec  4 02:18:20", "fixup4.dat", "192.0.2.78"),
					tftp("Dec  4 02:18:20", "rpi/bcm2711-rpi-4-b.dtb", "192.0.2.78"),
					tftp("Dec  4 02:18:21", "rpi/u-boot-rpi4.bin", "192.0.2.78"),
				},
				dhcp("Dec  4 02:18:26", "2", "02:00:00:00:00:08", "PXEClient", "pi, eth0"),
				[]string{tftp("Dec  4 02:18:26", "ipxe/snponly-arm64-rpi.efi", "192.0.2.78")},
				ipxe("Dec  4 02:18:27", "02:00:00:00:00:08", "192.0.2.78", false))},
		{name: "Pi 3", mac: "02:00:00:00:00:09", ip: "192.0.2.79", model: "3", foreign: []string{"rpi/u-boot-rpi4.bin", "rpi/u-boot-rpi5.bin"},
			log: cat(
				dhcp("Dec  4 02:18:16", "1", "02:00:00:00:00:09", "PXEClient:Arch:00000:UNDI:002001", "pxearch0, pi, eth0"),
				[]string{tftp("Dec  4 02:18:19", "bootcode.bin", "192.0.2.79")},
				dhcp("Dec  4 02:18:20", "2", "02:00:00:00:00:09", "PXEClient:Arch:00000:UNDI:002001", "pxearch0, pi, eth0"),
				[]string{
					"Dec  4 02:18:21 dnsmasq-tftp[1]: file @1234abcf/start.elf not found for 192.0.2.79",
					tftp("Dec  4 02:18:21", "start.elf", "192.0.2.79"),
					tftp("Dec  4 02:18:22", "rpi/u-boot-rpi3.bin", "192.0.2.79"),
				},
				dhcp("Dec  4 02:18:26", "3", "02:00:00:00:00:09", "PXEClient", "pi, eth0"),
				[]string{tftp("Dec  4 02:18:26", "ipxe/snponly-arm64-rpi.efi", "192.0.2.79")},
				ipxe("Dec  4 02:18:27", "02:00:00:00:00:09", "192.0.2.79", true))},
	}
	// the other host reads one file before the board's first and one among
	// the board's own (before: the case of a first boot; among: the order of
	// a known board)
	withForeign := func(bd board, firstAt, secondAt string) []string {
		var out []string
		for _, l := range bd.log {
			if strings.HasPrefix(l, firstAt) && strings.Contains(l, "dnsmasq-tftp") && firstAt != "" {
				out = append(out, tftp(firstAt, bd.foreign[0], other))
				firstAt = ""
			}
			out = append(out, l)
			if secondAt != "" && strings.HasPrefix(l, secondAt) && strings.Contains(l, "dnsmasq-tftp") {
				out = append(out, tftp(secondAt, bd.foreign[1], other))
				secondAt = ""
			}
		}
		return out
	}
	describe := func(m *Machine) string {
		var s []string
		for _, b := range m.Boots {
			for _, e := range b.Events {
				s = append(s, e.T.Format("15:04:05")+" "+e.Text)
			}
		}
		return strings.Join(s, "\n")
	}
	menuQuery := url.Values{"arch": {"arm64"}, "platform": {"efi"}}
	check := func(t *testing.T, a *App, bd board) {
		t.Helper()
		m, b := lastBoot(t, a, bd.mac)
		if len(m.Boots) != 1 {
			t.Fatalf("%d boots:\n%s", len(m.Boots), describe(m))
		}
		if b.PiModel != bd.model || b.ModelBy != ModelFirmware || m.PiModel != bd.model || m.ModelBy != ModelFirmware {
			t.Errorf("boot model %q from %q, machine %q from %q; want %s from firmware:\n%s",
				b.PiModel, b.ModelBy, m.PiModel, m.ModelBy, bd.model, describe(m))
		}
		if b.IP != bd.ip {
			t.Errorf("boot address %s, want %s", b.IP, bd.ip)
		}
		if mt := menuTarget(m, bd.mac, menuQuery); mt.Model != "rpi"+bd.model {
			t.Errorf("boot menu for %s", mt.Describe())
		}
	}
	for _, bd := range boards {
		t.Run(bd.name+", log read at once", func(t *testing.T) {
			d := newDeployment(t)
			d.write(t, "log/dnsmasq.log", fileLog(withForeign(bd, "Dec  4 02:18:19", "Dec  4 02:18:20")...))
			a := d.app(t, mustTime("2026-12-04T03:00:00Z"))
			newPoller(a).once(true)
			check(t, a, bd)
		})
		t.Run(bd.name+", log read as it is written", func(t *testing.T) {
			d := newDeployment(t)
			d.write(t, "log/dnsmasq.log", fileLog(withForeign(bd, "Dec  4 02:18:19", "Dec  4 02:18:20")...))
			clock := mustTime("2026-12-04T02:18:16Z")
			a := d.app(t, clock)
			a.now = func() time.Time { return clock }
			p := newPoller(a)
			for ; clock.Before(mustTime("2026-12-04T02:19:00Z")); clock = clock.Add(time.Second) {
				p.once(false)
				if m := a.eng.Machines[bd.mac]; m != nil && m.PiModel != "" && m.PiModel != bd.model {
					t.Fatalf("at %s the machine is a Pi %s (from %s):\n%s", clock.Format("15:04:05"), m.PiModel, m.ModelBy, describe(m))
				}
			}
			p.once(true)
			check(t, a, bd)
		})
		t.Run(bd.name+", known board's order", func(t *testing.T) {
			// the other host's read comes after the board's first files
			d := newDeployment(t)
			d.write(t, "log/dnsmasq.log", fileLog(withForeign(bd, "", "Dec  4 02:18:20")...))
			a := d.app(t, mustTime("2026-12-04T03:00:00Z"))
			newPoller(a).once(true)
			check(t, a, bd)
		})
	}

	t.Run("Pi 4 starting its OS from the firmware", func(t *testing.T) {
		// config.txt names a kernel: no U-Boot, UEFI or iPXE ends the stage.
		// The server's neighbour table, read at the poll, names the board's
		// address, and the model is the machine's from then on. Without it
		// nothing tells which of the two addresses is the board: no model.
		const mac, ip = "02:00:00:00:00:0b", "192.0.2.81"
		d := newDeployment(t)
		write := func() {
			d.write(t, "log/dnsmasq.log", fileLog(cat(
				dhcp("Dec  4 02:18:16", "1", mac, "PXEClient:Arch:00000:UNDI:002001", "pxearch0, pi, eth0"),
				[]string{
					tftp("Dec  4 02:18:17", "rpi/u-boot-rpi3.bin", other),
					tftp("Dec  4 02:18:19", "start4.elf", ip),
					tftp("Dec  4 02:18:19", "config.txt", ip),
					tftp("Dec  4 02:18:20", "bcm2711-rpi-4-b.dtb", ip),
					tftp("Dec  4 02:18:21", "kernel8.img", ip),
				})...))
		}
		write()
		a := d.app(t, mustTime("2026-12-04T02:18:28Z"))
		newPoller(a).once(true)
		m, b := lastBoot(t, a, mac)
		if b.PiModel != "" || m.PiModel != "" {
			t.Errorf("without the neighbour table: boot model %q from %q, machine %q from %q; want none:\n%s", b.PiModel, b.ModelBy, m.PiModel, m.ModelBy, describe(m))
		}
		d = newDeployment(t)
		write()
		d.write(t, "proc/net/arp", "IP address       HW type     Flags       HW address            Mask     Device\n"+
			ip+"       0x1         0x2         "+mac+"     *        eth0\n")
		a = d.app(t, mustTime("2026-12-04T02:18:28Z"))
		newPoller(a).once(true)
		m, b = lastBoot(t, a, mac)
		if b.PiModel != "4" || b.ModelBy != ModelFirmware || m.PiModel != "4" || m.ModelBy != ModelFirmware {
			t.Errorf("boot model %q from %q, machine %q from %q; want 4 from firmware:\n%s", b.PiModel, b.ModelBy, m.PiModel, m.ModelBy, describe(m))
		}
	})

	t.Run("x86-64 UEFI", func(t *testing.T) {
		// no address in the firmware's DHCP lines: the other host's read of
		// the iPXE binary comes first and is joined by time; the machine
		// names itself in the host script's path
		const mac, ip = "02:00:00:00:00:0a", "192.0.2.80"
		d := newDeployment(t)
		d.write(t, "log/dnsmasq.log", fileLog(cat(
			dhcp("Dec  4 02:18:16", "1", mac, "PXEClient:Arch:00007:UNDI:003001", "eth0"),
			[]string{
				tftp("Dec  4 02:18:16", "ipxe/snponly-x86_64.efi", other),
				tftp("Dec  4 02:18:17", "ipxe/snponly-x86_64.efi", ip),
			},
			dhcp("Dec  4 02:18:19", "2", mac, "PXEClient:Arch:00007:UNDI:003001", "custom, eth0",
				"Dec  4 02:18:19 dnsmasq-dhcp[1]: 2 user class: iPXE-mod"),
			[]string{
				tftp("Dec  4 02:18:19", "ipxe/boot.ipxe", ip),
				tftp("Dec  4 02:18:19", "ipxe/hosts/02-00-00-00-00-0a.ipxe", ip),
			})...))
		a := d.app(t, mustTime("2026-12-04T03:00:00Z"))
		newPoller(a).once(true)
		m, b := lastBoot(t, a, mac)
		if len(m.Boots) != 1 || b.Platform != PfX86UEFI || b.IP != ip || !b.HostRan {
			t.Errorf("%d boots; platform %q, address %s, host script %v:\n%s", len(m.Boots), b.Platform, b.IP, b.HostRan, describe(m))
		}
	})
}

// A machine whose DHCP requests this server does not see (a virtual machine
// behind the network of the host that runs it, whose own DHCP server names
// this TFTP server): its restarts show only as its firmware fetching the iPXE
// binary again, after the earlier start had run boot.ipxe and more. Seen on a
// deployment (replayed here with documentation addresses): an x86-64 UEFI
// virtual machine restarted every few minutes from 08:56 to 09:16, and all of
// it was one boot. Each fetch of the iPXE binary after a boot that has
// already run boot.ipxe is a new start, for each kind of iPXE binary; the
// firmware's second fetch of the same binary a second later, and the default
// chain target when it is an iPXE binary, are not.
func TestRestartSeenOnlyAsIPXEDownload(t *testing.T) {
	tftp := func(ts, file, ip string) string {
		return ts + " dnsmasq-tftp[1]: sent @" + file + " to " + ip
	}
	// a start as the log shows it: the binary (twice for UEFI firmware, which
	// asks for its size first), boot.ipxe, no host script, Matchbox, the menu
	start := func(hm, bin, mac, ip string, twice bool) []string {
		ts := "Dec  9 " + hm
		l := []string{tftp(ts, bin, ip)}
		if twice {
			l = append(l, tftp(ts, bin, ip))
		}
		return append(l,
			tftp(ts, "ipxe/boot.ipxe", ip),
			ts+" dnsmasq-tftp[1]: file @ipxe/hosts/"+strings.ReplaceAll(mac, ":", "-")+".ipxe not found for "+ip,
			tftp(ts, "ipxe/matchbox.ipxe", ip),
			tftp(ts, "ipxe/menu.ipxe", ip))
	}
	starts := func(m *Machine) string {
		var s []string
		for _, b := range m.Boots {
			s = append(s, b.Start.Format("15:04:05")+" "+b.Platform+" "+itoa(len(b.Events))+" events")
		}
		return strings.Join(s, "; ")
	}
	for _, c := range []struct {
		name, mac, ip, bin, platform string
		twice                        bool
	}{
		{"x86-64 UEFI", "02:00:00:00:00:21", "192.0.2.121", "ipxe/snponly-x86_64.efi", PfX86UEFI, true},
		{"x86 BIOS", "02:00:00:00:00:22", "192.0.2.122", "ipxe/ipxe.kpxe", PfX86BIOS, false},
		{"arm64 UEFI", "02:00:00:00:00:23", "192.0.2.123", "ipxe/snponly-arm64.efi", PfARM64, true},
		{"U-Boot", "02:00:00:00:00:24", "192.0.2.124", "ipxe/snponly-arm64-rpi.efi", PfPi, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var log []string
			for _, hm := range []string{"08:56:20", "08:59:16", "09:10:40", "09:11:48"} {
				log = append(log, start(hm, c.bin, c.mac, c.ip, c.twice)...)
			}
			d := newDeployment(t)
			d.write(t, "log/dnsmasq.log", fileLog(log...))
			a := d.app(t, mustTime("2026-12-09T10:00:00Z"))
			newPoller(a).once(true)
			m, _ := lastBoot(t, a, c.mac)
			if len(m.Boots) != 4 {
				t.Fatalf("four starts recorded as %d boots: %s", len(m.Boots), starts(m))
			}
			for i, b := range m.Boots {
				if b.Platform != c.platform || b.Stage != StChain || b.IP != c.ip || len(b.Events) != len(log)/4 {
					t.Errorf("boot %d: %s, stage %d, address %s", i, starts(m), b.Stage, b.IP)
				}
			}
		})
	}

	t.Run("chain target is an iPXE binary", func(t *testing.T) {
		// the default chain target dnsmasq names is an iPXE binary: loading
		// it is a step of the boot, not a restart
		const mac, ip = "02:00:00:00:00:25", "192.0.2.125"
		target := "tftp://192.0.2.10/ipxe/ipxe-x86_64.efi"
		d := newDeployment(t)
		d.write(t, "log/dnsmasq.log", fileLog(
			"Dec  9 08:56:19 dnsmasq-dhcp[1]: 1 vendor class: PXEClient:Arch:00007:UNDI:003001",
			"Dec  9 08:56:19 dnsmasq-dhcp[1]: 1 PXE(eth0) "+mac+" proxy",
			"Dec  9 08:56:19 dnsmasq-dhcp[1]: 1 tags: eth0",
			tftp("Dec  9 08:56:20", "ipxe/snponly-x86_64.efi", ip),
			"Dec  9 08:56:23 dnsmasq-dhcp[1]: 2 vendor class: PXEClient:Arch:00007:UNDI:003001",
			"Dec  9 08:56:23 dnsmasq-dhcp[1]: 2 user class: iPXE-mod",
			"Dec  9 08:56:23 dnsmasq-dhcp[1]: 2 PXE(eth0) "+ip+" "+mac+" "+target,
			"Dec  9 08:56:23 dnsmasq-dhcp[1]: 2 tags: custom, eth0",
			tftp("Dec  9 08:56:24", "ipxe/boot.ipxe", ip),
			"Dec  9 08:56:24 dnsmasq-tftp[1]: file @ipxe/hosts/02-00-00-00-00-25.ipxe not found for "+ip,
			tftp("Dec  9 08:56:24", "ipxe/ipxe-x86_64.efi", ip),
		))
		a := d.app(t, mustTime("2026-12-09T10:00:00Z"))
		newPoller(a).once(true)
		m, b := lastBoot(t, a, mac)
		if len(m.Boots) != 1 || !b.Default {
			t.Errorf("%d boots (%s), default chain loaded %v", len(m.Boots), starts(m), b.Default)
		}
	})
}

// A TFTP request that cannot be joined yet waits (up to 2 minutes of log
// time) for a later line that names its machine; a status file's sighting
// waits only until the log has been handed over past its second. A machine
// whose DHCP this server does not see and whose address it does not know yet
// (a stock iPXE that runs a script fetching its kernel over nfs://, its MAC
// named only by the Ignition request seconds later): its script request and
// the NFS read fall in one second. The sighting was applied while the request
// still waited, found no machine at the address and was listed under it; the
// boot got it only when the status file still showed it at the next poll.
// The sighting belongs to the boot, after the log lines of its second, and
// is not listed under the address.
func TestSightingWaitsForJoinOfItsSecond(t *testing.T) {
	const mac, ip = "02:00:00:00:00:31", "192.0.2.131"
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(
		"Dec  4 01:20:26 dnsmasq-tftp[1]: sent @ipxe/fcos.ipxe to "+ip,
		"Dec  4 01:20:30 dnsmasq-tftp[1]: file @coreos/ignition/02-00-00-00-00-31.ign not found for "+ip,
	))
	d.write(t, "nfs/status.json", `{"updated": "2026-12-04T01:20:32Z", "clean": [], "machine": [],
 "clients": [{"ip": "`+ip+`", "nfsv3": true, "nfsv4": false, "last_seen": "2026-12-04T01:20:26Z"}]}`)
	clock := mustTime("2026-12-04T01:20:33Z")
	a := d.app(t, clock)
	a.now = func() time.Time { return clock }
	p := newPoller(a)
	// the log handed over up to 01:20:28: the script request waits to be
	// joined, the Ignition request is not handed over yet
	p.once(false)
	if len(a.eng.pending) != 1 {
		t.Fatalf("the replay does not hold the script request back (%d waiting); it tests nothing", len(a.eng.pending))
	}
	clock = mustTime("2026-12-04T01:20:40Z")
	p.once(false)
	m, b := lastBoot(t, a, mac)
	var got []string
	for _, e := range b.Events {
		got = append(got, e.T.Format("15:04:05")+" "+e.Src+" "+e.Text)
	}
	if len(m.Boots) != 1 || len(got) != 3 || !strings.HasPrefix(got[1], "01:20:26 status NFS client seen") {
		t.Errorf("%d boots; last boot's events:\n%s", len(m.Boots), strings.Join(got, "\n"))
	}
	if u := a.eng.Unknown[ip]; u != nil {
		t.Errorf("the boot's sighting was listed under its address: %+v", u)
	}
}

// The Disks and Roots pages name the machine of each iSCSI connection and NFS
// client. They took the machine that last had the address (its newest
// binding, however old), while the boots take it by the rule of statusBoot:
// the machine the record names, else the one whose last boot at the address
// the sighting falls in, else none. Two machines had one address days apart;
// days later a connection that names no machine and an NFS client, then a
// connection whose disk names the first machine, were all shown as the second
// machine's, which no boot record shows. The pages name the machine the boots
// give the sighting to.
func TestStatusPagesNameTheSightingsMachine(t *testing.T) {
	const ip = "192.0.2.62"
	const first, second = "02:00:00:00:00:01", "02:00:00:00:00:02"
	const ipxeIQN, osIQN = "iqn.2010-04.org.ipxe:0123abcd", "iqn.1993-08.org.debian:01:0123456789ab"
	biosBoot := func(ts, xid, mac string) []string {
		return []string{
			ts + " dnsmasq-dhcp[1]: " + xid + "0 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "0 PXE(eth0) " + mac + " proxy",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 vendor class: PXEClient:Arch:00000:UNDI:002001",
			ts + " dnsmasq-dhcp[1]: " + xid + "1 PXE(eth0) " + ip + " " + mac + " ipxe/ipxe.kpxe",
			ts + " dnsmasq-tftp[1]: sent @ipxe/ipxe.kpxe to " + ip,
		}
	}
	d := newDeployment(t)
	d.write(t, "log/dnsmasq.log", fileLog(append(biosBoot("Dec  3 10:00:00", "1", first), biosBoot("Dec  5 10:00:00", "2", second)...)...))
	var clock time.Time
	a := d.app(t, clock)
	a.now = func() time.Time { return clock }
	p := newPoller(a)
	shown := func() string {
		var s []string
		ref := func(m *MachineRef) string {
			if m == nil {
				return "none"
			}
			return m.MAC
		}
		for _, dr := range a.disksView().Disks {
			for _, c := range dr.Connected {
				s = append(s, "disk "+dr.Name+": "+ref(c.Machine))
			}
		}
		for _, c := range a.rootsView().Clients {
			s = append(s, "nfs: "+ref(c.Machine))
		}
		return strings.Join(s, "; ")
	}
	for _, step := range []struct {
		name, log, updated, disk, initiator string
		nfs                                 bool
		want                                string
	}{
		{"days after both boots, no machine named", "", "2026-12-08T12:00:00Z", "test", ipxeIQN, true,
			"disk test: none; nfs: none"},
		{"the disk names the first machine", "", "2026-12-08T12:10:00Z", "debian-02-00-00-00-00-01", osIQN, false,
			"disk debian-02-00-00-00-00-01: " + first},
		{"the second machine boots, connects and reads seconds later", "Dec  8 12:20:00", "2026-12-08T12:20:05Z", "test", ipxeIQN, true,
			"disk test: " + second + "; nfs: " + second},
	} {
		if step.log != "" {
			d.appendTo(t, "log/dnsmasq.log", fileLog(biosBoot(step.log, "3", second)...))
		}
		d.write(t, "iscsi/status.json", `{"updated": "`+step.updated+`", "bases": [], "disks": [{"name": "`+step.disk+
			`", "size": 1, "used": 1, "connected": [{"initiator": "`+step.initiator+`", "ip": "`+ip+`"}]}]}`)
		clients := ""
		if step.nfs {
			clients = `{"ip": "` + ip + `", "nfsv3": true, "nfsv4": false, "last_seen": "` + step.updated + `"}`
		}
		d.write(t, "nfs/status.json", `{"updated": "`+step.updated+`", "clean": [], "machine": [], "clients": [`+clients+`]}`)
		clock = mustTime(step.updated).Add(30 * time.Second)
		p.once(true)
		if got := shown(); got != step.want {
			t.Errorf("%s: the pages show %q, want %q", step.name, got, step.want)
		}
	}
}
