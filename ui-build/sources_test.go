package main

import (
	"os"
	"path/filepath"
	"testing"
)

func (d *deployment) remove(t *testing.T, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(d.root, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

// The user class comes from build-info/ipxe/build.json; the older file
// product-name is read only when the record is missing or lacks the value.
func TestProductName(t *testing.T) {
	d := newDeployment(t) // writes the older file, "iPXE-mod"
	tftp := d.paths.TFTP
	if got := productName(tftp); got != "iPXE-mod" {
		t.Errorf("only the older file: %q, want iPXE-mod", got)
	}

	d.record(t, "ipxe/build.json", "tftp/build-info/ipxe/build.json")
	if got := productName(tftp); got != "iPXE-rec" {
		t.Errorf("build.json and the older file: %q, want iPXE-rec from build.json", got)
	}

	// a record without the setting, and one that is not JSON
	d.write(t, "tftp/build-info/ipxe/build.json",
		`{"format":1,"image":"ipxe","built_by":{"repository":"r","commit":"c","run":"by hand"},"components":[]}`)
	if got := productName(tftp); got != "iPXE-mod" {
		t.Errorf("build.json without IPXE_PRODUCT_NAME: %q, want iPXE-mod from the older file", got)
	}
	d.write(t, "tftp/build-info/ipxe/build.json", "{ half")
	if got := productName(tftp); got != "iPXE-mod" {
		t.Errorf("build.json not JSON: %q, want iPXE-mod from the older file", got)
	}

	d.record(t, "ipxe/build.json", "tftp/build-info/ipxe/build.json")
	d.remove(t, "tftp/build-info/ipxe/product-name")
	if got := productName(tftp); got != "iPXE-rec" {
		t.Errorf("only build.json: %q, want iPXE-rec", got)
	}

	d.remove(t, "tftp/build-info/ipxe/build.json")
	if got := productName(tftp); got != "" {
		t.Errorf("neither: %q, want empty", got)
	}
}

// The build time of a <serial>/ made by the rpi-uefi stage comes from
// build-info/rpi-uefi/build.json; the folder's own <model>-uefi.txt only when
// the record is missing or has no time for the model.
func TestSerialDirBuilt(t *testing.T) {
	const ser4, ser5 = "1234abcd", "5678ef01" // invented
	d := newDeployment(t)
	tftp := d.paths.TFTP
	for ser, model := range map[string]string{ser4: "rpi4", ser5: "rpi5"} {
		d.write(t, "tftp/"+ser+"/.rpi-uefi-stage", model+"\n")
		d.write(t, "tftp/"+ser+"/RPI_EFI.fd", "")
	}
	d.write(t, "tftp/"+ser4+"/rpi4-uefi.txt", "model=rpi4\nbuilt=2026-12-01T00:00:00Z\n")
	built := func() map[string]string {
		out := map[string]string{}
		for _, s := range serialDirs(tftp) {
			out[s.Serial] = s.Built
		}
		return out
	}

	if got := built(); got[ser4] != "2026-12-01T00:00:00Z" || got[ser5] != "" {
		t.Errorf("no record: %v, want the Pi 4 from rpi4-uefi.txt and nothing for the Pi 5", got)
	}

	d.record(t, "rpi-uefi/build.json", "tftp/build-info/rpi-uefi/build.json")
	if got := built(); got[ser4] != "2026-12-04T10:00:00Z" || got[ser5] != "2026-12-04T10:25:30Z" {
		t.Errorf("with the record: %v, want the latest time of each model's components", got)
	}

	// a record that has no time for the Pi 4
	d.write(t, "tftp/build-info/rpi-uefi/build.json",
		`{"format":1,"image":"rpi-uefi","built_by":{"repository":"r","commit":"c","run":"by hand"},"components":[`+
			`{"name":"EDK2 platforms","for":["rpi5"],"commit":"7777777777777777777777777777777777777777","built":"2026-12-04T10:20:00Z","patches":[],"options":[]}]}`)
	if got := built(); got[ser4] != "2026-12-01T00:00:00Z" || got[ser5] != "2026-12-04T10:20:00Z" {
		t.Errorf("record without the Pi 4: %v", got)
	}
}
