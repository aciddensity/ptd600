package pd3

import (
	"encoding/hex"
	"testing"
)

func TestParseObservedMainHeader(t *testing.T) {
	data, err := hex.DecodeString("9080306a30000006000000000000ff2180ff5700602c53cebfcdd1010000000046502d4d41494e000000000000000000000000000000000000000000000000005630313032414c4c5f55534100000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	header, err := ParseHeader(data)
	if err != nil {
		t.Fatal(err)
	}
	if header.Component != "FP-MAIN" || header.Version != "V0102ALL_USA" {
		t.Fatalf("unexpected component: %+v", header)
	}
	if header.TargetCode != "000006" || header.PayloadLength != 0x57ff80 {
		t.Fatalf("unexpected target or payload length: %+v", header)
	}
	if !header.PTD600Compatible || header.HeaderSHA256 == "" {
		t.Fatalf("header did not validate: %+v", header)
	}
}

func TestParseHeaderRejectsUnknownFormat(t *testing.T) {
	data := make([]byte, HeaderLength)
	data[1] = HeaderLength
	if _, err := ParseHeader(data); err == nil {
		t.Fatal("expected a format error")
	}
}
