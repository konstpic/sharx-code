package crypto

import "testing"

func TestIncyCrypt1Vector(t *testing.T) {
	got, err := IncyCrypt1WithIV("https://sub.example.com/test-vector", "000102030405060708090a0b")
	if err != nil {
		t.Fatal(err)
	}
	want := "AAECAwQFBgcICQoLNyIQL3rDwRZqnyoD8pGKSLXP6o8NdSXQVSSALNbbUyIr__tWGFUexdIfKvvmDnuDGbmBvuppfNef6aKNZUwOm4c-Sg"
	if got != want {
		t.Fatalf("crypt1 vector mismatch:\n got %s\nwant %s", got, want)
	}
}

func TestIncyCrypt1RandomIV(t *testing.T) {
	a, err := EncryptForIncy("https://sub.example.com/test-vector")
	if err != nil {
		t.Fatal(err)
	}
	b, err := EncryptForIncy("https://sub.example.com/test-vector")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("expected different payloads with random IV")
	}
}
