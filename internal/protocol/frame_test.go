package protocol

import (
	"bytes"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	msg, err := AppendFrame(nil, Frame{Type: TypeData, StreamID: 3, Payload: []byte("hello")})
	if err != nil {
		t.Fatal(err)
	}
	msg, err = AppendFrame(msg, Frame{Type: TypeCloseStream, StreamID: 3, Flags: FlagFIN})
	if err != nil {
		t.Fatal(err)
	}
	frames, err := DecodeFrames(msg)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 {
		t.Fatalf("got %d frames", len(frames))
	}
	if frames[0].Type != TypeData || frames[0].StreamID != 3 || !bytes.Equal(frames[0].Payload, []byte("hello")) {
		t.Fatalf("unexpected data frame: %+v", frames[0])
	}
	if frames[1].Type != TypeCloseStream || frames[1].Flags != FlagFIN {
		t.Fatalf("unexpected close frame: %+v", frames[1])
	}
}

func TestDecodeRejects(t *testing.T) {
	good, _ := EncodeFrame(Frame{Type: TypeData, StreamID: 1, Payload: []byte("x")})
	tests := []struct {
		name string
		in   []byte
	}{
		{"empty", nil},
		{"truncated header", good[:HeaderSize-1]},
		{"bad version", append([]byte{9}, good[1:]...)},
		{"truncated payload", good[:len(good)-1]},
		{"control with stream id", func() []byte {
			b, _ := EncodeFrame(Frame{Type: TypeHeartbeat, Payload: []byte("{}")})
			b[7] = 1
			return b
		}()},
		{"data without stream", func() []byte {
			b, _ := EncodeFrame(Frame{Type: TypeData, StreamID: 1, Payload: []byte("x")})
			for i := 4; i < 8; i++ {
				b[i] = 0
			}
			return b
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := DecodeFrames(tt.in); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestFrameValidation(t *testing.T) {
	tooBig := make([]byte, MaxDataPayload+1)
	cases := []Frame{
		{Type: TypeData, StreamID: 1, Payload: tooBig},
		{Type: TypeData, StreamID: 1},
		{Type: TypeCloseStream, StreamID: 1, Payload: []byte("x"), Flags: FlagFIN},
		{Type: TypeCloseStream, StreamID: 1, Flags: 0},
		{Type: TypeCloseStream, StreamID: 1, Flags: FlagFIN | FlagRST},
		{Type: TypeWindowUpdate, StreamID: 1, Payload: []byte{0}},
		{Type: TypeData, StreamID: 1, Payload: []byte("x"), Flags: FlagRST},
		{Type: Type(0x99), StreamID: 1},
	}
	for i, f := range cases {
		if err := f.Validate(); err == nil {
			t.Errorf("case %d: expected error for %+v", i, f)
		}
	}
}

func TestWindowUpdate(t *testing.T) {
	p := WindowUpdatePayload(4096)
	got, err := DecodeWindowUpdate(p)
	if err != nil || got != 4096 {
		t.Fatalf("got %d, %v", got, err)
	}
}

func TestServiceIDDeterministic(t *testing.T) {
	a := ServiceID("dev_abc", "web")
	if a != ServiceID("dev_abc", "web") {
		t.Fatal("not deterministic")
	}
	if a == ServiceID("dev_abc", "web2") {
		t.Fatal("collision")
	}
	if len(a) != 24 {
		t.Fatalf("unexpected length %d", len(a))
	}
}

func FuzzDecodeFrames(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{1, 0, 0, 0})
	valid, _ := EncodeFrame(Frame{Type: TypeData, StreamID: 1, Payload: []byte("hello")})
	f.Add(valid)
	f.Fuzz(func(t *testing.T, b []byte) {
		frames, err := DecodeFrames(b)
		if err != nil {
			return
		}
		for _, fr := range frames {
			if err := fr.Validate(); err != nil {
				t.Fatalf("decoded frame fails validation: %v", err)
			}
			if _, err := EncodeFrame(fr); err != nil {
				t.Fatalf("re-encode failed: %v", err)
			}
		}
	})
}
