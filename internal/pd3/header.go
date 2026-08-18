package pd3

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	HeaderLength      = 0x80
	windowsEpochTicks = uint64(116444736000000000)
)

var PTD600Identity = [3]byte{0x30, 0x6a, 0x30}

type Header struct {
	Format           byte   `json:"format"`
	HeaderLength     byte   `json:"header_length"`
	HeaderSHA256     string `json:"header_sha256"`
	DeviceIdentity   string `json:"device_identity"`
	PTD600Compatible bool   `json:"pt_d600_compatible"`
	TargetCode       string `json:"target_code"`
	IntegrityField   string `json:"integrity_field"`
	PayloadLength    uint32 `json:"payload_length"`
	BuildTimestamp   string `json:"build_timestamp"`
	Component        string `json:"component"`
	Version          string `json:"version"`
}

func ParseHeader(data []byte) (Header, error) {
	if len(data) < HeaderLength {
		return Header{}, fmt.Errorf("descriptor is %d bytes; header requires %d", len(data), HeaderLength)
	}
	if data[0] != 0x90 {
		return Header{}, fmt.Errorf("format byte is %#x; want 0x90", data[0])
	}
	if data[1] != HeaderLength {
		return Header{}, fmt.Errorf("header length is %#x; want %#x", data[1], HeaderLength)
	}

	filetime := binary.LittleEndian.Uint64(data[0x14:0x1c])
	if filetime < windowsEpochTicks {
		return Header{}, fmt.Errorf("build timestamp %#x predates the Windows epoch", filetime)
	}
	unixTicks := filetime - windowsEpochTicks
	buildTimestamp := time.Unix(int64(unixTicks/10_000_000), int64(unixTicks%10_000_000)*100).UTC()
	identity := data[2:5]
	headerHash := sha256.Sum256(data[:HeaderLength])

	return Header{
		Format:           data[0],
		HeaderLength:     data[1],
		HeaderSHA256:     hex.EncodeToString(headerHash[:]),
		DeviceIdentity:   hex.EncodeToString(identity),
		PTD600Compatible: identity[0] == PTD600Identity[0] && identity[1] == PTD600Identity[1] && identity[2] == PTD600Identity[2],
		TargetCode:       hex.EncodeToString(data[5:8]),
		IntegrityField:   hex.EncodeToString(data[0x0c:0x10]),
		PayloadLength:    binary.LittleEndian.Uint32(data[0x10:0x14]),
		BuildTimestamp:   buildTimestamp.Format(time.RFC3339Nano),
		Component:        strings.TrimRight(string(data[0x20:0x40]), "\x00 "),
		Version:          strings.TrimRight(string(data[0x40:0x80]), "\x00 "),
	}, nil
}
