package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestStripMarkdown(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// Asterisk forms keep working — these are what agents typically emit.
		{"bold asterisk", "this is **bold** text", "this is bold text"},
		{"italic asterisk", "this is *italic* text", "this is italic text"},
		{"bold italic combined", "**bold** and *italic*", "bold and italic"},

		// Strikethrough, links, headings, code — unchanged behavior.
		{"strikethrough", "~~struck~~", "struck"},
		{"link", "[GitHub](https://github.com)", "GitHub (https://github.com)"},
		{"heading", "# Title\nbody", "Title\nbody"},
		{"inline code", "use `os.path.join`", "use os.path.join"},
		{"fenced code block", "```go\nfmt.Println(\"hi\")\n```", "fmt.Println(\"hi\")"},

		// Regression: underscore forms must NOT be stripped, since the same
		// patterns appear in legitimate identifiers. Stripping them used to
		// produce e.g. "mysnakecase_var" and "init", corrupting code
		// references in TTS / LINE / WeChat output.
		{"snake_case identifier", "call my_func_name() to start", "call my_func_name() to start"},
		{"two-underscore snake_case", "use module_name_var here", "use module_name_var here"},
		{"python dunder", "Python's __init__ method", "Python's __init__ method"},
		{"version dunder", "the __version__ string", "the __version__ string"},
		{"single underscore identifier", "function_name", "function_name"},

		// Underscore-form bold/italic is now kept literal (rare in practice).
		{"underscore italic kept literal", "_italic_ text", "_italic_ text"},
		{"underscore bold kept literal", "__bold__ text", "__bold__ text"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripMarkdown(tt.in)
			if got != tt.want {
				t.Errorf("StripMarkdown(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitMessageCodeFenceAware_Short(t *testing.T) {
	chunks := SplitMessageCodeFenceAware("hello", 100)
	if len(chunks) != 1 || chunks[0] != "hello" {
		t.Errorf("unexpected: %v", chunks)
	}
}

func TestSplitMessageCodeFenceAware_PreservesCodeBlock(t *testing.T) {
	lines := []string{
		"before",
		"```python",
		"print('hello')",
		"print('world')",
		"```",
		"after",
	}
	text := strings.Join(lines, "\n")

	chunks := SplitMessageCodeFenceAware(text, 30)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}

	full := strings.Join(chunks, "")
	if !strings.Contains(full, "print('hello')") {
		t.Error("content should be preserved")
	}
}

func TestSplitMessageCodeFenceAware_NoCodeBlock(t *testing.T) {
	text := strings.Repeat("abcdefghij\n", 20)
	chunks := SplitMessageCodeFenceAware(text, 50)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for _, chunk := range chunks {
		if len(chunk) > 50 {
			t.Errorf("chunk exceeds max len: %d", len(chunk))
		}
	}
}

func TestSplitMessageCodeFenceAware_ChunkDoesNotExceedMaxLen(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("```go\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&sb, "line %d: some code content here\n", i)
	}
	sb.WriteString("```\n")
	text := sb.String()

	maxLen := 100
	chunks := SplitMessageCodeFenceAware(text, maxLen)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if len([]rune(chunk)) > maxLen {
			t.Errorf("chunk %d exceeds maxLen (%d): runes=%d, content=%q", i, maxLen, len([]rune(chunk)), chunk)
		}
	}
}

func TestSplitMessageCodeFenceAware_OpeningFenceNearBoundaryReservesClosingFence(t *testing.T) {
	chunks := SplitMessageCodeFenceAware("aaaaa\n```\nx", 10)
	for i, chunk := range chunks {
		if got := len([]rune(chunk)); got > 10 {
			t.Fatalf("chunk %d exceeds maxLen: got %d runes, content=%q", i, got, chunk)
		}
	}
}

func TestSplitMessageCodeFenceAware_LongSingleLine(t *testing.T) {
	line := strings.Repeat("x", 250)
	chunks := SplitMessageCodeFenceAware(line, 100)
	if len(chunks) < 3 {
		t.Fatalf("expected at least 3 chunks for 250-char line with maxLen=100, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if len([]rune(chunk)) > 100 {
			t.Errorf("chunk %d exceeds maxLen: runes=%d", i, len([]rune(chunk)))
		}
	}
	joined := strings.Join(chunks, "")
	if joined != line {
		t.Errorf("content not preserved after split: got len=%d", len(joined))
	}
}

func TestSplitMessageCodeFenceAware_LongSingleLineInCodeBlock(t *testing.T) {
	longLine := strings.Repeat("a", 200)
	text := "```go\n" + longLine + "\n```"
	maxLen := 80
	chunks := SplitMessageCodeFenceAware(text, maxLen)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if len([]rune(chunk)) > maxLen {
			t.Errorf("chunk %d exceeds maxLen (%d): runes=%d", i, maxLen, len([]rune(chunk)))
		}
	}
	for i, chunk := range chunks[:len(chunks)-1] {
		if !strings.HasSuffix(chunk, "```") {
			t.Errorf("chunk %d missing closing fence: %q", i, chunk)
		}
	}
}

func TestSplitMessageCodeFenceAware_UnicodeLines(t *testing.T) {
	line := strings.Repeat("中", 50)
	text := line + "\n" + line
	chunks := SplitMessageCodeFenceAware(text, 60)
	for i, chunk := range chunks {
		if len([]rune(chunk)) > 60 {
			t.Errorf("chunk %d exceeds maxLen in runes: %d", i, len([]rune(chunk)))
		}
	}
}
