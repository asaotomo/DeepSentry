package serialconsole

import (
	"bytes"
	"errors"

	"github.com/ebitengine/purego"
)

const cfStringEncodingUTF8 = 0x08000100

type macRegistry struct {
	match       func(string) uintptr
	services    func(uint32, uintptr, *uint32) int32
	next        func(uint32) uint32
	release     func(uint32) int32
	parent      func(uint32, string, *uint32) int32
	conforms    func(uint32, string) int32
	property    func(uint32, uintptr, uintptr, uint32) uintptr
	makeString  func(uintptr, string, uint32) uintptr
	stringValue func(uintptr, *byte, int, uint32) uint8
	typeID      func(uintptr) uintptr
	stringType  func() uintptr
	cfRelease   func(uintptr)
}

type macPortKind uint8

const (
	macUnknown macPortKind = iota
	macUSB
	macBluetooth
)

func listPorts() (discoveredPorts, error) {
	nodes, err := deviceNodes("/dev")
	if err != nil {
		return discoveredPorts{}, err
	}
	ports := discoveredPorts{nodes: nodes, usb: make(map[string]bool), bluetooth: make(map[string]bool)}
	// Device names still provide hints if registry access is unavailable.
	if metadata, err := readMacPortKinds(); err == nil {
		for name, kind := range metadata {
			switch kind {
			case macUSB:
				ports.usb[name] = true
			case macBluetooth:
				ports.bluetooth[name] = true
			}
		}
	}
	return ports, nil
}

// Scan BSD serial registry services and their parents, without opening a port.
// Resolve the system frameworks at runtime so release builds remain cgo-free.
func readMacPortKinds() (map[string]macPortKind, error) {
	kit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_NOW)
	if err != nil {
		return nil, err
	}
	defer purego.Dlclose(kit)
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW)
	if err != nil {
		return nil, err
	}
	defer purego.Dlclose(cf)
	var api macRegistry
	purego.RegisterLibFunc(&api.match, kit, "IOServiceMatching")
	purego.RegisterLibFunc(&api.services, kit, "IOServiceGetMatchingServices")
	purego.RegisterLibFunc(&api.next, kit, "IOIteratorNext")
	purego.RegisterLibFunc(&api.release, kit, "IOObjectRelease")
	purego.RegisterLibFunc(&api.parent, kit, "IORegistryEntryGetParentEntry")
	purego.RegisterLibFunc(&api.conforms, kit, "IOObjectConformsTo")
	purego.RegisterLibFunc(&api.property, kit, "IORegistryEntryCreateCFProperty")
	purego.RegisterLibFunc(&api.makeString, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&api.stringValue, cf, "CFStringGetCString")
	purego.RegisterLibFunc(&api.typeID, cf, "CFGetTypeID")
	purego.RegisterLibFunc(&api.stringType, cf, "CFStringGetTypeID")
	purego.RegisterLibFunc(&api.cfRelease, cf, "CFRelease")

	key := api.makeString(0, "IOCalloutDevice", cfStringEncodingUTF8)
	if key == 0 {
		return nil, errors.New("无法读取 macOS 串口属性")
	}
	defer api.cfRelease(key)
	match := api.match("IOSerialBSDClient")
	var iterator uint32
	if match == 0 || api.services(0, match, &iterator) != 0 {
		return nil, errors.New("无法枚举 macOS 串口服务")
	}
	result := make(map[string]macPortKind)
	if iterator == 0 {
		return result, nil
	}
	defer api.release(iterator)
	for service := api.next(iterator); service != 0; service = api.next(iterator) {
		if path := api.calloutName(service, key); path != "" {
			result[path] = max(result[path], api.portKind(service))
		}
		api.release(service)
	}
	return result, nil
}

func (api macRegistry) calloutName(service uint32, key uintptr) string {
	property := api.property(service, key, 0, 0)
	if property == 0 {
		return ""
	}
	defer api.cfRelease(property)
	var path [1024]byte
	if api.typeID(property) != api.stringType() || api.stringValue(property, &path[0], len(path), cfStringEncodingUTF8) == 0 {
		return ""
	}
	if end := bytes.IndexByte(path[:], 0); end > 0 {
		return normalizePort("darwin", string(path[:end]))
	}
	return ""
}

func (api macRegistry) portKind(service uint32) macPortKind {
	current := service
	defer func() {
		if current != service {
			api.release(current)
		}
	}()
	for range 128 {
		if api.conforms(current, "IOBluetoothDevice") != 0 || api.conforms(current, "IOBluetoothSerialClient") != 0 {
			return macBluetooth
		}
		if api.conforms(current, "IOUSBHostDevice") != 0 || api.conforms(current, "IOUSBDevice") != 0 {
			return macUSB
		}
		var parent uint32
		if api.parent(current, "IOService", &parent) != 0 || parent == 0 {
			break
		}
		if current != service {
			api.release(current)
		}
		current = parent
	}
	return macUnknown
}
