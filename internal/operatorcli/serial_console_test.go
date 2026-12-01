package operatorcli

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"ai-edr/internal/serialconsole"
)

func TestConsoleDrainsKeysBeforeLocalExit(t *testing.T) {
	input := []string{"show clock\r", "\x1dlocal exit"}
	keys := make(chan consoleInput, 2)
	readConsoleInput(t.Context(), &scriptedKeyboard{chunks: input}, keys)

	port := &serialFixture{reply: strings.NewReader("Router\x1b[2J>\n")}
	var output bytes.Buffer
	if err := exchangeConsole(t.Context(), port, serialconsole.NewDisplay(&output), keys); err != nil {
		t.Fatal(err)
	}
	if port.written.String() != "show clock\r" || output.String() != "Router>\r\n" {
		t.Fatalf("sent = %q, displayed = %q", port.written.String(), output.String())
	}
}

func TestConsoleReportsInputErrorAfterDeliveringEarlierKeys(t *testing.T) {
	want := errors.New("keyboard disconnected")
	input := []string{"first", "second"}
	keys := make(chan consoleInput, 3)
	readConsoleInput(t.Context(), &scriptedKeyboard{chunks: input, final: want}, keys)
	port := &serialFixture{reply: strings.NewReader("")}
	if err := exchangeConsole(t.Context(), port, io.Discard, keys); !errors.Is(err, want) || port.written.String() != "firstsecond" {
		t.Fatalf("sent = %q, error = %v", port.written.String(), err)
	}
}

type scriptedKeyboard struct {
	chunks []string
	final  error
}

func (s *scriptedKeyboard) Read(data []byte) (int, error) {
	// Preserve read boundaries so the local quit key follows a queued write.
	if len(s.chunks) > 0 {
		chunk := s.chunks[0]
		s.chunks = s.chunks[1:]
		return copy(data, chunk), nil
	}
	if s.final != nil {
		return 0, s.final
	}
	return 0, io.EOF
}

type serialFixture struct {
	reply   *strings.Reader
	written bytes.Buffer
}

func (s *serialFixture) Read(p []byte) (int, error) {
	n, err := s.reply.Read(p)
	if errors.Is(err, io.EOF) {
		err = nil // A connected but quiet console returns no bytes at timeout.
	}
	return n, err
}

func (s *serialFixture) Write(p []byte) (int, error) {
	return s.written.Write(p)
}
