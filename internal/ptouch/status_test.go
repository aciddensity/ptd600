package ptouch

import (
	"testing"

	"brother-d600-updater/internal/pd3"
)

func TestParseStatus(t *testing.T) {
	data := make([]byte, StatusLength)
	data[0] = 0x81
	data[1] = StatusLength
	data[2] = 0x42
	copy(data[3:6], pd3.PTD600Identity[:])
	data[18] = 1
	data[24] = 0x80
	data[25] = 0x00
	data[26] = 0x01

	status, err := ParseStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	if !status.HeaderValid {
		t.Fatal("expected a valid Brother status header")
	}
	if !status.PTD600Identity || status.DeviceIdentity != "306a30" {
		t.Fatalf("unexpected device identity: %q", status.DeviceIdentity)
	}
	if status.RequestedBytes != 0x10080 {
		t.Fatalf("requested bytes = %#x; want %#x", status.RequestedBytes, 0x10080)
	}
}

func TestParseObservedPTD600Status(t *testing.T) {
	data := []byte{
		0x81, 0x20, 0x42, 0x30, 0x6a, 0x30, 0x01, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	status, err := ParseStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	if !status.HeaderValid || !status.PTD600Identity {
		t.Fatalf("observed response did not validate: %+v", status)
	}
	if status.StatusType != 0 || status.RequestedBytes != 0 {
		t.Fatalf("unexpected idle transfer state: %+v", status)
	}
}

func TestParseStatusRejectsWrongLength(t *testing.T) {
	if _, err := ParseStatus(make([]byte, StatusLength-1)); err == nil {
		t.Fatal("expected an error for a short status response")
	}
}
