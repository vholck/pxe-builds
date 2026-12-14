package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Everything here only reads: os.Open, os.ReadFile, os.ReadDir, os.Stat.

const maxSmallFile = 256 << 10

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxSmallFile))
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// dirState says whether a source directory is mounted and has anything in it.
func dirState(path string) string {
	ents, err := os.ReadDir(path)
	switch {
	case err != nil:
		return "missing"
	case len(ents) == 0:
		return "empty"
	}
	return "present"
}

type arpEntry struct{ IP, MAC string }

// readARP reads the neighbour table (complete entries only).
func readARP(proc string) []arpEntry {
	f, err := os.Open(filepath.Join(proc, "net", "arp"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []arpEntry
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		// IP address, HW type, Flags, HW address, Mask, Device
		if len(f) < 4 || f[2] == "0x0" {
			continue
		}
		mac := normMAC(f[3])
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		out = append(out, arpEntry{IP: f[0], MAC: mac})
	}
	return out
}

// netAlive: the container has a network interface other than lo.
func netAlive(proc string) bool {
	b, err := readSmall(filepath.Join(proc, "net", "dev"))
	if err != nil {
		return true // cannot tell: do not exit
	}
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		if i < 2 {
			continue
		}
		name, _, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok && name != "lo" {
			return true
		}
	}
	return false
}

// Status files of the nfs and iscsi images (their READMEs, "Status file").

type NFSStatus struct {
	Updated time.Time `json:"updated"`
	Clean   []struct {
		Name         string   `json:"name"`
		Versioned    bool     `json:"versioned"`
		Current      *string  `json:"current"`
		Versions     []string `json:"versions"`
		MountedBelow []string `json:"mounted_below"`
	} `json:"clean"`
	Machine []struct {
		Name         string  `json:"name"`
		LayeredOn    *string `json:"layered_on"`
		ChangesBytes *int64  `json:"changes_bytes"`
	} `json:"machine"`
	Clients []struct {
		IP       string    `json:"ip"`
		NFSv3    bool      `json:"nfsv3"`
		NFSv4    bool      `json:"nfsv4"`
		LastSeen time.Time `json:"last_seen"`
	} `json:"clients"`
}

type ISCSIStatus struct {
	Updated time.Time `json:"updated"`
	Bases   []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		Used int64  `json:"used"`
	} `json:"bases"`
	Disks []struct {
		Name      string  `json:"name"`
		Size      int64   `json:"size"`
		Used      int64   `json:"used"`
		Target    *string `json:"target"`
		Connected []struct {
			Initiator string `json:"initiator"`
			IP        string `json:"ip"`
		} `json:"connected"`
	} `json:"disks"`
}

// readStatus reads <dir>/status.json into v. state: "ok", "missing" (no
// file: service off or not mounted), "invalid".
func readStatus(dir string, v any) string {
	b, err := readSmall(filepath.Join(dir, "status.json"))
	if err != nil {
		return "missing"
	}
	if json.Unmarshal(b, v) != nil {
		return "invalid"
	}
	return "ok"
}

// macHyphen: 02-00-00-00-00-01, the form of ipxe/hosts/ file names.
func macHyphen(mac string) string { return strings.ReplaceAll(mac, ":", "-") }

// hostScript returns the content of ipxe/hosts/<mac>.ipxe.
func hostScript(tftp, mac string) (string, bool) {
	b, err := readSmall(filepath.Join(tftp, "ipxe", "hosts", macHyphen(mac)+".ipxe"))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// productName: the user class this deployment's iPXE sends: the build
// setting IPXE_PRODUCT_NAME in build-info/ipxe/build.json, which fills the
// user class of the embedded script. An image from before the records has no
// build.json: then the older file build-info/ipxe/product-name.
func productName(tftp string) string {
	dir := filepath.Join(tftp, "build-info", "ipxe")
	var rec BuildRecord
	if readRecord(filepath.Join(dir, buildFile), &rec) == "ok" {
		for _, s := range rec.Settings {
			if s.Name == "IPXE_PRODUCT_NAME" && !s.Secret && s.Value != nil {
				if v := strings.TrimSpace(*s.Value); v != "" {
					return v
				}
			}
		}
	}
	b, err := readSmall(filepath.Join(dir, "product-name"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// uefiBuilt: when the rpi-uefi image built the firmware of a model (rpi5):
// the latest "built" of the components build-info/rpi-uefi/build.json lists
// for it. "" when the record is missing or has no time for the model.
func uefiBuilt(rec *BuildRecord, model string) string {
	if rec == nil {
		return ""
	}
	var last time.Time
	for _, c := range rec.Components {
		if slices.Contains(c.For, model) && c.Built.After(last) {
			last = c.Built
		}
	}
	if last.IsZero() {
		return ""
	}
	return last.UTC().Format(time.RFC3339)
}

// SerialDir is a <serial>/ directory in the TFTP root: firmware for one Pi.
type SerialDir struct {
	Serial   string `json:"serial"`
	Made     string `json:"made_by"` // "rpi-uefi stage" or "by hand"
	Firmware string `json:"firmware,omitempty"`
	Model    string `json:"model,omitempty"`
	Built    string `json:"built,omitempty"`
}

var serial8RE = regexp.MustCompile(`^[0-9a-f]{8}$`)

func serialDirs(tftp string) []SerialDir {
	ents, err := os.ReadDir(tftp)
	if err != nil {
		return nil
	}
	// The rpi-uefi stage copies each <serial>/ from the image whose build.json
	// it publishes beside them.
	var uefi *BuildRecord
	var rec BuildRecord
	if readRecord(filepath.Join(tftp, "build-info", "rpi-uefi", buildFile), &rec) == "ok" {
		uefi = &rec
	}
	var out []SerialDir
	for _, e := range ents {
		if !e.IsDir() || !serial8RE.MatchString(e.Name()) {
			continue
		}
		d := filepath.Join(tftp, e.Name())
		s := SerialDir{Serial: e.Name(), Made: "by hand"}
		if b, err := readSmall(filepath.Join(d, ".rpi-uefi-stage")); err == nil {
			s.Made = "rpi-uefi stage"
			s.Firmware = FwUEFI
			model := strings.TrimSpace(string(b))
			s.Model = strings.TrimPrefix(model, "rpi")
			// the build time: from the record, else from the build's own
			// <model>-uefi.txt (an image from before the records)
			s.Built = uefiBuilt(uefi, model)
			if info, err := readSmall(filepath.Join(d, model+"-uefi.txt")); s.Built == "" && err == nil {
				for _, l := range strings.Split(string(info), "\n") {
					if v, ok := strings.CutPrefix(l, "built="); ok {
						s.Built = strings.TrimSpace(v)
					}
				}
			}
		} else {
			switch {
			case exists(filepath.Join(d, "RPI_EFI.fd")):
				s.Firmware = FwUEFI
			default:
				if m, _ := filepath.Glob(filepath.Join(d, "u-boot*.bin")); len(m) > 0 {
					s.Firmware = FwUBoot
					s.Model = piModelOf(filepath.Base(m[0]))
				} else if m, _ := filepath.Glob(filepath.Join(d, "rpi", "u-boot*.bin")); len(m) > 0 {
					s.Firmware = FwUBoot
					s.Model = piModelOf(filepath.Base(m[0]))
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// logFileInfo describes a copied log.
type LogFile struct {
	Name     string    `json:"name"`
	Present  bool      `json:"present"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified,omitzero"`
}

func logFile(dir, name string) LogFile {
	l := LogFile{Name: name}
	if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
		l.Present, l.Size, l.Modified = true, fi.Size(), fi.ModTime().UTC()
	}
	return l
}
