package executor

import (
	"ai-edr/internal/config"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestRemoveSFTPTreeDoesNotFollowDirectorySymlink(t *testing.T) {
	server := startSSHInteropServer(t, sshTestProfile{kex: ssh.KeyExchangeCurve25519, cipher: ssh.CipherAES128GCM, mac: ssh.HMACSHA256})
	client, err := dialSSHClient(config.Config{SSHHost: server.addr, SSHUser: "lab", SSHPassword: "lab-password", SSHHostKeyPolicy: "insecure", SSHConnectTimeoutSec: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	files, err := openSFTPChannel(client, 3e9)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(keep, []byte("must remain"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(server.root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	budget := fileServeRemoveBudget
	if err := removeSFTPTree(files.client, server.root, 0, &budget); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(keep); err != nil || string(content) != "must remain" {
		t.Fatalf("external file was changed: %q %v", content, err)
	}
}
