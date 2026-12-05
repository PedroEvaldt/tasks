package web

import (
	"strings"
	"testing"
)

func TestMarkdownRendersWhatClaudeWrites(t *testing.T) {
	out := string(markdown("Passo a passo:\n1. `sudo pacman -S wireshark-qt`\n2. Abra o **Wireshark**\nlinha seguinte"))
	for _, want := range []string{
		"<ol>", "<code>sudo pacman -S wireshark-qt</code>", "<strong>Wireshark</strong>", "<br>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestMarkdownIsSafe(t *testing.T) {
	cases := map[string]string{
		"raw script":      "<script>alert(1)</script>",
		"inline handler":  `<img src=x onerror="alert(1)">`,
		"javascript link": "[clique](javascript:alert(1))",
		"mixed case":      "[clique](JaVaScRiPt:alert(1))",
		"data link":       "[clique](data:text/html;base64,PHNjcmlwdD4=)",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out := strings.ToLower(string(markdown(in)))
			// Raw HTML may appear as escaped text, never as a tag or a live link.
			for _, bad := range []string{"<script", "<img", "javascript:", "data:text/html"} {
				if strings.Contains(out, bad) {
					t.Errorf("%q survived: %s", bad, out)
				}
			}
		})
	}
}

func TestMarkdownLinksOpenInNewTab(t *testing.T) {
	out := string(markdown("veja [o vídeo](https://youtu.be/x) e https://go.dev"))
	if strings.Count(out, `target="_blank"`) != 2 || strings.Count(out, `rel="noopener noreferrer"`) != 2 {
		t.Errorf("links should open in a new tab: %s", out)
	}
}

func TestNotesMarkdownUpgradesOldClaudeEntries(t *testing.T) {
	out := string(notesMarkdown("minha nota\n\n05/12/2026 (Claude): PASSO A PASSO\n1. abrir"))
	if !strings.Contains(out, "<h3>05/12/2026 · Claude</h3>") || !strings.Contains(out, "<p>PASSO A PASSO</p>") {
		t.Errorf("legacy entry not upgraded: %s", out)
	}
	if !strings.Contains(out, "<p>minha nota</p>") {
		t.Errorf("user text lost: %s", out)
	}
}

func TestMarkdownKeepsAnglePlaceholders(t *testing.T) {
	out := string(markdown("veja o \"is at <MAC>\" e troque <TEMA>\n\n<div>bloco</div>"))
	for _, want := range []string{"is at &lt;MAC&gt;", "troque &lt;TEMA&gt;", "&lt;div&gt;bloco&lt;/div&gt;"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<div>") || strings.Contains(out, "raw HTML omitted") {
		t.Errorf("HTML must be shown as text: %s", out)
	}
}
