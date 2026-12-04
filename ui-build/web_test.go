package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func do(t *testing.T, h http.Handler, method, target, remote string, body io.Reader, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, body)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const lanClient = "192.0.2.33:40000"

func TestRoutesCarryInstanceName(t *testing.T) {
	_, a := fullDeployment(t)
	h := a.handler()
	pages := []string{"/", "/machines/" + macPi4, "/machines/" + macBIOS, "/roots", "/disks", "/deployed"}
	for _, p := range pages {
		w := do(t, h, "GET", p, lanClient, nil, nil)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "<title>test-lab ·") || !strings.Contains(body, `href="http://192.0.2.200:8081"`) {
			t.Errorf("%s: %d\n%.300s", p, w.Code, body)
		}
	}
	apis := []string{"/api/v1/instance", "/api/v1/machines", "/api/v1/machines/" + macPi5 + "?preview=0", "/api/v1/roots", "/api/v1/disks", "/api/v1/deployed", "/healthz"}
	for _, p := range apis {
		w := do(t, h, "GET", p, lanClient, nil, nil)
		var env struct {
			Instance string          `json:"instance"`
			Data     json.RawMessage `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &env) != nil || env.Instance != "test-lab" || len(env.Data) < 2 {
			t.Errorf("%s: %d %.200s", p, w.Code, w.Body.String())
		}
	}
	// the machines page shows what the API returns
	w := do(t, h, "GET", "/", lanClient, nil, nil)
	for _, want := range []string{macBIOS, macUEFI, macPi4, macPi5, "Raspberry Pi 4, U-Boot", "Raspberry Pi 5, UEFI", "x86 BIOS", "x86-64 UEFI", "group debian-nfs-pi4", "host script"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("machines page lacks %q", want)
		}
	}
	if w := do(t, h, "GET", "/machines/52:54:00:00:00:99", lanClient, nil, nil); w.Code != 404 {
		t.Errorf("unknown machine: %d", w.Code)
	}
	if w := do(t, h, "GET", "/api/v1/machines/nonsense", lanClient, nil, nil); w.Code != 400 {
		t.Errorf("bad MAC: %d", w.Code)
	}
}

func TestEmptySourcesSaySo(t *testing.T) {
	d := newDeployment(t)
	a := d.app(t, mustTime("2026-12-03T21:00:00Z"))
	newPoller(a).once(true)
	h := a.handler()
	for p, want := range map[string]string{
		"/":         "No dnsmasq log",
		"/roots":    "the nfs service is off",
		"/disks":    "the iscsi service is off",
		"/deployed": "no status file",
	} {
		w := do(t, h, "GET", p, lanClient, nil, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d, missing %q", p, w.Code, want)
		}
	}
}

func TestClientsFilter(t *testing.T) {
	_, a := fullDeployment(t)
	h := a.handler()
	for remote, want := range map[string]int{
		"192.0.2.33:1":         200,
		"198.51.100.7:1":       403,
		"127.0.0.1:5":          200,
		"[::1]:5":              200,
		"[2001:db8::1]:5":      403,
		"[::ffff:192.0.2.9]:5": 200,
	} {
		if w := do(t, h, "GET", "/healthz", remote, nil, nil); w.Code != want {
			t.Errorf("%s: %d, want %d", remote, w.Code, want)
		}
	}
	if w := do(t, h, "POST", "/machines/"+macPi4+"/name", "198.51.100.7:1", strings.NewReader("name=x"),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}); w.Code != 403 {
		t.Errorf("write from outside: %d", w.Code)
	}
}

func TestNameWrite(t *testing.T) {
	d, a := fullDeployment(t)
	h := a.handler()
	form := url.Values{"name": {"bench-pi4"}, "note": {"on the shelf"}}.Encode()
	ct := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	w := do(t, h, "POST", "/machines/"+macPi4+"/name", lanClient, strings.NewReader(form), ct)
	if w.Code != 303 || w.Header().Get("Location") != "/machines/"+macPi4+"?saved=1" {
		t.Fatalf("post: %d %v", w.Code, w.Header())
	}
	b, err := os.ReadFile(filepath.Join(d.paths.Data, machinesFileName))
	if err != nil {
		t.Fatal(err)
	}
	var saved machinesSaved
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if m := saved.Machines[macPi4]; m == nil || m.Name != "bench-pi4" || m.Note != "on the shelf" {
		t.Fatalf("saved %+v", saved.Machines[macPi4])
	}
	// no temporary file left, nothing else in the data directory
	ents, _ := os.ReadDir(d.paths.Data)
	for _, e := range ents {
		if e.Name() != machinesFileName && e.Name() != historyFileName {
			t.Errorf("unexpected file %s in the data directory", e.Name())
		}
	}
	// a new process reads the name back
	b2 := d.app(t, mustTime("2026-12-03T22:00:00Z"))
	if m := b2.eng.Machines[macPi4]; m == nil || m.Name != "bench-pi4" {
		t.Fatalf("name not loaded: %+v", m)
	}
	if !strings.Contains(do(t, b2.handler(), "GET", "/", lanClient, nil, nil).Body.String(), "bench-pi4") {
		t.Errorf("name not on the machines page")
	}
	// refused: another site's form, too long a name, a bad MAC, GET
	if w := do(t, h, "POST", "/machines/"+macPi4+"/name", lanClient, strings.NewReader(form),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "http://evil.example"}); w.Code != 403 {
		t.Errorf("cross-site post: %d", w.Code)
	}
	long := url.Values{"name": {strings.Repeat("x", 65)}}.Encode()
	if w := do(t, h, "POST", "/machines/"+macPi4+"/name", lanClient, strings.NewReader(long), ct); w.Code != 400 {
		t.Errorf("long name: %d", w.Code)
	}
	if w := do(t, h, "POST", "/machines/zz/name", lanClient, strings.NewReader(form), ct); w.Code != 400 {
		t.Errorf("bad MAC: %d", w.Code)
	}
	if w := do(t, h, "GET", "/machines/"+macPi4+"/name", lanClient, nil, nil); w.Code == 200 || w.Code == 303 {
		t.Errorf("GET on the write route: %d", w.Code)
	}
	// the same origin is fine
	if w := do(t, h, "POST", "/machines/"+macPi4+"/name", lanClient, strings.NewReader(form),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "http://example.com"}); w.Code != 303 {
		t.Errorf("same-origin post: %d", w.Code)
	}
}

func TestConfig(t *testing.T) {
	env := map[string]string{"UI_ENABLED": "1", "UI_CLIENTS": "192.0.2.0/24, 198.51.100.7", "UI_PEERS": "home=http://192.0.2.5:8081,lab=https://lab.example",
		"UI_INSTANCE_COLOUR": "red;background:url(x)", "UI_PORT": "9000", "MATCHBOX_ENABLED": "1"}
	c, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9000 || len(c.Clients) != 2 || len(c.Peers) != 2 || c.Peers[1].Name != "lab" || c.Matchbox != "on" {
		t.Errorf("%+v", c)
	}
	if c.Colour != "#3a6ea5" {
		t.Errorf("unsafe colour accepted: %q", c.Colour)
	}
	if _, err := loadConfig(func(k string) string { return map[string]string{"UI_ENABLED": "1"}[k] }); err == nil {
		t.Errorf("no LAN_SUBNET and no UI_CLIENTS accepted")
	}
	for _, bad := range []map[string]string{{"LAN_SUBNET": "192.0.2.0/24", "UI_PORT": "x"}, {"UI_CLIENTS": "host.example"}, {"LAN_SUBNET": "192.0.2.0/24", "UI_PEERS": "nourl"}} {
		if _, err := loadConfig(func(k string) string { return bad[k] }); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	c2, _ := loadConfig(func(k string) string { return map[string]string{"LAN_SUBNET": "192.0.2.0/24"}[k] })
	if c2.Port != 8082 || c2.Matchbox != "auto" || !clientAllowed(c2.Clients, "192.0.2.200:1") || clientAllowed(c2.Clients, "192.0.3.1:1") {
		t.Errorf("defaults %+v", c2)
	}
}

// UI_HIDE_MACS: a hidden machine is on no page and in no API answer, and its
// requests do not turn up under "unknown addresses" or another machine.
func TestHideMACs(t *testing.T) {
	_, a := fullDeployment(t)
	h := a.handler()
	unknownBefore := len(a.machinesView().Unknown)
	bootsBefore := map[string]int{}
	for _, r := range a.machinesView().Machines {
		bootsBefore[r.MAC] = r.BootCount
	}
	hide, err := parseHideMACs(strings.ToUpper(strings.ReplaceAll(macBIOS, ":", "-")) + ", " + macPi4)
	if err != nil || len(hide) != 2 {
		t.Fatalf("%v %v", hide, err)
	}
	a.cfg.HideMACs = hide
	// the Deployed page names them only as the value of the setting
	if body := do(t, h, "GET", "/deployed", lanClient, nil, nil).Body.String(); strings.Contains(body, "/machines/"+macBIOS) || strings.Contains(body, "/machines/"+macPi4) {
		t.Errorf("/deployed links a hidden machine")
	}
	for _, p := range []string{"/", "/roots", "/disks", "/api/v1/machines", "/api/v1/roots", "/api/v1/disks"} {
		body := do(t, h, "GET", p, lanClient, nil, nil).Body.String()
		if strings.Contains(body, macBIOS) || strings.Contains(body, macPi4) {
			t.Errorf("%s shows a hidden machine", p)
		}
	}
	for _, p := range []string{"/machines/" + macBIOS, "/api/v1/machines/" + macPi4 + "?preview=0"} {
		if w := do(t, h, "GET", p, lanClient, nil, nil); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	v := a.machinesView()
	if len(v.Machines) != len(bootsBefore)-2 || len(v.Unknown) != unknownBefore {
		t.Errorf("%d machines of %d, %d unknown of %d", len(v.Machines), len(bootsBefore), len(v.Unknown), unknownBefore)
	}
	for _, r := range v.Machines {
		if r.BootCount != bootsBefore[r.MAC] {
			t.Errorf("%s: %d boots, %d before", r.MAC, r.BootCount, bootsBefore[r.MAC])
		}
	}
	if body := do(t, h, "GET", "/api/v1/instance", lanClient, nil, nil).Body.String(); !strings.Contains(body, macBIOS) || !strings.Contains(body, "hidden_macs") {
		t.Errorf("instance does not list the setting: %s", body)
	}
	if _, err := parseHideMACs("02:00:00:00:00:01 nonsense"); err == nil {
		t.Errorf("bad MAC accepted")
	}
	if c, err := loadConfig(func(k string) string {
		return map[string]string{"LAN_SUBNET": "192.0.2.0/24", "UI_HIDE_MACS": "02:00:00:00:00:01"}[k]
	}); err != nil || !c.HideMACs["02:00:00:00:00:01"] {
		t.Errorf("%v %v", c.HideMACs, err)
	}
}

// The roots page names the versions kept beside the current one.
func TestRootsPageNamesOtherVersions(t *testing.T) {
	_, a := fullDeployment(t)
	body := do(t, a.handler(), "GET", "/roots", lanClient, nil, nil).Body.String()
	if !strings.Contains(body, "<code>debian-arm64@20261201-1111111</code>") || strings.Count(body, "debian-arm64@20261202-0000000") != 1 {
		t.Errorf("roots page:\n%s", body)
	}
}

// The Deployed page shows the ui's own variables, as set and as in effect.
func TestDeployedShowsOwnSettings(t *testing.T) {
	_, a := fullDeployment(t)
	a.cfg.HideMACs = map[string]bool{"02:00:00:00:00:01": true}
	body := do(t, a.handler(), "GET", "/deployed", lanClient, nil, nil).Body.String()
	for _, want := range []string{"<code>UI_INSTANCE_NAME</code>", "<code>test-lab</code>", "<code>UI_PORT</code>", ">8082<", "02:00:00:00:00:01", "home=http://192.0.2.200:8081", "not set"} {
		if !strings.Contains(body, want) {
			t.Errorf("deployed page lacks %q", want)
		}
	}
	var env struct {
		Data struct {
			Settings []SettingRow `json:"ui_settings"`
		} `json:"data"`
	}
	w := do(t, a.handler(), "GET", "/api/v1/deployed", lanClient, nil, nil)
	if json.Unmarshal(w.Body.Bytes(), &env) != nil || len(env.Data.Settings) != len(settingNames) {
		t.Fatalf("%d settings: %.300s", len(env.Data.Settings), w.Body.String())
	}
	for _, s := range env.Data.Settings {
		switch s.Name {
		case "UI_PORT":
			if s.Set || s.Effect != "8082" {
				t.Errorf("%+v", s)
			}
		case "LAN_SUBNET":
			if !s.Set || s.Value != "192.0.2.0/24" || s.Effect != "192.0.2.0/24" {
				t.Errorf("%+v", s)
			}
		}
	}
}
