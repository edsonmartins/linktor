package media

import "strings"

// SafeFilename replaces characters that are unsafe in filenames and MIME
// header values (controls including CR/LF, quotes, path separators and ';')
// with '_' and trims surrounding spaces/dots. It returns "" when nothing
// usable remains, so callers can apply their fallback name.
func SafeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			b.WriteRune('_')
		case r == '"' || r == '\'' || r == '\\' || r == '/' || r == ';':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return ""
	}
	if runes := []rune(out); len(runes) > 120 {
		out = strings.TrimRight(string(runes[:120]), " .")
	}
	return out
}
