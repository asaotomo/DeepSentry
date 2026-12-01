// Package webui supplies the shared, self-contained DeepSentry web appearance.
package webui

import (
	_ "embed"
	"strings"
)

//go:embed theme.css
var themeCSS string

//go:embed theme.js
var themeJS string

// Render embeds assets instead of requiring a CDN or separate public routes.
// Only a closed set of theme values crosses into the HTML attribute.
func Render(page, theme string) string {
	switch theme = strings.ToLower(strings.TrimSpace(theme)); theme {
	case "dark", "light":
	default:
		theme = "auto"
	}
	page = strings.Replace(page, `data-ds-theme="auto"`, `data-ds-theme="`+theme+`"`, 1)
	return strings.Replace(page, "<!--DEEPSENTRY_WEB_THEME-->", "<style>"+themeCSS+"</style><script>"+themeJS+"</script>", 1)
}
