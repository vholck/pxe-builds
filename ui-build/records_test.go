package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures in testdata/records/ are also what build-info/test.sh gives
// the format checker, so the checker and this reader agree on the same files.

// record puts the fixture testdata/records/<fixture> into a deployment.
func (d *deployment) record(t *testing.T, fixture, rel string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "records", filepath.FromSlash(fixture)))
	if err != nil {
		t.Fatal(err)
	}
	d.write(t, rel, string(b))
}

func deployedPage(t *testing.T, a *App) string {
	t.Helper()
	w := do(t, a.handler(), "GET", "/deployed", lanClient, nil, nil)
	if w.Code != 200 {
		t.Fatalf("/deployed: %d", w.Code)
	}
	return w.Body.String()
}

func deployedImages(t *testing.T, a *App) map[string]ImageInfo {
	t.Helper()
	var env struct {
		Data struct {
			Images []ImageInfo `json:"images"`
		} `json:"data"`
	}
	w := do(t, a.handler(), "GET", "/api/v1/deployed", lanClient, nil, nil)
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("%v: %.300s", err, w.Body.String())
	}
	out := map[string]ImageInfo{}
	for _, im := range env.Data.Images {
		out[im.Image] = im
	}
	return out
}

// The records of several images, in two data directories, as tables.
func TestDeployedShowsRecords(t *testing.T) {
	d, a := fullDeployment(t)
	d.record(t, "rpi-uboot/build.json", "tftp/build-info/rpi-uboot/build.json")
	d.record(t, "rpi-uboot/settings.json", "tftp/build-info/rpi-uboot/settings.json")
	d.write(t, "tftp/build-info/rpi-uboot/published-files", "a\nb\nc\n")
	d.record(t, "rpi-uefi/settings.json", "tftp/build-info/rpi-uefi/settings.json")
	d.record(t, "smb/settings.json", "tftp/build-info/smb/settings.json")
	d.record(t, "nfs/build.json", "nfs/build-info/nfs/build.json")

	body := deployedPage(t, a)
	for _, want := range []string{
		// built by
		`<a href="https://github.com/example/pxe-builds">`,
		`href="https://github.com/example/pxe-builds/commit/1111111111111111111111111111111111111111"`,
		`<a href="https://github.com/example/pxe-builds/actions/runs/1">build run</a>`,
		// components
		`<a href="https://github.com/u-boot/u-boot">U-Boot</a>`, ">Pi 3, Pi 4<", ">Pi 5<", ">v2026.10<",
		`href="https://github.com/u-boot/u-boot/commit/2222222222222222222222222222222222222222"`,
		`<code title="87cc230066271910096e025cf07376dba6c361d8">87cc23006627</code>`,
		"<code>rpi5/0001-pi5-example.patch</code>", "<summary>3</summary>", "<code>RPI3_RUNTIME_UART=-1</code>",
		"12-03 08:02",
		// a source that is not on GitHub: the commit without a link
		`<a href="https://git.example.org/devicetree.git">Device trees</a>`,
		`<td data-label="Commit"><code title="44ab80381f4714c7e073a85fe9796f1cff8801c0">44ab80381f47</code></td>`,
		// settings: a changed value is marked, an equal one is not
		`<td data-label="Value" class="changed"><code>hdmi</code></td>`, `<td data-label="Value"><code>tfa</code></td>`,
		"1 Pi 4 boots UEFI", `<span class="sub">empty</span>`, "Settings at the last start",
		// a secret
		"<code>SMB_PASSWORD</code>", ">set <span", ">not set <span",
		// where each was read, the manifest, a build by hand, an image without records
		"/tftp/build-info/rpi-uboot/</code> · 3 files published", "/nfs/build-info/nfs/</code>",
		"repository <code>unknown</code>", "build run: by hand", ">NFS-Ganesha<", ">6.5-2<",
		"iPXE-mod-2611301721",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("deployed page lacks %q", want)
		}
	}
	for _, not := range []string{"devicetree.git/commit/", "&#34;format&#34;", "ZgotmplZ"} {
		if strings.Contains(body, not) {
			t.Errorf("deployed page has %q", not)
		}
	}

	ims := deployedImages(t, a)
	ub := ims["rpi-uboot"]
	if ub.Build == nil || len(ub.Build.Components) != 5 || ub.Run == nil || len(ub.Run.Settings) != 2 || ub.Published != 3 || len(ub.Files) != 0 {
		t.Errorf("rpi-uboot: %+v", ub)
	} else if c := ub.Build.Components[1]; c.Name != "U-Boot" || len(c.For) != 1 || len(c.Patches) != 3 || c.Built.IsZero() {
		t.Errorf("component: %+v", c)
	}
	if im := ims["nfs"]; im.Build == nil || im.Run != nil || !strings.HasSuffix(filepath.ToSlash(im.Where), "/nfs") {
		t.Errorf("nfs: %+v", im)
	}
	if im := ims["ipxe"]; im.Build != nil || im.Run != nil || len(im.Files) != 2 || len(im.Notes) != 0 {
		t.Errorf("ipxe (no records): %+v", im)
	}
	if im := ims["smb"]; im.Run == nil || len(im.Run.Settings) != 3 || !im.Run.Settings[1].IsSet() || im.Run.Settings[2].IsSet() {
		t.Errorf("smb: %+v", im)
	}
}

// A record this program cannot read is said so; one with an unknown format
// number is shown as written; fields it does not know are ignored.
func TestRecordsNotReadable(t *testing.T) {
	d, a := fullDeployment(t)
	d.write(t, "tftp/build-info/newer/build.json", `{"format": 2, "image": "newer", "parts": ["something new"]}`)
	d.write(t, "tftp/build-info/broken/build.json", `{"format": 1, "image": "broken", "components": [`)
	d.write(t, "tftp/build-info/wrongtype/settings.json", `{"format": 1, "image": "wrongtype", "started": "yesterday", "settings": []}`)
	d.write(t, "tftp/build-info/noformat/settings.json", `{"image": "noformat", "settings": []}`)
	d.write(t, "tftp/build-info/extra/build.json", `{"format": 1, "image": "extra", "later": {"a": 1},
		"built_by": {"repository": "unknown", "commit": "unknown", "run": "by hand", "host": "x"},
		"components": [{"name": "Thing", "version": "1", "patches": [], "options": [], "licence": "MIT"}]}`)
	d.write(t, "tftp/build-info/extra/.build.json.tmp", `{"format": 1, "half":`)

	ims := deployedImages(t, a)
	if im := ims["newer"]; im.Build != nil || len(im.Notes) != 1 || !strings.Contains(im.Notes[0], "format number") ||
		len(im.Files) != 1 || !strings.Contains(im.Files[0].Content, "something new") {
		t.Errorf("newer: %+v", im)
	}
	for _, n := range []string{"broken", "wrongtype", "noformat"} {
		if im := ims[n]; im.Build != nil || im.Run != nil || len(im.Notes) != 1 || !strings.Contains(im.Notes[0], "not a record this ui can read") || len(im.Files) != 0 {
			t.Errorf("%s: %+v", n, im)
		}
	}
	if im := ims["extra"]; im.Build == nil || len(im.Build.Components) != 1 || len(im.Notes) != 0 || len(im.Files) != 0 {
		t.Errorf("extra: %+v", im)
	}
	body := deployedPage(t, a)
	for _, want := range []string{"something new", "build.json has a format number this ui does not know", "settings.json is not a record this ui can read", ">Thing<"} {
		if !strings.Contains(body, want) {
			t.Errorf("deployed page lacks %q", want)
		}
	}
}

// A secret's value never reaches a page or the API, also when a writer put
// one into the file against the format.
func TestSecretValueNeverShown(t *testing.T) {
	d, a := fullDeployment(t)
	d.write(t, "tftp/build-info/leaky/settings.json", `{"format": 1, "image": "leaky", "started": "2026-12-03T20:00:00Z",
		"settings": [{"name": "PASSWORD", "secret": true, "value": "hunter2", "default": "hunter1"}]}`)
	d.write(t, "tftp/build-info/leaky/build.json", `{"format": 1, "image": "leaky",
		"built_by": {"repository": "unknown", "commit": "unknown", "run": "by hand"}, "components": [],
		"settings": [{"name": "TOKEN", "secret": true, "set": true, "value": "hunter3"}]}`)
	d.write(t, "tftp/build-info/leakynew/settings.json", `{"format": 2, "image": "leakynew",
		"settings": [{"name": "PASSWORD", "secret": true, "value": "hunter4"}]}`)
	d.write(t, "tftp/build-info/safenew/settings.json", `{"format": 2, "image": "safenew",
		"settings": [{"name": "PASSWORD", "secret": true, "set": true}]}`)

	body := deployedPage(t, a)
	api := do(t, a.handler(), "GET", "/api/v1/deployed", lanClient, nil, nil).Body.String()
	for _, s := range []string{"hunter1", "hunter2", "hunter3", "hunter4"} {
		if strings.Contains(body, s) || strings.Contains(api, s) {
			t.Errorf("%s is shown", s)
		}
	}
	for _, want := range []string{"<code>PASSWORD</code>", "<code>TOKEN</code>", "settings.json is not shown: it has a value beside a secret"} {
		if !strings.Contains(body, want) {
			t.Errorf("deployed page lacks %q", want)
		}
	}
	ims := deployedImages(t, a)
	if im := ims["leaky"]; im.Run == nil || im.Run.Settings[0].IsSet() || im.Build == nil || !im.Build.Settings[0].IsSet() {
		t.Errorf("leaky: %+v", im)
	}
	if im := ims["safenew"]; len(im.Files) != 1 {
		t.Errorf("safenew (unknown format, no secret value) is not shown as written: %+v", im)
	}
}

func TestCommitURL(t *testing.T) {
	for _, c := range []struct{ source, commit, want string }{
		{"https://github.com/u-boot/u-boot", "abc", "https://github.com/u-boot/u-boot/commit/abc"},
		{"https://github.com/u-boot/u-boot.git", "abc", "https://github.com/u-boot/u-boot/commit/abc"},
		{"https://github.com/u-boot/u-boot/", "abc", "https://github.com/u-boot/u-boot/commit/abc"},
		{"https://git.example.org/x.git", "abc", ""},
		{"https://github.com/u-boot/u-boot", "", ""},
		{"https://github.com/u-boot/u-boot", "unknown", ""},
		{"unknown", "abc", ""},
		{"javascript:alert(1)//https://github.com/", "abc", ""},
	} {
		if got := commitURL(c.source, c.commit); got != c.want {
			t.Errorf("commitURL(%q, %q) = %q, want %q", c.source, c.commit, got, c.want)
		}
	}
	if webURL("javascript:alert(1)") != "" || webURL("by hand") != "" || webURL("https://example.org/") == "" {
		t.Error("webURL")
	}
	if got := modelNames([]string{"rpi3", "rpi4", "x86", "rpi"}); got != "Pi 3, Pi 4, x86, rpi" {
		t.Errorf("modelNames: %q", got)
	}
}

// The ui writes its own two records into its data directory, and its
// Deployed page shows them like those of every other image. With
// UI_RECORDS_OUT set, the files are also copied there, for the format
// checker (build-info/check.sh) in the build workflow.
func TestOwnRecords(t *testing.T) {
	d, a := fullDeployment(t)
	if err := a.writeOwnRecords(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d.paths.Data, "build-info", "ui")
	var b BuildRecord
	var s SettingsRecord
	if st := readRecord(filepath.Join(dir, buildFile), &b); st != "ok" {
		t.Fatalf("build.json: %s", st)
	}
	if st := readRecord(filepath.Join(dir, settingsFile), &s); st != "ok" {
		t.Fatalf("settings.json: %s", st)
	}
	if b.Image != "ui" || b.BuiltBy.Run != "by hand" || len(b.Components) != 1 || !strings.HasPrefix(b.Components[0].Version, "go") ||
		b.Components[0].Patches == nil || b.Components[0].Options == nil {
		t.Errorf("build record: %+v", b)
	}
	if len(s.Settings) != len(settingNames) || s.Started.IsZero() || s.Started.Nanosecond() != 0 {
		t.Errorf("settings record: %+v", s)
	}
	for _, x := range s.Settings {
		if x.Value == nil || x.Default == nil {
			t.Errorf("%s: no value or default", x.Name)
			continue
		}
		if _, ok := settingDefaults[x.Name]; !ok {
			t.Errorf("%s: no default in settingDefaults", x.Name)
		}
		switch x.Name {
		case "UI_PORT": // not set in the test deployment: the default is the value
			if *x.Value != "8082" || x.Changed() {
				t.Errorf("%+v", x)
			}
		case "UI_INSTANCE_NAME":
			if *x.Value != "test-lab" || !x.Changed() {
				t.Errorf("%+v", x)
			}
		}
	}
	// the files as written must also be a patches/options list, not null
	raw, _ := os.ReadFile(filepath.Join(dir, buildFile))
	if !strings.Contains(string(raw), `"patches": []`) || !strings.Contains(string(raw), `"options": []`) {
		t.Errorf("build.json: %s", raw)
	}
	if im := deployedImages(t, a)["ui"]; im.Build == nil || im.Run == nil || len(im.Notes) != 0 {
		t.Errorf("the ui's own records on the Deployed page: %+v", im)
	}
	if out := os.Getenv("UI_RECORDS_OUT"); out != "" {
		for _, n := range []string{buildFile, settingsFile} {
			raw, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, n), raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Records are read from every data directory, and from the two places below
// the top of one where an image writes them: Matchbox's assets (the proxmox
// stage) and the answer directory of the proxmox answer service.
func TestRecordDirs(t *testing.T) {
	d, a := fullDeployment(t)
	for image, rel := range map[string]string{
		"at-matchbox": "matchbox", "proxmox-stage": "matchbox/assets", "at-iscsi": "iscsi", "smb": "smb",
		"at-proxmox": "proxmox", "proxmox-answer": "proxmox/answers", "dnsmasq": "log",
	} {
		d.write(t, rel+"/build-info/"+image+"/build.json", `{"format": 1, "image": "`+image+`",
			"built_by": {"repository": "unknown", "commit": "unknown", "run": "by hand"}, "components": []}`)
	}
	ims := deployedImages(t, a)
	for image, rel := range map[string]string{
		"at-matchbox": "/matchbox", "proxmox-stage": "/matchbox/assets", "at-iscsi": "/iscsi", "smb": "/smb",
		"at-proxmox": "/proxmox", "proxmox-answer": "/proxmox/answers", "dnsmasq": "/log",
	} {
		if im := ims[image]; im.Build == nil || !strings.HasSuffix(filepath.ToSlash(im.Where), rel) {
			t.Errorf("%s: %+v", image, im)
		}
	}
	// a path that is not set is skipped, not read as a relative one
	if got := (Paths{TFTP: "/tftp"}).recordDirs(); len(got) != 1 || got[0] != filepath.FromSlash("/tftp") {
		t.Errorf("recordDirs: %v", got)
	}
}
