package main

import (
	"errors"
	"testing"
)

func TestWindowsConsoleInputModeDropsMouseReports(t *testing.T) {
	in := uint32(consoleEnableProcessedInput |
		consoleEnableLineInput |
		consoleEnableEchoInput |
		consoleEnableMouseInput |
		consoleEnableWindowInput |
		consoleEnableQuickEditMode)
	got := windowsConsoleInputMode(in)
	if got&consoleEnableVTInput == 0 || got&consoleEnableExtendedFlags == 0 {
		t.Fatalf("virtual terminal input not enabled: %#x", got)
	}
	for _, flag := range []uint32{
		consoleEnableMouseInput,
		consoleEnableWindowInput,
		consoleEnableQuickEditMode,
	} {
		if got&flag != 0 {
			t.Fatalf("flag %#x still set in %#x", flag, got)
		}
	}
	if got&consoleEnableLineInput == 0 || got&consoleEnableEchoInput == 0 {
		t.Fatalf("cooked keyboard input was cleared: %#x", got)
	}
}

func TestWindowsSurveyInputModeKeepsArrowKeys(t *testing.T) {
	in := windowsConsoleInputMode(consoleEnableLineInput | consoleEnableEchoInput | consoleEnableProcessedInput)
	got := windowsSurveyInputMode(in)
	if got&consoleEnableVTInput != 0 || got&consoleEnableMouseInput != 0 {
		t.Fatalf("survey mode still injects mouse or VT keys: %#x", got)
	}
	if got&consoleEnableProcessedInput == 0 || got&consoleEnableExtendedFlags == 0 {
		t.Fatalf("keyboard processing was cleared: %#x", got)
	}
}

func TestOldConsoleStillDisablesQuickEditWhenVTInputIsUnsupported(t *testing.T) {
	var calls []uint32
	err := configureWindowsConsoleInput(consoleEnableQuickEditMode|consoleEnableMouseInput|consoleEnableWindowInput, func(mode uint32) error {
		calls = append(calls, mode)
		if mode&consoleEnableVTInput != 0 {
			return errors.New("VT input unsupported")
		}
		return nil
	})
	if err != nil || len(calls) != 2 {
		t.Fatalf("console fallback failed: calls=%d err=%v", len(calls), err)
	}
	last := calls[1]
	if last&(consoleEnableQuickEditMode|consoleEnableMouseInput|consoleEnableWindowInput|consoleEnableVTInput) != 0 || last&consoleEnableExtendedFlags == 0 {
		t.Fatal("fallback left the console frozen or leaking mouse records")
	}
}
