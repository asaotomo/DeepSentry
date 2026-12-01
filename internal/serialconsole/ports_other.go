//go:build !windows && !linux && !darwin

package serialconsole

func listPorts() (discoveredPorts, error) {
	nodes, err := deviceNodes("/dev")
	return discoveredPorts{nodes: nodes}, err
}
