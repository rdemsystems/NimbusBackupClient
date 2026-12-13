package pbscommon

import (
	"bytes"
	"crypto/rand"
	"testing"
)

// Flush and flushPayload hand on every byte in order, in blocks of at most
// 64 KiB, and allocate nothing of their own (a 64 KiB block for each flush
// was 64 KiB for every file of a backup, issue #180).
func TestFlushHandsOnTheBuffer(t *testing.T) {
	data := make([]byte, 200*1024+123)
	rand.Read(data)
	a := &PXARArchive{}
	var meta, payload []byte
	biggest := 0
	a.WriteCB = func(b []byte) error {
		biggest = max(biggest, len(b))
		meta = append(meta, b...)
		return nil
	}
	a.PayloadWriteCB = func(b []byte) error {
		biggest = max(biggest, len(b))
		payload = append(payload, b...)
		return nil
	}
	a.buffer.Write(data)
	a.payloadBuffer.Write(data[:1000])
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.flushPayload(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(meta, data) || !bytes.Equal(payload, data[:1000]) || a.pos != uint64(len(data)) || a.payloadPos != 1000 {
		t.Fatalf("handed on %d and %d bytes, positions %d and %d", len(meta), len(payload), a.pos, a.payloadPos)
	}
	if biggest > 64*1024 {
		t.Fatalf("a block of %d bytes", biggest)
	}
	allocs := testing.AllocsPerRun(20, func() {
		meta, payload = meta[:0], payload[:0]
		a.buffer.Write(data)
		a.payloadBuffer.Write(data)
		_ = a.Flush()
		_ = a.flushPayload()
	})
	if allocs > 0 {
		t.Fatalf("%.1f allocations a flush", allocs)
	}
	if !bytes.Equal(meta, data) || !bytes.Equal(payload, data) {
		t.Fatal("bytes handed on differ")
	}
}
