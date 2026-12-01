package serialconsole

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var linuxStableDirs = [...]string{"by-id", "by-path"}

func isLinuxStablePort(name string) bool {
	for _, dir := range linuxStableDirs {
		if leaf, ok := strings.CutPrefix(name, "/dev/serial/"+dir+"/"); ok && validPortLeaf(leaf) {
			return true
		}
	}
	return false
}

func resolveLinuxAlias(devRoot, alias string) (string, error) {
	resolved, err := filepath.EvalSymlinks(alias)
	if err != nil {
		return "", err
	}
	if filepath.Dir(resolved) != devRoot || !linuxPort.MatchString(filepath.Base(resolved)) {
		return "", errors.New("稳定串口路径须指向 /dev 中的本地串口设备")
	}
	return resolved, nil
}

func linuxStableAliases(devRoot string, nodes []string) map[string]string {
	known := make(map[string]bool, len(nodes))
	for _, name := range nodes {
		known[name] = true
	}
	aliases := make(map[string]string)
	for _, dir := range linuxStableDirs {
		root := filepath.Join(devRoot, "serial", dir)
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 || !validPortLeaf(entry.Name()) {
				continue
			}
			link := filepath.Join(root, entry.Name())
			device, err := resolveLinuxAlias(devRoot, link)
			if err == nil && known[device] && aliases[device] == "" {
				aliases[device] = link
			}
		}
	}
	return aliases
}

func linuxUSBDevice(sysRoot, tty string) bool {
	device, err := filepath.EvalSymlinks(filepath.Join(sysRoot, "class", "tty", tty, "device"))
	if err != nil {
		return false
	}
	for dir := device; strings.HasPrefix(dir, sysRoot+string(filepath.Separator)); dir = filepath.Dir(dir) {
		link, _ := os.Readlink(filepath.Join(dir, "subsystem"))
		switch filepath.Base(link) {
		case "usb", "usb-serial":
			return true
		}
	}
	return false
}
