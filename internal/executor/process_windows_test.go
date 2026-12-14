//go:build windows

package executor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsCmdPreservesQuotedPathsAndArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "中文 文件 & notes.txt")
	if err := os.WriteFile(path, []byte("spaced file"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ command, want string }{
		{`type "` + path + `"`, "spaced file"},
		{`echo "a & b"`, `"a & b"`},
		{`"%SystemRoot%\System32\cmd.exe" /d /c echo ok`, "ok"},
	} {
		out, err := (&LocalExecutor{}).Run(test.command)
		if err != nil || out != test.want {
			t.Fatalf("command %q: output=%q err=%v", test.command, out, err)
		}
	}
}
