package main

import (
	"testing"

	"brother-d600-updater/internal/ptouch"
)

func TestAnalyzeTransferProbeDecodesTwoStatusRecords(t *testing.T) {
	first := make([]byte, ptouch.StatusLength)
	first[0], first[1], first[2] = 0x81, ptouch.StatusLength, 0x42
	first[3], first[4], first[5] = 0x30, 0x6a, 0x30
	second := append([]byte(nil), first...)
	second[18] = 1
	packet := append(first, second...)

	probe := analyzeTransferProbe(packet)
	if probe.PacketLength != 64 || len(probe.Records) != 2 || probe.TrailingHex != "" {
		t.Fatalf("unexpected probe framing: %+v", probe)
	}
	if probe.Records[0].Status == nil || probe.Records[0].Status.StatusType != 0 {
		t.Fatalf("first status was not decoded: %+v", probe.Records[0])
	}
	if probe.Records[1].Status == nil || probe.Records[1].Status.StatusType != 1 {
		t.Fatalf("second status was not decoded: %+v", probe.Records[1])
	}
}

func TestValidateUpdateRequestRequiresMatchingSerialConfirmation(t *testing.T) {
	tests := []struct {
		name         string
		serial       string
		confirmation string
		wantError    bool
	}{
		{name: "matching", serial: "000M6Z291871", confirmation: "000M6Z291871"},
		{name: "missing serial", confirmation: "000M6Z291871", wantError: true},
		{name: "missing confirmation", serial: "000M6Z291871", wantError: true},
		{name: "different confirmation", serial: "000M6Z291871", confirmation: "another-device", wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateUpdateRequest(test.serial, test.confirmation)
			if (err != nil) != test.wantError {
				t.Fatalf("validateUpdateRequest(%q, %q) error = %v; wantError=%v", test.serial, test.confirmation, err, test.wantError)
			}
		})
	}
}
