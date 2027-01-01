package ingest

// Document is a source file to be indexed.
type Document struct {
	// Path identifies the document. It must be relative to the ingested folder and
	// slash-separated, so that IDs are the same on every machine.
	Path    string
	Content string
}

// Chunk is a piece of a document, as stored in the vector store.
type Chunk struct {
	ID      string // UUID derived from the document path and Index
	DocPath string
	DocHash string // SHA-256 of the whole document
	Index   int
	Heading string // heading path, e.g. "Leave > Vacation"; may be empty
	Text    string
	Vector  []float32
}
