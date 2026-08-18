package updates

import (
	"encoding/binary"
	"testing"
	"time"

	"brother-d600-updater/internal/pd3"
)

func TestParsePD3(t *testing.T) {
	payload := []byte{1, 2, 3, 4}
	data := make([]byte, pd3.HeaderLength+len(payload))
	data[0] = 0x90
	data[1] = pd3.HeaderLength
	copy(data[2:5], []byte{0x30, 0x6a, 0x30})
	copy(data[5:8], []byte{0x00, 0x00, 0x06})
	binary.LittleEndian.PutUint32(data[0x10:0x14], uint32(len(payload)))
	wantTime := time.Date(2020, 11, 25, 2, 9, 15, 0, time.UTC)
	filetime := uint64(wantTime.Unix())*10_000_000 + 116444736000000000
	binary.LittleEndian.PutUint64(data[0x14:0x1c], filetime)
	copy(data[0x20:0x40], "FP-MAIN")
	copy(data[0x40:0x80], "V0104ALL_USA")
	copy(data[pd3.HeaderLength:], payload)

	image, err := parsePD3("firmware.PD3", data)
	if err != nil {
		t.Fatal(err)
	}
	if image.Component != "FP-MAIN" || image.Version != "V0104ALL_USA" {
		t.Fatalf("unexpected component/version: %q %q", image.Component, image.Version)
	}
	if !image.PTD600Compatible {
		t.Fatal("expected PT-D600 compatibility")
	}
	if image.BuildTimestamp != "2020-11-25T02:09:15Z" {
		t.Fatalf("timestamp = %q", image.BuildTimestamp)
	}
	if len(image.Descriptor) != pd3.HeaderLength || len(image.Payload) != len(payload) {
		t.Fatalf("transfer bytes were not retained: descriptor=%d payload=%d", len(image.Descriptor), len(image.Payload))
	}
}

func TestParsePD3RejectsLengthMismatch(t *testing.T) {
	data := make([]byte, pd3.HeaderLength)
	data[0] = 0x90
	data[1] = pd3.HeaderLength
	binary.LittleEndian.PutUint32(data[0x10:0x14], 1)

	if _, err := parsePD3("bad.PD3", data); err == nil {
		t.Fatal("expected a payload-length error")
	}
}
