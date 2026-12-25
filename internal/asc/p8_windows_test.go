package asc

import (
	"bytes"
	"testing"
)

func TestParseP8WithBOMAndCRLF(t *testing.T) {
	k, p := testKey(t)
	p = bytes.ReplaceAll(p, []byte("\n"), []byte("\r\n"))
	p = append([]byte{0xEF, 0xBB, 0xBF}, p...)
	got, err := ParseP8(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.D.Cmp(k.D) != 0 {
		t.Fatal("parsed key differs")
	}
}
