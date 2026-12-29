package core

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reCodeBlock   = regexp.MustCompile("(?s)```[a-zA-Z]*\n?(.*?)```")
	reInlineCode  = regexp.MustCompile("`([^`]+)`")
	reBoldAst     = regexp.MustCompile(`\*\*(.+?)\*\*`)
	reItalicAst   = regexp.MustCompile(`\*(.+?)\*`)
	reStrike      = regexp.MustCompile(`~~(.+?)~~`)
	reLink        = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	reHeading     = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	reHorizontal  = regexp.MustCompile(`(?m)^---+\s*$`)
	reBlockquote  = regexp.MustCompile(`(?m)^>\s?`)
)

// StripMarkdown converts Markdown-formatted text to clean plain text.
// Useful for platforms that don't support Markdown rendering (WeChat, LINE, etc.).
//
// Note: the underscore forms of bold (`__bold__`) and italic (`_italic_`) are
// intentionally not stripped. The patterns `_..._` and `__...__` are
// indistinguishable from snake_case and dunder identifiers (`my_func_name`,
// Python's `__init__`), and stripping them silently corrupted code-related
// text into things like `myfuncname` or `init`. Agents reliably emit the
// asterisk forms (`**bold**`, `*italic*`), so dropping the underscore forms
// is the safe trade-off here. Inputs containing literal `_italic_` will keep
// their underscores; this is a small cosmetic loss vs. losing identifier
// integrity in TTS / LINE / WeChat output.
func StripMarkdown(s string) string {
	// Preserve code block content but remove fences
	s = reCodeBlock.ReplaceAllString(s, "$1")

	// Inline code — remove backticks
	s = reInlineCode.ReplaceAllString(s, "$1")

	// Bold / italic / strikethrough — keep text
	s = reBoldAst.ReplaceAllString(s, "$1")
	s = reItalicAst.ReplaceAllString(s, "$1")
	s = reStrike.ReplaceAllString(s, "$1")

	// Links [text](url) → text (url)
	s = reLink.ReplaceAllString(s, "$1 ($2)")

	// Headings — remove # prefix
	s = reHeading.ReplaceAllString(s, "")

	// Horizontal rules
	s = reHorizontal.ReplaceAllString(s, "")

	// Blockquotes
	s = reBlockquote.ReplaceAllString(s, "")

	// Collapse 3+ consecutive blank lines into 2
	s = regexp.MustCompile(`\n{3,}`).ReplaceAllString(s, "\n\n")

	return strings.TrimSpace(s)
}

// SplitMessageCodeFenceAware splits text into chunks no larger than maxLen runes,
// preferring line boundaries. When a chunk boundary falls inside a code block,
// the fence is closed at the end of the chunk and re-opened at the start of the
// next chunk. If a single line exceeds maxLen, it is split within the line at
// rune boundaries.
func SplitMessageCodeFenceAware(text string, maxLen int) []string {
	if utf8.RuneCountInString(text) <= maxLen {
		return []string{text}
	}

	// closingFence is appended when flushing a chunk that is inside a code block.
	const closingFence = "\n```"
	const closingFenceLen = 4 // rune count of "\n```"

	lines := strings.Split(text, "\n")
	var chunks []string
	var current []string
	// currentLen tracks rune count of strings.Join(current, "\n") + 1.
	// The invariant is: actual_chunk_runes = currentLen - 1.
	// This +1 accounting lets the fit check use a single expression.
	currentLen := 0
	openFence := "" // opening ``` line when inside a code block, else ""

	// effectiveLimit returns the number of "currentLen units" available before
	// the chunk (plus closingFence if needed) would exceed maxLen.
	effectiveLimit := func() int {
		if openFence != "" {
			return maxLen - closingFenceLen
		}
		return maxLen
	}

	// flush emits the current chunk and resets state, re-seeding with the open
	// fence header so the next chunk is a valid continuation of the code block.
	flush := func() {
		if len(current) == 0 {
			return
		}
		chunk := strings.Join(current, "\n")
		if openFence != "" {
			chunk += closingFence
		}
		chunks = append(chunks, chunk)
		current = nil
		currentLen = 0
		if openFence != "" {
			current = append(current, openFence)
			currentLen = utf8.RuneCountInString(openFence) + 1
		}
	}

	for _, line := range lines {
		lineRunes := []rune(line)
		trimmed := strings.TrimSpace(line)
		isFenceLine := strings.HasPrefix(trimmed, "```")
		lineLimit := func() int {
			limit := effectiveLimit()
			// An opening fence changes the state only after this line is added.
			// Reserve its synthetic closing fence now, before the fit decision.
			if openFence == "" && isFenceLine {
				limit -= closingFenceLen
			}
			return limit
		}
		limit := lineLimit()

		// Fast path: line fits in the current chunk.
		if currentLen+len(lineRunes)+1 <= limit {
			current = append(current, line)
			currentLen += len(lineRunes) + 1
		} else {
			// Line doesn't fit; flush and try again with a fresh chunk.
			flush()
			limit = lineLimit()

			if currentLen+len(lineRunes)+1 <= limit {
				// Fits after flush.
				current = append(current, line)
				currentLen += len(lineRunes) + 1
			} else {
				// The line itself exceeds the limit; split within the line at
				// rune boundaries, flushing between parts as needed.
				remaining := lineRunes
				for len(remaining) > 0 {
					limit = lineLimit()
					// avail = how many runes we can add to current.
					// Since currentLen = actual_runes + 1, actual_runes = currentLen - 1,
					// and a new part adds 1 joining \n plus its own runes:
					//   new_actual = (currentLen-1) + 1 + avail = currentLen + avail
					// We need new_actual <= limit, so avail <= limit - currentLen.
					avail := limit - currentLen
					if avail <= 0 {
						// Shouldn't happen after flush, but guard against it.
						flush()
						limit = lineLimit()
						avail = limit - currentLen
					}
					if avail > len(remaining) {
						avail = len(remaining)
					}
					current = append(current, string(remaining[:avail]))
					currentLen += avail + 1
					remaining = remaining[avail:]
					if len(remaining) > 0 {
						flush()
					}
				}
			}
		}

		// Track code fence state after processing the line.
		if strings.HasPrefix(trimmed, "```") {
			if openFence != "" {
				openFence = ""
			} else {
				openFence = trimmed
			}
		}
	}

	if len(current) > 0 {
		chunk := strings.Join(current, "\n")
		if openFence != "" {
			chunk += "\n```"
		}
		chunks = append(chunks, chunk)
	}

	return chunks
}
