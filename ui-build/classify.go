package main

import (
	"regexp"
	"strings"
)

// Stages of a boot, in the order a boot passes them. "Got to" is the highest
// stage a boot reached.
const (
	StNone     = 0
	StDHCP     = 1 // ProxyDHCP answer
	StFirmware = 2 // Pi: firmware files (start*.elf, config.txt, U-Boot, RPI_EFI.fd)
	StIPXE     = 3 // iPXE loaded (its binary sent, or a DHCP request from it)
	StBoot     = 4 // ipxe/boot.ipxe fetched
	StDecision = 5 // host script ran, or Matchbox asked
	StChain    = 6 // a further script: the default chain target, an OS menu
	StKernel   = 7 // kernel, initrd or OS files fetched (TFTP, or Matchbox assets)
	StRoot     = 8 // NFS client seen, iSCSI disk connected (status files)
)

var stageNames = map[int]string{
	StNone:     "nothing yet",
	StDHCP:     "ProxyDHCP answer",
	StFirmware: "firmware files",
	StIPXE:     "iPXE loaded",
	StBoot:     "boot script",
	StDecision: "host script or Matchbox",
	StChain:    "chained script",
	StKernel:   "kernel, initrd or OS files fetched",
	StRoot:     "root in use",
}

// Platforms and firmwares.
const (
	PfX86BIOS = "x86 BIOS"
	PfX86UEFI = "x86-64 UEFI"
	PfARM64   = "arm64 UEFI"
	PfPi      = "Raspberry Pi"

	FwUBoot = "U-Boot"
	FwUEFI  = "UEFI"
)

// Raspberry Pi MAC prefixes, as in ipxe-build's dnsmasq.conf (which says
// where the list comes from).
var piOUIs = []string{"b8:27:eb:", "dc:a6:32:", "e4:5f:01:", "28:cd:c1:", "d8:3a:dd:", "2c:cf:67:", "88:a2:9e:", "98:fe:54:"}

func isPiMAC(mac string) bool {
	for _, p := range piOUIs {
		if strings.HasPrefix(mac, p) {
			return true
		}
	}
	return false
}

func archPlatform(arch int) string {
	switch arch {
	case 0:
		return PfX86BIOS
	case 6:
		return "x86 UEFI (32-bit)"
	case 7, 9:
		return PfX86UEFI
	case 10:
		return "arm32 UEFI"
	case 11:
		return PfARM64
	case -1:
		return ""
	}
	return "PXE arch " + itoa(arch)
}

// dhcpKind tells what sent a DHCP request.
type dhcpKind struct {
	ipxe     bool   // this stack's iPXE (user class, tag "custom")
	rom      bool   // Pi boot ROM
	firmware string // FwUBoot or FwUEFI when a Pi's second stage asked
	platform string
	desc     string
}

func classifyDHCP(e *DHCPEvent, productName string) dhcpKind {
	var k dhcpKind
	pi := e.hasTag("pi") || isPiMAC(e.MAC)
	k.ipxe = e.hasTag("custom") || (productName != "" && e.User == productName)
	switch {
	case pi:
		k.platform = PfPi
		switch {
		case k.ipxe:
			k.desc = "DHCP from iPXE"
		case e.Arch == 0:
			k.rom = true
			k.desc = "DHCP from the Pi boot ROM"
		case e.Arch == 11:
			k.firmware = FwUEFI
			k.desc = "DHCP from the Pi UEFI firmware"
		case e.Vendor == "PXEClient":
			k.firmware = FwUBoot
			k.desc = "DHCP from U-Boot"
		default:
			k.desc = "DHCP (" + e.Vendor + ")"
		}
	default:
		k.platform = archPlatform(e.Arch)
		if k.ipxe {
			k.desc = "DHCP from iPXE"
		} else {
			k.desc = "DHCP from the PXE firmware"
		}
	}
	if k.ipxe && e.Bootfile != "" {
		k.desc += ", told to chain " + e.Bootfile
	} else if e.Bootfile != "" {
		k.desc += ", boot file " + e.Bootfile
	}
	if e.Port4011 {
		k.desc += " (port 4011)"
	}
	if k.desc == "" {
		k.desc = "DHCP"
	}
	return k
}

var (
	serialDirRE = regexp.MustCompile(`^([0-9a-f]{8})/`)
	hostsRE     = regexp.MustCompile(`^ipxe/hosts/([0-9a-f]{2}(?:-[0-9a-f]{2}){5})\.ipxe$`)
	ignitionRE  = regexp.MustCompile(`^coreos/ignition/([0-9a-f]{2}(?:-[0-9a-f]{2}){5})\.ign$`)
	kernelRE    = regexp.MustCompile(`(?i)(vmlinuz|vmlinux|bzimage|kernel[^/]*\.img$|/image$|initrd|initramfs|\.cpio(\.[a-z0-9]+)?$|wimboot|\.wim$|\.sdi$|/bcd$|/bootmgr$|\.squashfs$|\.iso$)`)
	piFileRE    = regexp.MustCompile(`^(bootcode\.bin|bootsig\.bin|autoboot\.txt|start[a-z0-9_]*\.elf|fixup[a-z0-9_]*\.dat|config\.txt|cmdline\.txt|tryboot\.txt|bootcfg\.txt|dt-blob\.bin|pieeprom\.[a-z]+|recover[a-z0-9]*\.(elf|img)|recovery[0-9]*\.(elf|img)|RPI_EFI\.fd|kernel[0-9a-z_]*\.img|overlays/.*|rpi/(u-boot-rpi|bl31-rpi|bcm27|overlays/).*|bcm27[0-9a-z-]+\.dtb|u-boot[^/]*\.bin|bl31[^/]*\.bin|armstub[^/]*\.bin)$`)
)

// tftpInfo describes what a TFTP request says about a boot.
type tftpInfo struct {
	stage    int
	desc     string
	marker   string // ipxe/log/<marker>
	decided  string // "host script" when a host script was sent, "Matchbox" when matchbox.ipxe was
	firmware string // Pi firmware this file belongs to
	piModel  string // "3", "4", "5"
	platform string
	serial   string // <serial>/ in the path
	hostsMAC string // MAC in ipxe/hosts/<mac>.ipxe or coreos/ignition/<mac>.ign
}

func piModelOf(p string) string {
	l := strings.ToLower(p)
	switch {
	case strings.Contains(l, "rpi5") || strings.Contains(l, "bcm2712") || strings.Contains(l, "pi5"):
		return "5"
	case strings.Contains(l, "rpi4") || strings.Contains(l, "bcm2711") || strings.Contains(l, "pi4") ||
		strings.HasSuffix(l, "start4.elf") || strings.HasSuffix(l, "fixup4.dat"):
		return "4"
	case strings.Contains(l, "rpi3") || strings.Contains(l, "bcm2710") || strings.Contains(l, "bcm2837") ||
		strings.HasSuffix(l, "bootcode.bin") || strings.HasSuffix(l, "/start.elf") || l == "start.elf":
		return "3"
	}
	return ""
}

func classifyTFTP(e *TFTPEvent) tftpInfo {
	var in tftpInfo
	p := e.Path
	ok := e.Result == "sent"
	what := p
	switch e.Result {
	case "not found":
		what += " (not found)"
	case "failed":
		what += " (transfer stopped)"
	}
	in.desc = "TFTP " + what
	if m := serialDirRE.FindStringSubmatch(p); m != nil {
		in.serial = m[1]
		in.platform = PfPi
		rest := p[len(m[0]):]
		in.piModel = piModelOf(rest)
		if ok || e.Result == "failed" {
			in.stage = StFirmware
		}
		switch {
		case strings.HasSuffix(rest, "RPI_EFI.fd"):
			in.firmware = FwUEFI
		case strings.Contains(rest, "u-boot"):
			in.firmware = FwUBoot
		}
		return in
	}
	switch {
	case strings.HasPrefix(p, "ipxe/log/"):
		in.marker = strings.TrimPrefix(p, "ipxe/log/")
		in.desc = "marker " + in.marker
	case hostsRE.MatchString(p):
		in.hostsMAC = strings.ReplaceAll(hostsRE.FindStringSubmatch(p)[1], "-", ":")
		if ok {
			in.stage, in.decided = StDecision, "host script"
			in.desc = "host script " + p + " ran"
		} else {
			in.desc = "no host script (" + p + ")"
		}
	case ignitionRE.MatchString(p):
		in.hostsMAC = strings.ReplaceAll(ignitionRE.FindStringSubmatch(p)[1], "-", ":")
		if ok {
			in.stage = StKernel
		}
	case p == "ipxe/boot.ipxe":
		if ok {
			in.stage = StBoot
		}
	case p == "ipxe/matchbox.ipxe":
		if ok {
			in.stage, in.decided = StDecision, "Matchbox"
			in.desc = "Matchbox asked (ipxe/matchbox.ipxe)"
		}
	case strings.HasPrefix(p, "ipxe/") && (strings.HasSuffix(p, ".efi") || strings.HasSuffix(p, ".kpxe") || strings.HasSuffix(p, ".pxe") || strings.HasSuffix(p, ".lkrn")):
		if ok {
			in.stage = StIPXE
			in.desc = "iPXE binary " + p
		}
		switch strings.TrimPrefix(p, "ipxe/") {
		case "ipxe.kpxe", "undionly.kpxe", "ipxe.pxe":
			in.platform = PfX86BIOS
		case "snponly-x86_64.efi", "ipxe-x86_64.efi":
			in.platform = PfX86UEFI
		case "snponly-arm64-rpi.efi":
			in.platform, in.firmware = PfPi, FwUBoot
		case "snponly-arm64.efi":
			in.platform = PfARM64
		}
	case p == "ipxe/menu.ipxe":
		if ok {
			in.stage = StChain
			in.desc = "boot menu asked for (ipxe/menu.ipxe)"
		}
	case strings.HasPrefix(p, "ipxe/") && strings.HasSuffix(p, ".ipxe"):
		if ok {
			in.stage = StChain
			in.desc = "script " + p
		}
	case strings.HasPrefix(p, "rpi/upstream/"):
		// device tree an OS boot loads by FdtFile, after iPXE
		if ok {
			in.stage = StKernel
		}
		in.platform = PfPi
	case piFileRE.MatchString(p):
		in.platform = PfPi
		in.piModel = piModelOf(p)
		if ok || e.Result == "failed" {
			in.stage = StFirmware
		}
		switch {
		case strings.HasSuffix(p, "RPI_EFI.fd"):
			in.firmware = FwUEFI
		case strings.Contains(p, "u-boot"):
			in.firmware = FwUBoot
		}
	case kernelRE.MatchString(p):
		if ok {
			in.stage = StKernel
		}
	case strings.HasPrefix(p, "build-info/"):
		// read by a person or a tool, not by a boot
	default:
		if ok {
			in.stage = StKernel
		}
	}
	return in
}

// markerText explains the ipxe/log/ markers of the boot scripts of the
// ipxe-build and coreos images.
func markerText(m string) string {
	switch {
	case m == "chain-ended-leaving-ipxe":
		return "chain target ended without booting (menu: local disk); left iPXE"
	case m == "chain-target-is-this-ipxe":
		return "the DHCP server named this iPXE's own binary as the chain target; left iPXE instead of loading it again"
	case m == "matchbox-answer-not-a-script":
		return "port 8080 answered with something that is not an iPXE script (not Matchbox?); not run, went on"
	case m == "menu-answer-not-a-script":
		return "the boot menu port answered with something that is not an iPXE script (not the ui?); not run, went on to the default"
	case strings.HasPrefix(m, "chain-failed-attempt-"):
		return "chain of the default failed (" + strings.ReplaceAll(strings.TrimPrefix(m, "chain-failed-"), "-", " ") + ")"
	case strings.HasPrefix(m, "netbootxyz-signature-check-failed"):
		return "netboot.xyz signature check failed (" + strings.TrimPrefix(m, "netbootxyz-signature-check-failed-") + ")"
	case m == "local-disk-leaving-ipxe":
		return "sent to the local disk by its host script or Matchbox profile (ipxe/local.ipxe); left iPXE"
	case m == "menu-local-leaving-ipxe":
		return "boot menu: local disk picked; left iPXE"
	case strings.HasPrefix(m, "menu-chose-"):
		return "boot menu: " + strings.TrimPrefix(m, "menu-chose-") + " picked"
	case strings.HasPrefix(m, "menu-entry-failed-error-"):
		return "boot menu: the picked system did not start (iPXE error " + strings.TrimPrefix(m, "menu-entry-failed-error-") + ")"
	case strings.HasPrefix(m, "fcos-failed-"):
		return "Fedora CoreOS boot failed (" + strings.TrimPrefix(m, "fcos-failed-") + ")"
	case strings.HasPrefix(m, "fcos-no-extra-initrd-"):
		return "Fedora CoreOS: no extra initrd for " + strings.TrimPrefix(m, "fcos-no-extra-initrd-")
	case strings.HasPrefix(m, "fcos-no-tree-"):
		return "Fedora CoreOS: no device tree " + strings.TrimPrefix(m, "fcos-no-tree-")
	}
	return m
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
