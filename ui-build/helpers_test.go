package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// All MAC addresses, serials and addresses in the tests are invented
// (52:54:00 is QEMU's prefix; the Pi prefixes are the ones dnsmasq.conf tags,
// with made-up device parts; 192.0.2.0/24 is a documentation network).

// dockerToFile converts a line of `docker logs -t` output of the dnsmasq
// container,
//
//	2026-12-03T22:49:17.725117723Z dnsmasq-tftp: sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71
//
// into the format dnsmasq writes with --log-facility=<file>:
//
//	Dec  3 22:49:17 dnsmasq-tftp[1]: sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71
func dockerToFile(line string) (string, bool) {
	ts, rest, ok := strings.Cut(line, " ")
	if !ok || len(ts) < 19 {
		return "", false
	}
	t, err := time.Parse("2006-01-02T15:04:05", ts[:19])
	if err != nil {
		return "", false
	}
	prog, msg, ok := strings.Cut(rest, ": ")
	if !ok {
		return "", false
	}
	return t.Format("Jan _2 15:04:05") + " " + prog + "[1]: " + msg, true
}

// deployment is a temporary tree with the paths the container mounts.
type deployment struct {
	root  string
	paths Paths
}

func newDeployment(t *testing.T) *deployment {
	t.Helper()
	root := t.TempDir()
	d := &deployment{root: root, paths: Paths{
		TFTP: filepath.Join(root, "tftp"), Matchbox: filepath.Join(root, "matchbox"),
		NFS: filepath.Join(root, "nfs"), ISCSI: filepath.Join(root, "iscsi"),
		SMB: filepath.Join(root, "smb"), Proxmox: filepath.Join(root, "proxmox"),
		Log: filepath.Join(root, "log"), Data: filepath.Join(root, "data"), Proc: filepath.Join(root, "proc"),
	}}
	for _, p := range []string{d.paths.TFTP, d.paths.Matchbox, d.paths.Log, filepath.Join(d.paths.Proc, "net")} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d.write(t, "proc/net/arp", "IP address       HW type     Flags       HW address            Mask     Device\n")
	d.write(t, "proc/net/dev", "Inter-|   Receive\n face |bytes\n    lo: 0 0\n  eth0: 0 0\n")
	d.write(t, "tftp/build-info/ipxe/product-name", "iPXE-mod\n")
	d.write(t, "tftp/build-info/ipxe/version.extra", "iPXE-mod-2611301721\n")
	d.write(t, "tftp/build-info/ipxe/published-files", "ipxe/boot.ipxe\nipxe/hosts/README.txt\n")
	d.write(t, "tftp/ipxe/boot.ipxe", "#!ipxe\n")
	d.write(t, "tftp/ipxe/hosts/README.txt", "Per-device iPXE scripts.\n")
	return d
}

func (d *deployment) write(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.Join(d.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fixLogTime(t, rel, p)
}

// fixLogTime gives log files a fixed modification time, the reference for
// the year of their lines, so the tests do not depend on the clock.
func fixLogTime(t *testing.T, rel, p string) {
	if strings.HasPrefix(rel, "log/") {
		mt := mustTime("2026-12-04T00:00:00Z")
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
}

func (d *deployment) appendTo(t *testing.T, rel, content string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(d.root, filepath.FromSlash(rel)), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	f.Close()
	fixLogTime(t, rel, f.Name())
}

func (d *deployment) config() Config {
	cfg, err := loadConfig(func(k string) string {
		return map[string]string{"UI_ENABLED": "1", "UI_INSTANCE_NAME": "test-lab", "UI_INSTANCE_COLOUR": "#aa3311",
			"LAN_SUBNET": "192.0.2.0/24", "UI_PEERS": "home=http://192.0.2.200:8081"}[k]
	})
	if err != nil {
		panic(err)
	}
	cfg.Paths = d.paths
	cfg.PUID, cfg.PGID = -1, -1
	return cfg
}

// app opens the ui on the deployment, with a fixed clock.
func (d *deployment) app(t *testing.T, now time.Time) *App {
	t.Helper()
	a, err := newApp(d.config())
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	return a
}

// fileLog builds dnsmasq file-format lines; "@" in a line is replaced by the
// TFTP root as dnsmasq logs it.
func fileLog(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(strings.ReplaceAll(l, "@", "/var/lib/tftpboot/"))
		b.WriteByte('\n')
	}
	return b.String()
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
