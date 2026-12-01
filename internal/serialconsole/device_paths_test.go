//go:build !windows

package serialconsole

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxAliasesStayWithinKnownSerialDevices(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	byID := filepath.Join(root, "serial", "by-id")
	byPath := filepath.Join(root, "serial", "by-path")
	for _, path := range []string{byID, byPath} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	usb, acm := filepath.Join(root, "ttyUSB0"), filepath.Join(root, "ttyACM1")
	for _, path := range []string{usb, acm, filepath.Join(root, "null")} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for path, target := range map[string]string{
		filepath.Join(byID, "usb-z"): "../../ttyUSB0", filepath.Join(byID, "usb-a"): "../../ttyUSB0",
		filepath.Join(byID, "invalid"): "../../null", filepath.Join(byID, "gone"): "../../ttyUSB9",
		filepath.Join(byPath, "duplicate"): "../../ttyUSB0", filepath.Join(byPath, "physical"): "../../ttyACM1",
	} {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	result := linuxStableAliases(root, []string{usb, acm})
	if len(result) != 2 || result[usb] != filepath.Join(byID, "usb-a") || result[acm] != filepath.Join(byPath, "physical") {
		t.Fatalf("aliases = %v", result)
	}
	if _, err := resolveLinuxAlias(root, filepath.Join(byID, "invalid")); err == nil {
		t.Fatal("non-serial device accepted via alias")
	}
}

func TestLinuxUSBMetadataUsesKernelAncestry(t *testing.T) {
	sys, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	class := filepath.Join(sys, "class", "tty", "ttyUSB7")
	usb := filepath.Join(sys, "devices", "usb1")
	serial := filepath.Join(usb, "bridge", "port")
	for _, path := range []string{class, serial} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(serial, filepath.Join(class, "device")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../bus/usb", filepath.Join(usb, "subsystem")); err != nil {
		t.Fatal(err)
	}
	if !linuxUSBDevice(sys, "ttyUSB7") || linuxUSBDevice(sys, "ttyUSB8") {
		t.Fatal("kernel USB ancestry was not used")
	}
}
