package ptouch

import (
	"encoding/hex"
	"testing"
)

func TestParseExtendedFileList(t *testing.T) {
	data := make([]byte, 2*ExtendedFileRecordLength)
	data[0] = 0x90
	data[ExtendedFileRecordLength] = 0x91

	list, err := ParseExtendedFileList(2, data)
	if err != nil {
		t.Fatal(err)
	}
	if list.Count != 2 || len(list.Records) != 2 {
		t.Fatalf("unexpected list size: %+v", list)
	}
	if list.Records[0].RawHex[:2] != "90" || list.Records[1].RawHex[:2] != "91" {
		t.Fatalf("records were not split correctly: %+v", list.Records)
	}
}

func TestParseExtendedFileListRejectsMismatch(t *testing.T) {
	if _, err := ParseExtendedFileList(1, make([]byte, ExtendedFileRecordLength-1)); err == nil {
		t.Fatal("expected a response-length error")
	}
}

func TestParseObservedExtendedFileListRecord(t *testing.T) {
	record, err := hex.DecodeString("9080306a30000006000000000000ff2180ff5700602c53cebfcdd1010000000046502d4d41494e000000000000000000000000000000000000000000000000005630313032414c4c5f55534100000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	list, err := ParseExtendedFileList(1, record)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := list.Records[0].Descriptor
	if descriptor == nil {
		t.Fatalf("descriptor was not decoded: %s", list.Records[0].DescriptorError)
	}
	if descriptor.Component != "FP-MAIN" || descriptor.Version != "V0102ALL_USA" {
		t.Fatalf("unexpected installed component: %+v", descriptor)
	}
	if descriptor.TargetCode != "000006" || descriptor.PayloadLength != 0x57ff80 {
		t.Fatalf("unexpected target or payload length: %+v", descriptor)
	}
}
