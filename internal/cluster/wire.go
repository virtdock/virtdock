package cluster

import (
	"bytes"
	"errors"
)

// Encode turns a message into bytes for a backend that carries opaque
// payloads: topic, newline, sender, newline, data. Topics and instance
// IDs never contain newlines.
func Encode(m Message) []byte {
	b := make([]byte, 0, len(m.Topic)+len(m.From)+2+len(m.Data))
	b = append(b, m.Topic...)
	b = append(b, '\n')
	b = append(b, m.From...)
	b = append(b, '\n')
	return append(b, m.Data...)
}

// Decode is the reverse of Encode.
func Decode(b []byte) (Message, error) {
	topic, rest, ok := bytes.Cut(b, []byte{'\n'})
	if !ok {
		return Message{}, errors.New("cluster: malformed message")
	}
	from, data, ok := bytes.Cut(rest, []byte{'\n'})
	if !ok {
		return Message{}, errors.New("cluster: malformed message")
	}
	m := Message{Topic: string(topic), From: string(from)}
	if len(data) > 0 {
		m.Data = bytes.Clone(data)
	}
	return m, nil
}
