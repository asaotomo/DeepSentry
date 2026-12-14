package executor

import (
	"strings"
	"testing"
)

func TestWindowsOutputEncoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
		want string
	}{
		{"UTF8 Chinese", []byte("新增卷\r\n"), "新增卷\r\n"},
		{"GBK Chinese", []byte{0xd6, 0xd0, 0xce, 0xc4}, "中文"},
		{"ASCII", []byte("ERROR: Invalid syntax."), "ERROR: Invalid syntax."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodeWindowsOutput(tc.raw); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWindowsOutputBOMAcrossWrites(t *testing.T) {
	for _, test := range []struct{ name, input, want string }{
		{"UTF-16LE", "\xff\xfe\x2d\x4e\r\x00\n\x00\x87\x65\x3d\xd8\x42\xde", "中\r\n文🙂"},
		{"UTF-16BE", "\xfe\xff\x4e\x2d\x00\r\x00\n\x65\x87\xd8\x3d\xde\x42", "中\r\n文🙂"},
		{"UTF-8", "\ufeff中文\r\n", "中文\r\n"},
		{"no BOM", "\xd6\xd0\xce\xc4", "\xd6\xd0\xce\xc4"},
		{"tiny", "ok", "ok"},
		{"empty", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output strings.Builder
			decoder := windowsOutputWriter(&output)
			for _, b := range []byte(test.input) {
				if _, err := decoder.Write([]byte{b}); err != nil {
					t.Fatal(err)
				}
			}
			if err := decoder.Close(); err != nil {
				t.Fatal(err)
			}
			if got := output.String(); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}
