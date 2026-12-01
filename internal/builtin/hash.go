package builtin

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

func sha256Sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// FileHash streams SHA256. Local files are hashed in place. Remote files use
// the target's sha256sum or Get-FileHash so a large sample is not pulled into memory.
func FileHash(rt Runtime, path string) (string, error) {
	path = strings.TrimSpace(path)
	if err := validateReadPath(path); err != nil {
		return "", err
	}
	ex := rt.executor()
	if ex == nil || !ex.IsRemote() {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", fmt.Errorf("path 是目录")
		}
		h := sha256.New()
		n, err := io.Copy(h, f)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s 文件哈希\n路径: %s\nSHA256: %s\n大小: %d 字节", rt.tag(), path, hex.EncodeToString(h.Sum(nil)), n), nil
	}
	cmd := "sha256sum " + shellQuote(path)
	if rt.IsWindows {
		cmd = windowsPowerShellCommand("(Get-FileHash -Algorithm SHA256 -LiteralPath " + powerShellLiteral(path) + ").Hash")
	}
	out, err := ex.Run(cmd)
	if err != nil {
		return "", fmt.Errorf("远程流式哈希失败: %w。没有把整个文件拉回内存", err)
	}
	sum := firstHex64(out)
	if sum == "" {
		return "", fmt.Errorf("没有得到 SHA256。没有把整个文件拉回内存")
	}
	return fmt.Sprintf("%s 文件哈希\n路径: %s\nSHA256: %s\n说明: 由目标侧流式计算", rt.tag(), path, sum), nil
}

func firstHex64(text string) string {
	for _, field := range strings.Fields(text) {
		if len(field) == 64 && isHex(field) {
			return strings.ToLower(field)
		}
	}
	return ""
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}
