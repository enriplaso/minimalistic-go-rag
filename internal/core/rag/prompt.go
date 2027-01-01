package rag

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxHistoryChars limits how much of the conversation is sent to the model, because
// documents, history, question and answer must fit into its context window.
const maxHistoryChars = 1500

const systemPrompt = `You are the assistant of %s. You answer questions using only the documents in the user's message.
- If the documents do not contain the answer, say that you could not find it in the documents. Never guess.
- Answer in the language of the question, even if the documents are in another language.
- Be brief and precise.`

// reminder repeats the main rules of the system prompt after the question, because small
// models otherwise tend to answer from their own knowledge.
const reminder = "Answer only from the documents above, in the same language as the question."

// buildPrompt returns the messages for the model. The documents are placed next to the
// question, since small models tend to ignore text that is further away.
func buildPrompt(company, question string, history []Message, chunks []Chunk) []Message {
	msgs := []Message{{Role: RoleSystem, Content: fmt.Sprintf(systemPrompt, company)}}
	msgs = append(msgs, recent(history)...)

	var b strings.Builder
	b.WriteString("Documents:\n\n")
	if len(chunks) == 0 {
		b.WriteString("(no matching documents)\n\n")
	}
	for _, c := range chunks {
		b.WriteString("[" + c.DocPath)
		if c.Heading != "" {
			b.WriteString(": " + c.Heading)
		}
		b.WriteString("]\n" + c.Text + "\n\n")
	}
	b.WriteString("Question: " + question + "\n\n" + reminder)
	return append(msgs, Message{Role: RoleUser, Content: b.String()})
}

// recent returns the latest messages that fit into maxHistoryChars.
func recent(history []Message) []Message {
	chars := 0
	for i := len(history) - 1; i >= 0; i-- {
		chars += utf8.RuneCountInString(history[i].Content)
		if chars > maxHistoryChars {
			return history[i+1:]
		}
	}
	return history
}
