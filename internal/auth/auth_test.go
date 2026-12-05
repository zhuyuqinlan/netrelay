package auth

import (
	"strings"
	"testing"
)

func TestProofAndVerify(t *testing.T) {
	token, err := GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	nonce, err := GenerateNonce()
	if err != nil {
		t.Fatal(err)
	}
	proof, err := Proof(token, "dev_abc", nonce, 123)
	if err != nil {
		t.Fatal(err)
	}
	if !Verify(token, "dev_abc", nonce, proof, 123) {
		t.Fatal("verify failed")
	}
	if Verify(token, "dev_other", nonce, proof, 123) {
		t.Fatal("device mismatch accepted")
	}
	if Verify(token, "dev_abc", nonce, proof, 124) {
		t.Fatal("timestamp mismatch accepted")
	}
}

func TestGeneratedFormats(t *testing.T) {
	id, err := GenerateDeviceID()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(id, "dev_") || len(id) != 30 {
		t.Fatalf("bad device id %q", id)
	}
	if strings.ToLower(id) != id {
		t.Fatalf("device id not lowercase: %q", id)
	}
	token, _ := GenerateToken()
	if len(token) != 43 {
		t.Fatalf("bad token length %d", len(token))
	}
	nonce, _ := GenerateNonce()
	if len(nonce) != 22 {
		t.Fatalf("bad nonce length %d", len(nonce))
	}
	sid, _ := GenerateSessionID()
	if !strings.HasPrefix(sid, "sess_") || len(sid) != 31 {
		t.Fatalf("bad session id %q", sid)
	}
}

func TestDecodeToken(t *testing.T) {
	if _, err := DecodeToken("short"); err == nil {
		t.Fatal("expected error")
	}
}
