package app

import "strings"

// The description editor edits rich text and stores Markdown. Its Markdown
// reader folds a lone newline inside a paragraph into a space and its writer
// marks hard breaks with two trailing spaces, so plain line breaks, common in
// Chinese notes, would be lost on the first edit. These two functions keep
// them: a lone newline loads as a hard break and saves back as a newline.
// Fenced code is left exactly as written.

// markdownForEditor turns every lone line break outside code fences into a
// Markdown hard break, so the editor shows it as a line break.
func markdownForEditor(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if isFenceLine(trimmed) {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" || i+1 >= len(lines) {
			continue
		}
		next := strings.TrimSpace(lines[i+1])
		if next == "" || isFenceLine(next) || strings.HasSuffix(line, "  ") || strings.HasSuffix(line, "\\") {
			continue
		}
		lines[i] = line + "  "
	}
	return strings.Join(lines, "\n")
}

// markdownFromEditor writes the editor's Markdown back in the user's style:
// hard breaks as plain newlines and no trailing newline.
func markdownFromEditor(md string) string {
	lines := strings.Split(md, "\n")
	inFence := false
	for i, line := range lines {
		if isFenceLine(strings.TrimSpace(line)) {
			inFence = !inFence
			continue
		}
		if !inFence && strings.HasSuffix(line, "  ") {
			lines[i] = strings.TrimRight(line, " ")
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

func isFenceLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")
}
