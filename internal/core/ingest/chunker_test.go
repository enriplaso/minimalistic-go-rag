package ingest

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func mustChunker(t *testing.T, size, overlap int) *MarkdownChunker {
	t.Helper()
	c, err := NewMarkdownChunker(size, overlap)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewMarkdownChunkerRejectsInvalidSettings(t *testing.T) {
	for _, tt := range [][2]int{{0, 0}, {100, 100}, {100, -1}} {
		if _, err := NewMarkdownChunker(tt[0], tt[1]); err == nil {
			t.Errorf("NewMarkdownChunker(%d, %d): expected an error", tt[0], tt[1])
		}
	}
}

func TestSplitSections(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []Piece
	}{
		{"empty", " \n\n", nil},
		{"plain text", "Hello.\n\nWorld.", []Piece{{"", "Hello.\n\nWorld."}}},
		{
			"heading path",
			"Intro\n# Leave\n## Vacation\n30 days\n## Sick ##\nCall us\n# Travel\nBy train",
			[]Piece{
				{"", "Intro"},
				{"Leave > Vacation", "30 days"},
				{"Leave > Sick", "Call us"},
				{"Travel", "By train"},
			},
		},
		{"BOM and CRLF", "\ufeff# Title\r\na\r\nb\r\n", []Piece{{"Title", "a\nb"}}},
		{"not a heading", "#hashtag", []Piece{{"", "#hashtag"}}},
		{
			"comment in code block",
			"# Setup\n````sh\n```\n# comment\n````\n# Next\ntext",
			[]Piece{{"Setup", "````sh\n```\n# comment\n````"}, {"Next", "text"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustChunker(t, 100, 10).Split(tt.content); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSplitTextPrefersNaturalBreaks(t *testing.T) {
	tests := []struct{ name, text, wantFirst string }{
		{"paragraph", "aaa bbb ccc\n\nddd. e\nf ggg hhh", "aaa bbb ccc"},
		{"line", "aaa bbb ccc\nddd. eee fff ggg", "aaa bbb ccc"},
		{"sentence", "aaa bbb ccc. ddd eee fff ggg", "aaa bbb ccc."},
		{"word", "aaa bbb ccc ddd eeeeeeeee", "aaa bbb ccc ddd"},
		{"no break", strings.Repeat("a", 30), strings.Repeat("a", 20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustChunker(t, 20, 0).splitText(tt.text)[0]; got != tt.wantFirst {
				t.Errorf("got %q, want %q", got, tt.wantFirst)
			}
		})
	}
}

func TestSplitTextOverlaps(t *testing.T) {
	got := mustChunker(t, 20, 8).splitText("one two three four five six seven")
	want := []string{"one two three four", "four five six seven"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSplitTextKeepsEveryWordWithinTheLimit(t *testing.T) {
	var words []string
	for i := range 300 {
		words = append(words, fmt.Sprintf("Größe%d.", i))
	}
	text := strings.Join(words, " ")

	for _, tt := range [][2]int{{50, 0}, {50, 10}, {50, 49}, {1500, 200}} {
		chunks := mustChunker(t, tt[0], tt[1]).splitText(text)
		for _, c := range chunks {
			if n := utf8.RuneCountInString(c); n > tt[0] {
				t.Errorf("size %d, overlap %d: chunk has %d characters", tt[0], tt[1], n)
			}
		}
		all := " " + strings.Join(chunks, " ") + " "
		for _, w := range words {
			if !strings.Contains(all, " "+w+" ") {
				t.Errorf("size %d, overlap %d: %s is missing", tt[0], tt[1], w)
			}
		}
	}
}
