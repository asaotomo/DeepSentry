package serialconsole

import "path/filepath"

func listPorts() (discoveredPorts, error) {
	nodes, err := deviceNodes("/dev")
	if err != nil {
		return discoveredPorts{}, err
	}
	usb := make(map[string]bool)
	for _, name := range nodes {
		if tty := filepath.Base(name); linuxPort.MatchString(tty) && linuxUSBDevice("/sys", tty) {
			usb[name] = true
		}
	}
	return discoveredPorts{nodes: nodes, usb: usb, links: linuxStableAliases("/dev", nodes)}, nil
}
