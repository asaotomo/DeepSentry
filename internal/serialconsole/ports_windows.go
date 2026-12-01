package serialconsole

import (
	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

func listPorts() (discoveredPorts, error) {
	// Read serial-port mappings and USB identities without active USB probing.
	ports, err := serial.GetPortsList()
	if err != nil {
		return discoveredPorts{}, err
	}
	usb := make(map[string]bool)
	if detailed, err := enumerator.GetDetailedPortsList(); err == nil {
		for _, port := range detailed {
			if port.IsUSB {
				usb[normalizePort("windows", port.Name)] = true
			}
		}
	}
	return discoveredPorts{nodes: ports, usb: usb}, nil
}
