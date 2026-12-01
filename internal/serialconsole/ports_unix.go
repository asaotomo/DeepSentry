//go:build !windows

package serialconsole

import (
	"os"
	"path/filepath"
)

func deviceNodes(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var ports []string
	for _, entry := range entries {
		if entry.Type()&os.ModeCharDevice != 0 {
			ports = append(ports, filepath.Join(root, entry.Name()))
		}
	}
	return ports, nil
}
