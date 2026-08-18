package main

import "testing"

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
