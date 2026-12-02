package main

import (
	"bytes"
	"reflect"
	"testing"
)

func encodeFrame(channels []byte, start byte) []byte {
	wire := []byte{255, 0, 0}
	for _, b := range append([]byte{start}, channels...) {
		wire = append(wire, b)
		if b == 255 {
			wire = append(wire, 255)
		}
	}
	return append(wire, 255, 0, 0)
}

func TestPARMRKFramingAndRecovery(t *testing.T) {
	channels := make([]byte, 512)
	copy(channels, []byte{255, 0, 0, 255, 121})
	copy(channels[8:], []byte{0, 255, 0, 128, 154})
	valid := encodeFrame(channels, 0)
	bad := encodeFrame(channels, 0)
	bad = append(bad[:30], append([]byte{255, 0, 42}, bad[30:]...)...)
	wire := bytes.Join([][]byte{
		{34, 42, 66}, // Startup in the middle of a frame.
		encodeFrame(channels[:30], 0),
		encodeFrame(append(channels, 42), 0),
		encodeFrame(channels, 1),
		bad,
		valid,
	}, nil)
	var parser frameParser
	var frames [][]byte
	// Individual bytes put every escape and break across a read boundary.
	for _, b := range wire {
		parser.feed([]byte{b}, func(frame []byte) { frames = append(frames, frame) })
	}
	if len(frames) != 1 || !reflect.DeepEqual(frames[0], channels) {
		t.Fatalf("expected one correctly numbered 512-channel frame, got %d", len(frames))
	}
}
