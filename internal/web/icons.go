package web

import "html/template"

// icons are small stroke icons drawn for this app (24×24, currentColor).
// They are inline SVG with presentation attributes only, so the strict
// Content-Security-Policy (no inline styles) still holds.
var icons = map[string]string{
	"route":         `<circle cx="6" cy="19" r="2.5"/><circle cx="18" cy="5" r="2.5"/><path d="M8.5 19H16a3.5 3.5 0 0 0 0-7H8a3.5 3.5 0 0 1 0-7h7.5"/>`,
	"grid":          `<rect x="3.5" y="3.5" width="7" height="7" rx="1.5"/><rect x="13.5" y="3.5" width="7" height="7" rx="1.5"/><rect x="3.5" y="13.5" width="7" height="7" rx="1.5"/><rect x="13.5" y="13.5" width="7" height="7" rx="1.5"/>`,
	"upload":        `<path d="M12 15V4"/><path d="M7.5 8.5 12 4l4.5 4.5"/><path d="M4 15v3.5A1.5 1.5 0 0 0 5.5 20h13a1.5 1.5 0 0 0 1.5-1.5V15"/>`,
	"plus":          `<path d="M12 5v14M5 12h14"/>`,
	"logout":        `<path d="M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3"/><path d="m10 16.5 4.5-4.5L10 7.5"/><path d="M14.5 12H4"/>`,
	"play":          `<path d="M7.5 5.2v13.6a.8.8 0 0 0 1.2.7l10.8-6.8a.8.8 0 0 0 0-1.4L8.7 4.5a.8.8 0 0 0-1.2.7z"/>`,
	"check":         `<path d="m5 12.5 4.5 4.5L19 7.5"/>`,
	"skip":          `<path d="M6 5.5v13l9-6.5z"/><path d="M18.5 5.5v13"/>`,
	"pause":         `<rect x="6.5" y="5" width="3.5" height="14" rx="1"/><rect x="14" y="5" width="3.5" height="14" rx="1"/>`,
	"archive":       `<rect x="3.5" y="4" width="17" height="4.5" rx="1"/><path d="M5.5 8.5V18a2 2 0 0 0 2 2h9a2 2 0 0 0 2-2V8.5"/><path d="M10 12.5h4"/>`,
	"trash":         `<path d="M4 6.5h16"/><path d="M9.5 6.5V4.8a.8.8 0 0 1 .8-.8h3.4a.8.8 0 0 1 .8.8v1.7"/><path d="m6 6.5.9 12.1A1.5 1.5 0 0 0 8.4 20h7.2a1.5 1.5 0 0 0 1.5-1.4L18 6.5"/><path d="M10.2 10.5v6M13.8 10.5v6"/>`,
	"edit":          `<path d="M4 20h4.2L19.3 8.9a2.1 2.1 0 0 0 0-3l-1.2-1.2a2.1 2.1 0 0 0-3 0L4 15.8z"/><path d="m13.5 6.5 4 4"/>`,
	"more":          `<circle cx="5.5" cy="12" r="1.4" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.4" fill="currentColor" stroke="none"/>`,
	"arrow-left":    `<path d="M19 12H5"/><path d="m11 18-6-6 6-6"/>`,
	"arrow-right":   `<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`,
	"chevron-up":    `<path d="m6 15 6-6 6 6"/>`,
	"chevron-down":  `<path d="m6 9 6 6 6-6"/>`,
	"chevron-right": `<path d="m9 6 6 6-6 6"/>`,
	"video":         `<rect x="3" y="6" width="12.5" height="12" rx="2.5"/><path d="m15.5 10.5 5-3v9l-5-3"/>`,
	"book":          `<path d="M5 4.5A1.5 1.5 0 0 1 6.5 3H19v15H6.5A1.5 1.5 0 0 0 5 19.5z"/><path d="M5 19.5A1.5 1.5 0 0 0 6.5 21H19"/><path d="M9 7.5h6"/>`,
	"file":          `<path d="M14 3.5H7A1.5 1.5 0 0 0 5.5 5v14A1.5 1.5 0 0 0 7 20.5h10a1.5 1.5 0 0 0 1.5-1.5V8z"/><path d="M14 3.5V8h4.5"/><path d="M9 12.5h6M9 16h4"/>`,
	"link":          `<path d="M10 13.5a4 4 0 0 0 5.7.3l2.8-2.8a4 4 0 0 0-5.7-5.7l-1.3 1.3"/><path d="M14 10.5a4 4 0 0 0-5.7-.3l-2.8 2.8a4 4 0 0 0 5.7 5.7l1.3-1.3"/>`,
	"external":      `<path d="M14 4.5h5.5V10"/><path d="m19.5 4.5-8 8"/><path d="M17.5 14v4a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18V8A1.5 1.5 0 0 1 6 6.5h4"/>`,
	"alert":         `<path d="M10.3 4.3 2.8 17.5a2 2 0 0 0 1.7 3h15a2 2 0 0 0 1.7-3L13.7 4.3a2 2 0 0 0-3.4 0z"/><path d="M12 9.5v4"/><path d="M12 17h.01"/>`,
	"clock":         `<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>`,
	"target":        `<circle cx="12" cy="12" r="8.5"/><circle cx="12" cy="12" r="4.5"/><circle cx="12" cy="12" r="1" fill="currentColor"/>`,
	"spark":         `<path d="M12 3.5 13.6 9a1.5 1.5 0 0 0 1 1l5.4 1.6-5.4 1.6a1.5 1.5 0 0 0-1 1L12 19.5l-1.6-5.4a1.5 1.5 0 0 0-1-1L4 11.6 9.4 10a1.5 1.5 0 0 0 1-1z"/>`,
	"note":          `<path d="M5.5 3.5h13v12l-5 5h-8z"/><path d="M13.5 20.5v-5h5"/><path d="M9 8.5h6M9 12h4"/>`,
	"flag":          `<path d="M5.5 21V4"/><path d="M5.5 4.5h11l-2 4 2 4h-11"/>`,
	"pin":           `<path d="M9 4h6l-1 6 3.5 3.5h-11L10 10z"/><path d="M12 13.5V20"/>`,
	"search":        `<circle cx="10.5" cy="10.5" r="6"/><path d="m15 15 5 5"/>`,
	"question":      `<circle cx="12" cy="12" r="8.5"/><path d="M9.6 9.4a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .9-1 1.6v.4"/><path d="M12 16.8v.2"/>`,
	"layers":        `<path d="m12 3.5 8.5 4.5-8.5 4.5L3.5 8z"/><path d="m3.5 12 8.5 4.5 8.5-4.5"/><path d="m3.5 16 8.5 4.5 8.5-4.5"/>`,
	"circle":        `<circle cx="12" cy="12" r="8.5"/>`,
	"image":         `<rect x="3.5" y="4.5" width="17" height="15" rx="2"/><circle cx="9" cy="10" r="1.8"/><path d="m20.5 16-4.5-4.5-8.5 8"/>`,
	"paperclip":     `<path d="m19 11.5-7.4 7.4a4.5 4.5 0 0 1-6.4-6.4l7.6-7.6a3 3 0 0 1 4.2 4.2l-7.6 7.6a1.5 1.5 0 0 1-2.1-2.1l6.9-6.9"/>`,
	"eye":           `<path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z"/><circle cx="12" cy="12" r="2.8"/>`,
	"download":      `<path d="M12 4v11"/><path d="m7.5 10.5 4.5 4.5 4.5-4.5"/><path d="M4 15v3.5A1.5 1.5 0 0 0 5.5 20h13a1.5 1.5 0 0 0 1.5-1.5V15"/>`,
	"close":         `<path d="M6 6l12 12M18 6 6 18"/>`,
	"refresh":       `<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4h-4"/>`,
}

// icon renders an icon by name; unknown names render nothing.
func icon(name string) template.HTML {
	paths, ok := icons[name]
	if !ok {
		return ""
	}
	return template.HTML(`<svg class="icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + //nolint:gosec // constant markup
		paths + `</svg>`)
}

// kindIcon is the icon of a resource kind.
func kindIcon(kind string) template.HTML {
	switch kind {
	case "youtube":
		return icon("video")
	case "course":
		return icon("book")
	case "article":
		return icon("file")
	case "file":
		return icon("paperclip")
	default:
		return icon("link")
	}
}
