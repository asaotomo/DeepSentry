package desktop

import (
	"fmt"
	"strings"
)

// Terminals and IDEs stay click-only so desktop typing cannot bypass command
// approval. Browsers, trading clients, and other apps keep full desktop input.
func desktopInputAllowed(state State, action string) error {
	if state.Driver == "macos-coregraphics" && state.AppID == "" {
		return fmt.Errorf("前台应用身份不可用，请聚焦目标窗口后重新观察")
	}
	if clickOnlyApp(state) && keyboardAction(action) {
		return fmt.Errorf("前台是终端或开发工具，computer_use 只能点击和滚动。命令和文本改用 execute 或文件工具，不要在这里打字或按键")
	}
	return nil
}

func desktopAccessNote(state State) string {
	bundle, name := appIdentity(state)
	if broadApp(bundle, name) {
		return "前台是访达或系统设置，可以改文件或系统。只做用户明确要求的这一次操作。"
	}
	return ""
}

func keyboardAction(action string) bool {
	switch action {
	case "type", "key", "set_value":
		return true
	default:
		return false
	}
}

func clickOnlyApp(state State) bool {
	bundle, name := appIdentity(state)
	if state.Driver == "x11-xdotool" {
		switch bundle {
		case "gnome-terminal-server", "gnome-terminal", "kgx", "konsole", "xterm", "uxterm", "xfce4-terminal", "tilix", "alacritty", "kitty", "wezterm-gui", "ghostty",
			"code", "code-insiders", "codium", "cursor", "idea", "goland", "pycharm":
			return true
		}
	}
	if state.Driver == "windows-sendinput" {
		// A window title often shows the current folder or open document.
		// Match the Windows executable name independently of that title.
		switch bundle {
		case "windowsterminal", "openconsole", "conhost", "cmd", "powershell", "pwsh", "mintty",
			"code", "code - insiders", "cursor", "devenv", "idea64", "goland64", "pycharm64":
			return true
		}
	}
	return clickOnly(bundle, name)
}

func appIdentity(state State) (bundle, name string) {
	bundle = strings.ToLower(strings.TrimSpace(state.AppID))
	if i := strings.Index(bundle, ":pid:"); i >= 0 {
		bundle = bundle[:i]
	}
	foreground := strings.TrimSpace(state.Foreground)
	if id, rest, ok := strings.Cut(foreground, ":"); ok && rest != "" && digitsOnly(id) {
		name = strings.TrimSpace(rest)
	} else {
		name = foreground
	}
	return bundle, name
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func clickOnly(bundle, name string) bool {
	switch bundle {
	case "com.apple.terminal", "com.googlecode.iterm2", "com.microsoft.vscode", "com.todesktop.230313mzl4w4u92",
		"dev.warp.warp-stable", "com.github.wez.wezterm", "org.alacritty", "net.kovidgoyal.kitty", "com.mitchellh.ghostty",
		"com.apple.dt.xcode", "com.jetbrains.intellij", "com.jetbrains.goland", "com.jetbrains.pycharm":
		return true
	}
	switch strings.ToLower(name) {
	case "terminal", "iterm", "iterm2", "visual studio code", "cursor", "cursor agents", "warp", "wezterm",
		"alacritty", "kitty", "ghostty", "xcode", "intellij idea", "goland", "pycharm":
		return true
	}
	return false
}

func broadApp(bundle, name string) bool {
	switch bundle {
	case "com.apple.finder", "com.apple.systempreferences", "com.apple.systemsettings":
		return true
	}
	switch strings.ToLower(name) {
	case "finder", "system settings", "system preferences", "访达", "系统设置", "系统偏好设置":
		return true
	}
	return false
}
