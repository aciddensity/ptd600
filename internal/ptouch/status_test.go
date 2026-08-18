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
	if status.ModeDescription != "not_specified" {
		t.Fatalf("mode description = %q; want not_specified", status.ModeDescription)
	}
	if status.StatusTypeDescription != "reply_to_status_request" {
		t.Fatalf("status type description = %q", status.StatusTypeDescription)
	}
	if status.PhaseDescription != "idle_reception_possible" || status.State != "idle" || !status.ReadyForCommands {
		t.Fatalf("unexpected decoded state: %+v", status)
	}
	if status.ErrorDescription != "none" {
		t.Fatalf("error description = %q; want none", status.ErrorDescription)
	}
}

func TestParsePrintingStatus(t *testing.T) {
	data := make([]byte, StatusLength)
	data[0] = 0x80
	data[1] = StatusLength
	data[2] = 0x42
	copy(data[3:6], pd3.PTD600Identity[:])
	data[18] = 6
	data[19] = 1

	status, err := ParseStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	if status.StatusTypeDescription != "phase_change" || status.PhaseDescription != "printing" {
		t.Fatalf("unexpected descriptions: %+v", status)
	}
	if status.State != "printing" || status.ReadyForCommands {
		t.Fatalf("unexpected printing state: %+v", status)
	}
}

func TestParseStatusPreservesUnknownValues(t *testing.T) {
	data := make([]byte, StatusLength)
	data[0] = 0x81
	data[1] = StatusLength
	data[2] = 0x42
	copy(data[3:6], pd3.PTD600Identity[:])
	data[8] = 0x80
	data[9] = 0x40
	data[15] = 0x7f
	data[18] = 0x22
	data[19] = 0x7e
	data[20] = 0x12
	data[21] = 0x34

	status, err := ParseStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	if status.ErrorDescription != "unknown_error_1_0x80,unknown_error_2_0x40" || status.ModeDescription != "unknown_0x7f" {
		t.Fatalf("unexpected unknown descriptions: %+v", status)
	}
	if status.StatusTypeDescription != "reserved_0x22" || status.PhaseDescription != "unknown_phase_0x7e_4660" {
		t.Fatalf("unexpected unknown status values: %+v", status)
	}
	if status.State != "error" || status.ReadyForCommands {
		t.Fatalf("unexpected unknown state: %+v", status)
	}
}

func TestParseStatusDecodesKnownRelatedModelErrorBits(t *testing.T) {
	data := make([]byte, StatusLength)
	data[0] = 0x81
	data[1] = StatusLength
	data[2] = 0x42
	copy(data[3:6], pd3.PTD600Identity[:])
	data[8] = 0x05
	data[9] = 0x10

	status, err := ParseStatus(data)
	if err != nil {
		t.Fatal(err)
	}
	want := "no_media,cutter_jam,cover_open"
	if status.ErrorDescription != want {
		t.Fatalf("error description = %q; want %q", status.ErrorDescription, want)
	}
}

func TestParseStatusRejectsWrongLength(t *testing.T) {
	if _, err := ParseStatus(make([]byte, StatusLength-1)); err == nil {
		t.Fatal("expected an error for a short status response")
	}
}
