//go:build darwin && cgo && deepsentry_macos

package desktop

/*
#cgo LDFLAGS: -ldsdesktop -framework Security -framework CoreFoundation -framework Foundation -framework AppKit -framework ApplicationServices
#include <stdint.h>
int ds_same_parent_code(int expected);
int32_t ds_desktop_main(const uint8_t *request, intptr_t count);
*/
import "C"

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	desktopWorkerArg  = "--internal-desktop-worker"
	desktopChannelFD  = 3
	desktopNonceSize  = 32
	maxDesktopRequest = 256 << 10
)

// Go package initialization runs on the startup thread. Enter Swift here,
// before any normal CLI, config, scheduler, MCP or TUI processing. Desktop
// actions always run in a fresh process, never in the agent itself.
func init() {
	if len(os.Args) != 2 || os.Args[1] != desktopWorkerArg {
		return
	}
	runtime.LockOSThread()
	request, err := receiveDesktopRequest()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(int(C.ds_desktop_main((*C.uint8_t)(&request[0]), C.intptr_t(len(request)))))
}

func receiveDesktopRequest() ([]byte, error) {
	const fd = desktopChannelFD
	pid, err := unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	if err != nil || pid <= 1 || pid != os.Getppid() {
		return nil, errors.New("desktop worker requires its private parent channel")
	}
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil || cred.Uid != uint32(os.Geteuid()) || C.ds_same_parent_code(C.int(pid)) != 1 {
		return nil, errors.New("desktop worker parent identity could not be verified")
	}
	f := os.NewFile(fd, "desktop-worker")
	conn, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	input, err := readWorkerFrame(conn)
	if err != nil || os.Getppid() != pid {
		return nil, errors.New("desktop worker rejected invalid or interrupted request")
	}
	return input, nil
}

// A fresh challenge prevents replay of a pre-written request. The private
// full-duplex socket is never opened by name, and stdin is not a command API.
func readWorkerFrame(conn io.ReadWriter) ([]byte, error) {
	var nonce [desktopNonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	if _, err := conn.Write(nonce[:]); err != nil {
		return nil, err
	}
	var header [desktopNonceSize + 4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[desktopNonceSize:])
	if !bytes.Equal(nonce[:], header[:desktopNonceSize]) || size == 0 || size > maxDesktopRequest {
		return nil, errors.New("invalid desktop frame")
	}
	input := make([]byte, size)
	if _, err := io.ReadFull(conn, input); err != nil {
		return nil, err
	}
	var req Request
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("invalid desktop request")
	}
	switch req.Action {
	case "status", "permissions", "request_permissions", "elements", "query", "release":
	case "capture":
		// Service.observe reserves an empty private PNG before dispatch.
		name := filepath.Base(req.Path)
		info, err := os.Lstat(req.Path)
		if !filepath.IsAbs(req.Path) || !strings.HasPrefix(name, "screen-") || !strings.HasSuffix(name, ".png") ||
			err != nil || !info.Mode().IsRegular() || info.Size() != 0 || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("missing reserved screenshot")
		}
	case "click", "double_click", "drag", "scroll", "move", "type", "key", "press_element", "click_element", "set_value":
		if req.ExpectAppID == "" {
			return nil, errors.New("missing observed macOS application")
		}
	default:
		return nil, errors.New("unsupported desktop request")
	}
	// Only forward fields from the typed Go protocol.
	return json.Marshal(req)
}

func sendWorkerFrame(conn io.ReadWriter, input []byte) error {
	frame := make([]byte, desktopNonceSize+4+len(input))
	if _, err := io.ReadFull(conn, frame[:desktopNonceSize]); err != nil {
		return err
	}
	binary.BigEndian.PutUint32(frame[desktopNonceSize:], uint32(len(input)))
	copy(frame[desktopNonceSize+4:], input)
	_, err := conn.Write(frame)
	return err
}

func desktopChannel() (net.Conn, *os.File, error) {
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	parent := os.NewFile(uintptr(pair[0]), "desktop-parent")
	child := os.NewFile(uintptr(pair[1]), "desktop-worker")
	conn, err := net.FileConn(parent)
	parent.Close()
	if err != nil {
		child.Close()
		return nil, nil, err
	}
	return conn, child, nil
}

func runDarwinDesktop(ctx context.Context, input []byte) ([]byte, error) {
	if len(input) == 0 || len(input) > maxDesktopRequest {
		return nil, errors.New("invalid desktop request size")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	conn, child, err := desktopChannel()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, desktopWorkerArg)
	configureDesktopCommand(cmd)
	cmd.WaitDelay = 2 * time.Second
	cmd.ExtraFiles = []*os.File{child}
	// The worker only needs the user's desktop session, not provider keys,
	// proxy credentials, shell startup hooks or the agent's control flags.
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	for _, key := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "LANG", "__CF_USER_TEXT_ENCODING"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Start()
	child.Close()
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	sendErr := sendWorkerFrame(conn, input)
	if sendErr != nil {
		conn.Close()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if waitErr != nil {
		return nil, fmt.Errorf("macOS desktop worker: %w: %.500s", waitErr, strings.TrimSpace(stderr.String()))
	}
	if sendErr != nil {
		return nil, fmt.Errorf("macOS desktop channel: %w", sendErr)
	}
	return stdout.Bytes(), nil
}
