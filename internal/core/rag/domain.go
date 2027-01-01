package rag

// Role says who wrote a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one message of a conversation.
type Message struct {
	Role    Role
	Content string
}

// Chunk is a piece of a document that was found for a question.
type Chunk struct {
	DocPath string
	Heading string // heading path, e.g. "Leave > Vacation"; may be empty
	Text    string
	Score   float32 // similarity to the question, at most 1
}
