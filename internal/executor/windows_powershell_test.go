package executor

import (
	"strings"
	"testing"
)

func TestPowerShellEncodedCommandParsing(t *testing.T) {
	shell, script := parsePowerShellCommand("powershell -NoProfile -NonInteractive -EncodedCommand UABSAEkATgBUAA==")
	if shell != "powershell" || !strings.HasPrefix(strings.ToLower(script), "-encodedcommand ") {
		t.Fatalf("encoded command altered: %q %q", shell, script)
	}
}

func TestPowerShellFlagBoundaries(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"pwsh.exe\t-NoProfile\t-NoLogo -C\t\"Write-Output '中文 路径'\"", "Write-Output '中文 路径'"},
		{"pwsh -NonInteractive -Command\r\nWrite-Output 42", "Write-Output 42"},
		{"pwsh -encodedCommand\tQQA=", "-EncodedCommand QQA="},
		{"pwsh -NoProfileOther -c foo", "-NoProfileOther -c foo"},
		{"pwsh -CommandName foo", "-CommandName foo"},
	} {
		if _, script := parsePowerShellCommand(test.input); script != test.want {
			t.Fatalf("%q: script=%q, want %q", test.input, script, test.want)
		}
	}
}
