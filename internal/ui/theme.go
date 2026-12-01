package ui

import "sync/atomic"

var resolvedTerminalTheme atomic.Value

// SetResolvedTerminalTheme publishes the active terminal appearance to local
// web surfaces without making them depend on the TUI package.
func SetResolvedTerminalTheme(theme string) {
	if theme == "dark" || theme == "light" {
		resolvedTerminalTheme.Store(theme)
	}
}

func WebTheme(fallback string) string {
	if theme, ok := resolvedTerminalTheme.Load().(string); ok {
		return theme
	}
	return fallback
}
