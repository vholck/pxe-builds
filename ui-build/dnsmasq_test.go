package main

import (
	"testing"
	"time"
)

func TestDockerToFileConverter(t *testing.T) {
	in := "2026-12-03T22:49:17.725117723Z dnsmasq-tftp: sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71"
	got, ok := dockerToFile(in)
	want := "Dec  3 22:49:17 dnsmasq-tftp[1]: sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71"
	if !ok || got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	y := &yearState{Ref: mustTime("2026-12-04T00:00:00Z")}
	l, ok := parseDnsmasqLine(got, y)
	if !ok || l.Facility != "tftp" || !l.T.Equal(mustTime("2026-12-03T22:49:17Z")) {
		t.Fatalf("parsed %+v %v", l, ok)
	}
}

func TestParseDnsmasqLines(t *testing.T) {
	y := &yearState{Ref: mustTime("2026-12-04T01:00:00Z")}
	dhcp, ok := parseDnsmasqLine("Dec  4 00:04:05 dnsmasq-dhcp[1]: 1034946332 vendor class: PXEClient:Arch:00011:UNDI:003010", y)
	if !ok || dhcp.Facility != "dhcp" || dhcp.Msg != "1034946332 vendor class: PXEClient:Arch:00011:UNDI:003010" {
		t.Fatalf("dhcp line: %+v", dhcp)
	}
	if !dhcp.T.Equal(mustTime("2026-12-04T00:04:05Z")) {
		t.Fatalf("time %v", dhcp.T)
	}
	// no [pid], a host name before the program: both accepted
	if l, ok := parseDnsmasqLine("Dec  4 00:04:06 host dnsmasq-tftp: sent /var/lib/tftpboot/x to 192.0.2.5", y); !ok || l.Facility != "tftp" {
		t.Fatalf("variant: %+v %v", l, ok)
	}
	for _, bad := range []string{"", "garbage", "Dec  4 00:04:05 sshd[2]: hello", "Xyz  4 00:04:05 dnsmasq-dhcp[1]: 1 x"} {
		if _, ok := parseDnsmasqLine(bad, y); ok {
			t.Errorf("accepted %q", bad)
		}
	}

	cases := []struct {
		msg            string
		path, ip, kind string
	}{
		{"sent /var/lib/tftpboot/ipxe/boot.ipxe to 192.0.2.71", "ipxe/boot.ipxe", "192.0.2.71", "sent"},
		{"file /var/lib/tftpboot/ipxe/hosts/02-00-00-00-00-01.ipxe not found for 192.0.2.71", "ipxe/hosts/02-00-00-00-00-01.ipxe", "192.0.2.71", "not found"},
		{"failed sending /var/lib/tftpboot/1234abcd/RPI_EFI.fd to 192.0.2.72", "1234abcd/RPI_EFI.fd", "192.0.2.72", "failed"},
	}
	for _, c := range cases {
		e, ok := parseTFTP(time.Time{}, c.msg)
		if !ok || e.Path != c.path || e.IP != c.ip || e.Result != c.kind {
			t.Errorf("%q: %+v %v", c.msg, e, ok)
		}
	}
	for _, skip := range []string{"error 0 Early terminate received from 192.0.2.71", "error 8 User aborted the transfer received from 192.0.2.71"} {
		if _, ok := parseTFTP(time.Time{}, skip); ok {
			t.Errorf("took %q as a request", skip)
		}
	}
}

func TestYearInference(t *testing.T) {
	// the log runs over New Year; the file was last written on 1 January
	y := &yearState{Ref: mustTime("2027-01-01T00:00:10Z")}
	a, _ := parseDnsmasqLine("Dec 31 23:59:58 dnsmasq-dhcp[1]: 1 available DHCP subnet: 192.0.2.1/255.255.255.0", y)
	b, _ := parseDnsmasqLine("Jan  1 00:00:02 dnsmasq-dhcp[1]: 2 available DHCP subnet: 192.0.2.1/255.255.255.0", y)
	if !a.T.Equal(mustTime("2026-12-31T23:59:58Z")) || !b.T.Equal(mustTime("2027-01-01T00:00:02Z")) {
		t.Fatalf("got %v and %v", a.T, b.T)
	}
	// resumed from a saved state in December, a January line is next year
	y2 := &yearState{Last: mustTime("2026-12-31T23:00:00Z")}
	c, _ := parseDnsmasqLine("Jan  2 08:00:00 dnsmasq-dhcp[1]: 3 x", y2)
	if c.T.Year() != 2027 {
		t.Fatalf("got %v", c.T)
	}
	// a first line in the reference's own year
	y3 := &yearState{Ref: mustTime("2026-06-01T00:00:00Z")}
	d, _ := parseDnsmasqLine("May 31 10:00:00 dnsmasq-dhcp[1]: 4 x", y3)
	if d.T.Year() != 2026 {
		t.Fatalf("got %v", d.T)
	}
}

func TestDHCPAssembler(t *testing.T) {
	a := newDHCPAssembler()
	t0 := mustTime("2026-12-03T22:25:10Z")
	var evs []DHCPEvent
	feed := func(msg string) { evs = append(evs, a.line(t0, msg, 1)...) }
	// U-Boot's request, then iPXE's two requests reusing one xid
	feed("26611244 available DHCP subnet: 192.0.2.1/255.255.255.0")
	feed("26611244 vendor class: PXEClient")
	feed("26611244 PXE(eth0) dc:a6:32:00:00:01 proxy")
	feed("26611244 tags: pi, eth0")
	feed("1034946332 available DHCP subnet: 192.0.2.1/255.255.255.0")
	feed("1034946332 vendor class: PXEClient:Arch:00011:UNDI:003010")
	feed("1034946332 user class: iPXE-mod")
	feed("1034946332 PXE(eth0) dc:a6:32:00:00:01 proxy")
	feed("1034946332 tags: custom, pi, eth0")
	feed("1034946332 available DHCP subnet: 192.0.2.1/255.255.255.0")
	feed("1034946332 vendor class: PXEClient:Arch:00011:UNDI:003010")
	feed("1034946332 user class: iPXE-mod")
	feed("1034946332 PXE(eth0) dc:a6:32:00:00:01 proxy")
	feed("1034946332 tags: custom, pi, eth0")
	feed("1034946332 bootfile name: tftp://192.0.2.10/ipxe/netbootxyz.ipxe")
	// a PC firmware's request to port 4011
	feed("2541881635 vendor class: PXEClient:Arch:00000:UNDI:002001")
	feed("2541881635 PXE(eth0) 192.0.2.50 52:54:00:00:00:10 ipxe/ipxe.kpxe")
	// a phone: no PXE line, no event
	feed("887504649 available DHCP subnet: 192.0.2.1/255.255.255.0")
	feed("887504649 vendor class: android-dhcp-17")
	evs = append(evs, a.flush(t0, -1)...)
	if len(evs) != 4 {
		t.Fatalf("got %d events: %+v", len(evs), evs)
	}
	byKind := map[string]int{}
	for _, e := range evs {
		k := classifyDHCP(&e, "iPXE-mod")
		switch {
		case k.firmware == FwUBoot:
			byKind["uboot"]++
		case k.ipxe && e.Bootfile != "":
			byKind["ipxe+file"]++
		case k.ipxe:
			byKind["ipxe"]++
		case e.Port4011:
			if e.IP != "192.0.2.50" || e.MAC != "52:54:00:00:00:10" || e.Arch != 0 || k.platform != PfX86BIOS {
				t.Errorf("port 4011 event %+v", e)
			}
			byKind["4011"]++
		}
	}
	if byKind["uboot"] != 1 || byKind["ipxe"] != 1 || byKind["ipxe+file"] != 1 || byKind["4011"] != 1 {
		t.Fatalf("kinds %v", byKind)
	}
}
