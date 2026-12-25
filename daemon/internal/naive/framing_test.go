package naive

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestWriteFrameThenFrameReaderRoundTrips(t *testing.T) {
	var buf bytes.Buffer
	payload := []byte("wireguard datagram bytes")

	if err := WriteFrame(&buf, payload); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}

	got, err := NewFrameReader(&buf).Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("Next = %q, want %q", got, payload)
	}
}

func TestWriteFrameRejectsOversizedPayload(t *testing.T) {
	var buf bytes.Buffer
	oversized := make([]byte, 65536) // one over the 2-byte length prefix's max

	if err := WriteFrame(&buf, oversized); err == nil {
		t.Fatalf("WriteFrame should reject a 65536-byte payload, got nil error")
	}
}

// countingReader hands over everything it has on each Read, as a socket does.
type countingReader struct {
	bytes.Buffer
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	return c.Buffer.Read(p)
}

func TestFrameReaderTakesWaitingFramesInOneRead(t *testing.T) {
	src := &countingReader{}
	sizes := []int{1412, 0, 148, maxSaneFramePayload, 1}
	for i, size := range sizes {
		if err := WriteFrame(src, bytes.Repeat([]byte{byte(i + 1)}, size)); err != nil {
			t.Fatal(err)
		}
	}
	frames := NewFrameReader(src)
	for i, size := range sizes {
		got, err := frames.Next()
		if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{byte(i + 1)}, size)) {
			t.Fatalf("frame %d: %d bytes, %v; want the %d written", i, len(got), err, size)
		}
	}
	if src.reads != 1 {
		t.Fatalf("%d reads for %d waiting frames, want 1", src.reads, len(sizes))
	}
	if _, err := frames.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v at the end of the stream, want io.EOF", err)
	}
}

func TestFrameReaderRefusesWhatCannotBeAFrame(t *testing.T) {
	for name, stream := range map[string][]byte{
		"length over the sane max": append([]byte{0x10, 0x01}, make([]byte, 5000)...),
		"truncated header":         {0x00},
		"truncated payload":        {0x00, 0x05, 1, 2},
	} {
		if payload, err := NewFrameReader(bytes.NewReader(stream)).Next(); err == nil {
			t.Errorf("%s: read a frame of %d bytes", name, len(payload))
		}
	}
}
