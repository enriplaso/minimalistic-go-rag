package qdrant

import (
	"fmt"
	"net"
	"strconv"

	"github.com/qdrant/go-client/qdrant"
)

// NewClient connects to Qdrant at addr, e.g. "qdrant:6334".
func NewClient(addr string) (*qdrant.Client, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("qdrant address: %w", err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("qdrant address %s: invalid port", addr)
	}
	return qdrant.NewClient(&qdrant.Config{Host: host, Port: int(port)})
}
