package ingest

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
)

var (
	headingRe = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$`)
	fenceRe   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

// Chunker splits the content of a document into pieces, in order.
// It is not a port: implementations are pure logic without external systems.
type Chunker interface {
	Split(content string) []Piece
}

// MarkdownChunker splits Markdown or plain text into overlapping pieces.
type MarkdownChunker struct {
	size    int
	overlap int
}

// NewMarkdownChunker returns a MarkdownChunker for pieces whose text has at most size
// characters, not counting the heading. Neighbouring pieces of a section
// share up to overlap characters.
func NewMarkdownChunker(size, overlap int) (*MarkdownChunker, error) {
	if overlap < 0 || overlap >= size {
		return nil, errors.New("chunk overlap must be at least 0 and smaller than the chunk size")
	}
	return &MarkdownChunker{size: size, overlap: overlap}, nil
}

// Piece is a part of a document section, before it becomes a Chunk.
type Piece struct {
	Heading string // heading path, e.g. "Leave > Vacation"; may be empty
	Text    string
}

// Split cuts content at its headings, then cuts sections that are too long.
// Sections without text only appear in the heading path of their subsections.
func (c *MarkdownChunker) Split(content string) []Piece {
	var pieces []Piece
	for _, s := range sections(content) {
		for _, text := range c.splitText(s.Text) {
			pieces = append(pieces, Piece{Heading: s.Heading, Text: text})
		}
	}
	return pieces
}

// sections splits content at "#" headings, ignoring those inside fenced code blocks.
func sections(content string) []Piece {
	content = strings.TrimPrefix(content, "\ufeff")
	content = strings.ReplaceAll(content, "\r\n", "\n")

	var (
		result []Piece
		path   [6]string // current heading of each level
		body   []string
		fence  string // opening marker of the current code block
	)
	flush := func() {
		var headings []string
		for _, h := range path {
			if h != "" {
				headings = append(headings, h)
			}
		}
		result = append(result, Piece{
			Heading: strings.Join(headings, " > "),
			Text:    strings.Join(body, "\n"),
		})
		body = nil
	}

	for _, line := range strings.Split(content, "\n") {
		if m := fenceRe.FindStringSubmatch(line); m != nil {
			if fence == "" {
				fence = m[1]
			} else if strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
		} else if m := headingRe.FindStringSubmatch(line); m != nil && fence == "" {
			flush()
			level := len(m[1])
			path[level-1] = m[2]
			clear(path[level:])
			continue
		}
		body = append(body, line)
	}
	flush()
	return result
}

// splitText cuts text into pieces of at most c.size characters.
func (c *MarkdownChunker) splitText(text string) []string {
	runes := []rune(strings.TrimSpace(text))
	var result []string
	for start := 0; start < len(runes); {
		end := len(runes)
		if end-start > c.size {
			end = start + c.cut(runes[start:start+c.size])
		}
		if t := strings.TrimSpace(string(runes[start:end])); t != "" {
			result = append(result, t)
		}
		if end == len(runes) {
			break
		}
		start = c.overlapStart(runes, end)
	}
	return result
}

// cut returns where to end a piece within window: after the last paragraph, line,
// sentence or word, in that order. The result is always greater than c.overlap,
// so that every piece advances.
func (c *MarkdownChunker) cut(window []rune) int {
	// Don't cut in the first half, which would produce tiny pieces.
	lowest := max(len(window)/2, c.overlap+1)

	line, sentence, word := 0, 0, 0
	for i := len(window); i >= lowest && i >= 2; i-- {
		prev, last := window[i-2], window[i-1]
		switch {
		case last == '\n' && prev == '\n':
			return i
		case last == '\n':
			line = max(line, i)
		case unicode.IsSpace(last) && strings.ContainsRune(".!?", prev):
			sentence = max(sentence, i)
		case unicode.IsSpace(last):
			word = max(word, i)
		}
	}
	for _, i := range []int{line, sentence, word} {
		if i > 0 {
			return i
		}
	}
	return len(window)
}

// overlapStart returns where the piece after end starts: up to c.overlap characters
// earlier, at the beginning of a word if there is one.
func (c *MarkdownChunker) overlapStart(runes []rune, end int) int {
	start := end - c.overlap
	if start == end || unicode.IsSpace(runes[start-1]) {
		return start
	}
	for i := start; i < end; i++ {
		if unicode.IsSpace(runes[i]) {
			return i + 1
		}
	}
	return start
}
