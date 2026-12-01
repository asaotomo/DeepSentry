package executor

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestTerminalBackspaceErasesAWholeUnicodeRune(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"办公访错\b问", "办公访问"}, {"🙂\b正常", "正常"}, {"ab\b \bc", "ac"},
	} {
		if got := cleanTerminalText(tc.input); got != tc.want || !utf8.ValidString(got) {
			t.Fatalf("terminal backspace corrupted text: got %q want %q", got, tc.want)
		}
	}
}

func TestTelnetChineseOutputSurvivesSplitReadsAndStreaming(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "UTF8", true: "GBK"}[legacy], func(t *testing.T) {
			client, device := net.Pipe()
			defer client.Close()
			defer device.Close()
			ex := &TelnetExecutor{conn: client, reader: bufio.NewReader(client), deviceType: "huawei", prompt: "<Switch>", commandTimeout: time.Second}
			done := make(chan error, 1)
			go func() {
				if _, err := bufio.NewReader(device).ReadString('\n'); err != nil {
					done <- err
					return
				}
				text := "display security-policy rule all\r\n规则名称：办公访错\b问\r\n目的地址：192.0.2.77\r\n<Switch>"
				if legacy {
					text, _ = simplifiedchinese.GBK.NewEncoder().String(text)
				}
				// Single-byte writes force multibyte characters across reads.
				for i := 0; i < len(text); i++ {
					if _, err := io.WriteString(device, text[i:i+1]); err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			var streamed []string
			out, err := ex.RunWithStreaming("display security-policy rule all", func(line string) { streamed = append(streamed, line) })
			if err != nil || !utf8.ValidString(out) || !strings.Contains(out, "规则名称：办公访问") || !strings.Contains(strings.Join(streamed, "\n"), "规则名称：办公访问") {
				t.Fatalf("Chinese device output did not survive transport: %q, %v", out, err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
