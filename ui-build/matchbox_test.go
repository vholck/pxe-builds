package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMatchboxGroupSelection(t *testing.T) {
	d := newDeployment(t)
	d.write(t, "matchbox/groups/default.json", `{"id": "default", "profile": "menu"}`)
	d.write(t, "matchbox/groups/arm.json", `{"id": "arm", "profile": "arm-live", "selector": {"arch": "arm64"}}`)
	d.write(t, "matchbox/groups/one.json", `{"id": "one", "profile": "one-nfs", "selector": {"mac": "52-54-00-00-00-10", "arch": "x86_64"}}`)
	// same number of selectors: the greater "key=value" string comes first
	d.write(t, "matchbox/groups/tie-a.json", `{"id": "tie-a", "profile": "a", "selector": {"domain": "lab", "arch": "arm64"}}`)
	d.write(t, "matchbox/groups/tie-b.json", `{"id": "tie-b", "profile": "b", "selector": {"serial": "10000000abcdef01", "arch": "arm64"}}`)
	d.write(t, "matchbox/groups/broken.json", `{"id": "broken", "selector": {"mac": "not-a-mac"}}`)
	d.write(t, "matchbox/groups/nojson.json", `{`)
	d.write(t, "matchbox/profiles/one-nfs.json", `{"id": "one-nfs", "boot": {"kernel": "k"}}`)
	d.write(t, "matchbox/profiles/arm-live.json", `{"id": "arm-live", "boot": {"kernel": "k"}}`)
	d.write(t, "matchbox/profiles/noid.json", `{"boot": {"kernel": "k"}}`)
	mb := loadMatchbox(d.paths.Matchbox)
	if len(mb.Groups) != 5 || len(mb.Errors) != 2 {
		t.Fatalf("groups %d, errors %v", len(mb.Groups), mb.Errors)
	}
	cases := []struct {
		labels map[string]string
		want   string
	}{
		{map[string]string{"mac": "52:54:00:00:00:10", "arch": "x86_64"}, "one"},
		{map[string]string{"mac": "52:54:00:00:00:10", "arch": "i386"}, "default"},
		{map[string]string{"mac": "dc:a6:32:00:00:01", "arch": "arm64"}, "arm"},
		{map[string]string{"arch": "arm64", "domain": "lab", "serial": "10000000abcdef01"}, "tie-b"},
		{map[string]string{"arch": "arm64", "domain": "lab"}, "tie-a"},
		// values are compared exactly: the serial in upper case does not match
		{map[string]string{"arch": "arm64", "serial": "10000000ABCDEF01"}, "arm"},
		{map[string]string{}, "default"},
	}
	for _, c := range cases {
		g := mb.selectGroup(normLabels(c.labels))
		if g == nil || g.ID != c.want {
			t.Errorf("%v: got %v, want %s", c.labels, g, c.want)
		}
	}
	if mb.profile("one-nfs") == nil || mb.profile("noid") != nil || mb.profile("missing") != nil {
		t.Errorf("profile lookup")
	}
	// a matching group whose profile is missing: Matchbox stops there
	a := d.app(t, mustTime("2026-12-03T21:00:00Z"))
	m := &Machine{MAC: "dc:a6:32:00:00:09", Labels: map[string]string{"mac": "dc:a6:32:00:00:09", "arch": "arm64", "domain": "lab"}}
	a.cfg.Matchbox = "on"
	dec := a.decide(m, &mb, "")
	if dec.Kind != "default" || !strings.Contains(dec.Steps[1].Text, "profile a is missing") {
		t.Errorf("missing profile: %+v", dec)
	}
}

func TestMatchboxLogParser(t *testing.T) {
	p := &matchboxParser{}
	var evs []MatchboxEvent
	for _, l := range []string{
		`time="2026-12-03T22:39:27Z" level=info msg="Starting matchbox HTTP server on 0.0.0.0:8080"`,
		`time="2026-12-03T22:39:30Z" level=info msg="HTTP GET /ipxe?mac=02-00-00-00-00-01&uuid=u&serial=s1&hostname=&domain=lan&arch=arm64"`,
		`time="2026-12-03T22:39:30Z" level=info msg="No matching profile" labels="map[arch:arm64 mac:02:00:00:00:00:01]"`,
		`time="2026-12-03T22:40:00Z" level=info msg="HTTP GET /ipxe?mac=02-00-00-00-00-02&arch=x86_64"`,
		`time="2026-12-03T22:40:01Z" level=info msg="HTTP GET /assets/x/vmlinuz"`,
		`time="2026-12-03T22:41:00Z" level=info msg="HTTP GET /ipxe?mac=02-00-00-00-00-03&ui_preview=1"`,
		`time="2026-12-03T22:42:00Z" level=info msg="HTTP GET /ipxe?mac=02-00-00-00-00-04"`,
	} {
		evs = append(evs, p.line(l)...)
	}
	if got := p.flush(mustTime("2026-12-03T22:42:01Z"), 3*time.Second); got != nil {
		t.Fatalf("flushed too early: %v", got)
	}
	evs = append(evs, p.flush(mustTime("2026-12-03T22:42:10Z"), 3*time.Second)...)
	if len(evs) != 4 {
		t.Fatalf("events %+v", evs)
	}
	if evs[0].MAC != "02:00:00:00:00:01" || evs[0].Matched || evs[0].Labels["serial"] != "s1" {
		t.Errorf("miss %+v", evs[0])
	}
	if evs[1].MAC != "02:00:00:00:00:02" || !evs[1].Matched {
		t.Errorf("match %+v", evs[1])
	}
	if evs[2].Path != "/assets/x/vmlinuz" || evs[2].MAC != "" {
		t.Errorf("asset %+v", evs[2])
	}
	if evs[3].MAC != "02:00:00:00:00:04" || !evs[3].Matched {
		t.Errorf("pending at the end %+v", evs[3])
	}
}

func TestMatchboxPreview(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		if r.URL.Query().Get("mac") != "dc-a6-32-00-00-01" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("#!ipxe\nkernel k\nboot\n"))
	}))
	defer srv.Close()
	p := fetchPreview(srv.URL, map[string]string{"mac": "dc:a6:32:00:00:01", "arch": "arm64"})
	if p.Status != 200 || !strings.Contains(p.Body, "kernel k") || !strings.Contains(gotQuery, "ui_preview=1") {
		t.Fatalf("preview %+v (query %s)", p, gotQuery)
	}
	p = fetchPreview(srv.URL, map[string]string{"mac": "dc:a6:32:00:00:02"})
	if p.Status != 404 {
		t.Fatalf("miss %+v", p)
	}
	p = fetchPreview("http://127.0.0.1:1", map[string]string{"mac": "dc:a6:32:00:00:02"})
	if p.Error == "" {
		t.Fatalf("no error for a closed port")
	}
}

func TestFindUses(t *testing.T) {
	u := findUses("kernel nfs://${next-server}/ro/debian-arm64/boot/vmlinuz root=/dev/nfs nfsroot=192.0.2.10:/rw/web-${mac:hexhyp},vers=4.2 iscsi_target_name=iqn.2026-11.pxe.stack:raspios-${mac:hexhyp}", "02:00:00:00:00:01")
	if strings.Join(u.NFSRoots, " ") != "rw/web-02-00-00-00-00-01 ro/debian-arm64" || strings.Join(u.Disks, " ") != "raspios-02-00-00-00-00-01" {
		t.Fatalf("%+v", u)
	}
}
