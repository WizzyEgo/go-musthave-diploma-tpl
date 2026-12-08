package compress

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func TestEncodeRoundTrip(t *testing.T) {
	payload := []byte(`{"login":"alice","password":"secret"}`)
	compressed, err := Encode(payload)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if err := zr.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload = %q", got)
	}
	if _, err := gzip.NewReader(bytes.NewReader(compressed)); err != nil {
		t.Fatal(err)
	}
}
