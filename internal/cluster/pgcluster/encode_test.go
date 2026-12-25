package pgcluster

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"testing"

	"github.com/virtdock/virtdock/internal/cluster"
)

func TestCompressedMessageRoundTrip(t *testing.T) {
	// Too big for a plain notification, small enough once compressed.
	want := cluster.Message{Topic: "node.state", From: "a", Data: bytes.Repeat([]byte("x"), 2*maxPayload)}
	b := &Backend{}
	payload, err := b.encode(context.Background(), want)
	if err != nil {
		t.Fatal(err)
	}
	if payload[0] != kindGzip {
		t.Fatalf("payload kind = %q, want %q", payload[0], kindGzip)
	}
	got, err := b.decode(context.Background(), payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.Topic != want.Topic || got.From != want.From || !bytes.Equal(got.Data, want.Data) {
		t.Errorf("got %s from %s with %d bytes, want the message sent", got.Topic, got.From, len(got.Data))
	}
}

func TestTooBigMessages(t *testing.T) {
	big := make([]byte, maxMessage+1)

	if _, err := (&Backend{}).encode(context.Background(), cluster.Message{Topic: "t", Data: big}); !errors.Is(err, errTooBig) {
		t.Errorf("encode: err = %v, want errTooBig", err)
	}

	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	if _, err := zw.Write(big); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := gunzip(zb.Bytes()); !errors.Is(err, errTooBig) {
		t.Errorf("gunzip: err = %v, want errTooBig", err)
	}
}
