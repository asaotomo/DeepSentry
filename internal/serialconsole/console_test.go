package serialconsole

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"go.bug.st/serial"
)

func TestSelectPrefersUSBAndRejectsAmbiguity(t *testing.T) {
	ports := candidates("darwin", discoveredPorts{nodes: []string{"/dev/cu.Bluetooth-Incoming-Port", "/dev/cu.debug-console", "/dev/cu.modem", "/dev/cu.usbserial-1", "/dev/tty.usbserial-1"}})
	if len(ports) != 2 {
		t.Fatalf("ports = %v", ports)
	}
	if got, err := Select(ports); err != nil || got != "/dev/cu.usbserial-1" {
		t.Fatalf("port = %q, err = %v", got, err)
	}
	ports = candidates("linux", discoveredPorts{nodes: []string{"/dev/ttyACM1", "/dev/ttyUSB2", "/dev/tty1", "/dev/null"}})
	if got, err := Select(ports); len(ports) != 2 || err == nil || got != "" {
		t.Fatalf("ports = %v, port = %q, err = %v", ports, got, err)
	}
	ports = candidates("windows", discoveredPorts{nodes: []string{"COM1", "com3", "COM3", "LPT1"}, usb: map[string]bool{"COM3": true}})
	if len(ports) != 2 || ports[0].Name != "COM3" || !ports[0].Preferred {
		t.Fatalf("ports = %v", ports)
	}
}

func TestCandidatePrefersVerifiedUSBOverNameHintsAndBluetooth(t *testing.T) {
	ports := candidates("darwin", discoveredPorts{
		nodes: []string{"/dev/cu.BluetoothUsb", "/dev/cu.usbvirtual", "/dev/cu.SwitchConsole"},
		usb:   map[string]bool{"/dev/cu.SwitchConsole": true}, bluetooth: map[string]bool{"/dev/cu.BluetoothUsb": true},
	})
	if got, err := Select(ports); got != "/dev/cu.SwitchConsole" || err != nil || !ports[0].USBConfirmed {
		t.Fatalf("selected = %q, candidates = %+v, err = %v", got, ports, err)
	}
	for _, candidate := range ports {
		if candidate.Bluetooth {
			if got, err := Select([]Candidate{candidate}); got != "" || err == nil || candidate.Preferred {
				t.Fatalf("Bluetooth device accepted automatically: %+v, err = %v", candidate, err)
			}
			return
		}
	}
	t.Fatal("missing Bluetooth console label")
}

func TestCandidateOffersStableLinuxNameOnce(t *testing.T) {
	const tty = "/dev/ttyUSB0"
	const alias = "/dev/serial/by-id/usb-switch-console"
	ports := candidates("linux", discoveredPorts{nodes: []string{tty}, links: map[string]string{tty: alias}, usb: map[string]bool{tty: true}})
	if got, err := Select(ports); len(ports) != 1 || ports[0].Device != tty || got != alias || err != nil {
		t.Fatalf("ports = %+v, select = %q, err = %v", ports, got, err)
	}
	if got := normalizePort("linux", alias); got != alias || normalizePort("linux", "/dev/serial/by-id/../ttyUSB0") != "" {
		t.Fatalf("stable path validation returned %q", got)
	}
}

type probeFixture struct {
	baud    int
	timeout time.Duration
	data    map[int]string
	read    bool
}

func (p *probeFixture) SetMode(m *serial.Mode) error         { p.baud = m.BaudRate; return nil }
func (p *probeFixture) SetReadTimeout(d time.Duration) error { p.timeout = d; return nil }
func (p *probeFixture) ResetInputBuffer() error              { p.read = false; return nil }
func (p *probeFixture) Read(data []byte) (int, error) {
	if !p.read && p.data[p.baud] != "" {
		p.read = true
		return copy(data, p.data[p.baud]), nil
	}
	time.Sleep(p.timeout)
	return 0, nil
}

func TestProbeMatchesReadableRate(t *testing.T) {
	const prompt = "\x1b[32mRouter>\x1b[0m"
	p := &probeFixture{data: map[int]string{9600: "\x00\xff", 115200: prompt}}
	if rate, sample, err := Probe(context.Background(), p, time.Millisecond); rate != 115200 || err != nil || p.baud != rate || string(sample) != prompt {
		t.Fatalf("rate = %d, current = %d, sample = %q, err = %v", rate, p.baud, sample, err)
	}
}

func TestProbeUsesCleanLinesAmidBrokenFrames(t *testing.T) {
	const clean = "设备已就绪>\r\n"
	p := &probeFixture{data: map[int]string{
		9600:   "\xff\x00damaged>\r\n",
		115200: "\xff\x00damaged>\r\n" + "\x1b[32m" + clean + "\x1b[0m" + "incomplete \xe4",
	}}
	rate, sample, err := Probe(context.Background(), p, time.Millisecond)
	if err != nil || rate != 115200 || string(sample) != clean {
		t.Fatalf("rate = %d, sample = %q, err = %v", rate, sample, err)
	}
	// Text in a terminal escape is not a readable device line.
	if sample := consoleProbeSample([]byte("\x00\x1b]0;Fake log line\r\nFakeRouter>\x07")); len(sample) != 0 {
		t.Fatalf("accepted terminal control payload as baud evidence: %q", sample)
	}
}

func TestProbeRequiresVisibleUnambiguousOutput(t *testing.T) {
	p := &probeFixture{data: map[int]string{9600: "Switch>\r\n", 115200: "Switch>\r\n"}}
	if _, sample, err := Probe(context.Background(), p, time.Millisecond); len(sample) != 0 || err == nil || !strings.Contains(err.Error(), "多个") {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := Probe(context.Background(), &probeFixture{}, time.Millisecond); err == nil {
		t.Fatal("silent device was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Probe(ctx, p, time.Millisecond); err != context.Canceled {
		t.Fatalf("err = %v", err)
	}
}

func TestDisplayFiltersSplitEscapes(t *testing.T) {
	var output bytes.Buffer
	d := NewDisplay(&output)
	for _, chunk := range []string{"路", "由器\x1b]52;c;", "AAAA\a\x1b[", "2J#\r", "\nline\n"} {
		if n, err := d.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("write = %d, %v", n, err)
		}
	}
	if output.String() != "路由器#\r\nline\r\n" {
		t.Fatalf("output = %q", output.String())
	}
}
