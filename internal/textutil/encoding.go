package textutil

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// NormalizeUTF8 preserves valid text, losslessly decodes legacy Chinese lines,
// and escapes undecodable bytes. Work per line so an incomplete network read
// cannot change the encoding of earlier, already streamed lines.
func NormalizeUTF8(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	var out strings.Builder
	for line := range strings.SplitAfterSeq(text, "\n") {
		if utf8.ValidString(line) {
			out.WriteString(line)
			continue
		}
		raw := []byte(line)
		decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
		if err == nil && !bytes.Contains(decoded, []byte("\ufffd")) {
			encoded, err := simplifiedchinese.GB18030.NewEncoder().Bytes(decoded)
			if err == nil && bytes.Equal(encoded, raw) {
				out.Write(decoded)
				continue
			}
		}
		for len(line) > 0 {
			_, size := utf8.DecodeRuneInString(line)
			if size == 1 && line[0] >= utf8.RuneSelf {
				fmt.Fprintf(&out, `\x%02X`, line[0])
			} else {
				out.WriteString(line[:size])
			}
			line = line[size:]
		}
	}
	return out.String()
}

// TrimIncompleteUTF8Tail only removes an incomplete final rune when all prior
// bytes are valid UTF-8. It leaves legacy encodings for NormalizeUTF8 to decode.
func TrimIncompleteUTF8Tail(text string) string {
	start := max(0, len(text)-utf8.UTFMax)
	for i := start; i < len(text); i++ {
		if utf8.RuneStart(text[i]) && !utf8.FullRuneInString(text[i:]) && utf8.ValidString(text[:i]) {
			return text[:i]
		}
	}
	return text
}
