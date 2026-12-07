package node

import (
	"encoding/binary"
	"testing"
)

func qcow2Header(version uint32, backing uint64, incompat uint64) []byte {
	h := make([]byte, 112)
	copy(h, "QFI\xfb")
	binary.BigEndian.PutUint32(h[4:], version)
	binary.BigEndian.PutUint64(h[8:], backing)
	binary.BigEndian.PutUint64(h[72:], incompat)
	return h
}

func TestQcow2SelfContained(t *testing.T) {
	if err := qcow2SelfContained(qcow2Header(3, 0, 0)); err != nil {
		t.Fatalf("plain image refused: %v", err)
	}
	if qcow2SelfContained(qcow2Header(3, 0x200, 0)) == nil {
		t.Fatal("backing file accepted")
	}
	if qcow2SelfContained(qcow2Header(3, 0, 1<<2)) == nil {
		t.Fatal("external data file accepted")
	}
	if qcow2SelfContained(qcow2Header(2, 0, 1<<2)) != nil {
		t.Fatal("v2 has no incompatible feature bits")
	}
	if qcow2SelfContained([]byte("QFI\xfb")) == nil {
		t.Fatal("truncated header accepted")
	}
}
