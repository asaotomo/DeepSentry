package textutil

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestNormalizeMixedDeviceTextPreservesValidLinesAndLegacyChinese(t *testing.T) {
	legacy, err := simplifiedchinese.GBK.NewEncoder().String("规则名称：办公访问\n")
	if err != nil {
		t.Fatal(err)
	}
	raw := "UTF-8：中文🙂\n" + legacy + "bad byte: \xff\n"
	got := NormalizeUTF8(raw)
	if !utf8.ValidString(got) || got != "UTF-8：中文🙂\n规则名称：办公访问\nbad byte: \\xFF\n" {
		t.Fatalf("device text was lost or corrupted: %q", got)
	}
	for n := 0; n <= len("中文🙂"); n++ {
		prefix := TrimIncompleteUTF8Tail("中文🙂"[:n])
		if !utf8.ValidString(prefix) || !strings.HasPrefix("中文🙂", prefix) {
			t.Fatalf("bad truncated prefix %q", prefix)
		}
	}
}
