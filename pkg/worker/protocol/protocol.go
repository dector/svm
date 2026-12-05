// Package protocol defines the initial JSON wire format shared by both endpoints.
// Keep wire types here, not in the REPL-facing execution interface.
package protocol

import (
	"encoding/json"
	"fmt"
	"io"

	"svm/pkg/execution"
)

const Version = 2

const (
	Hello   = "hello"
	Accept  = "accept"
	Ready   = "ready"
	Execute = "execute"
	Result  = "result"
	Error   = "error"
)

// Message is the current envelope. The hello/accept bootstrap must remain readable
// across incompatible operation versions so mismatches can be reported clearly.
type Message struct {
	Type               string             `json:"type"`
	MaxProtocolVersion int                `json:"max_protocol_version,omitempty"`
	ProtocolVersion    int                `json:"protocol_version,omitempty"`
	Request            *execution.Request `json:"request,omitempty"`
	Result             *execution.Result  `json:"result,omitempty"`
	Error              string             `json:"error,omitempty"`
}

// Codec keeps serialization replaceable independently of session behavior.
// Send and Receive must not be called concurrently in the same direction.
type Codec interface {
	Send(Message) error
	Receive() (Message, error)
}

type jsonCodec struct {
	encoder *json.Encoder
	decoder *json.Decoder
}

// NewJSON uses newline-delimited JSON objects. Stdout must contain only protocol
// traffic; worker diagnostics belong on stderr.
func NewJSON(r io.Reader, w io.Writer) Codec {
	return &jsonCodec{encoder: json.NewEncoder(w), decoder: json.NewDecoder(r)}
}

func (c *jsonCodec) Send(m Message) error { return c.encoder.Encode(m) }
func (c *jsonCodec) Receive() (Message, error) {
	var m Message
	if err := c.decoder.Decode(&m); err != nil {
		return Message{}, fmt.Errorf("read worker message: %w", err)
	}
	return m, nil
}
