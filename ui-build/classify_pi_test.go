package main

import "testing"

// Every MA-L block the IEEE registry has for Raspberry Pi is a Pi's address
// (the list is also in ipxe-build/dnsmasq.conf); other addresses are not.
func TestIsPiMAC(t *testing.T) {
	for _, mac := range []string{
		"b8:27:eb:00:00:01", "dc:a6:32:00:00:01", "e4:5f:01:00:00:01", "28:cd:c1:00:00:01",
		"d8:3a:dd:00:00:01", "2c:cf:67:00:00:01", "88:a2:9e:00:00:01", "98:fe:54:00:00:01",
	} {
		if !isPiMAC(mac) {
			t.Errorf("isPiMAC(%s) = false, want true", mac)
		}
	}
	for _, mac := range []string{"02:00:00:00:00:01", "52:54:00:00:00:01", "88:a2:9f:00:00:01"} {
		if isPiMAC(mac) {
			t.Errorf("isPiMAC(%s) = true, want false", mac)
		}
	}
}
