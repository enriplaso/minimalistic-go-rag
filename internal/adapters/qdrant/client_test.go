package qdrant

import "testing"

func TestNewClientRejectsInvalidAddress(t *testing.T) {
	for _, addr := range []string{"", "qdrant", "qdrant:http", "http://qdrant:6334", "qdrant:99999"} {
		if _, err := NewClient(addr); err == nil {
			t.Errorf("%q: expected an error", addr)
		}
	}
}
