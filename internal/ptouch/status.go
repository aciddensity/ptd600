package ptouch

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"

	"brother-d600-updater/internal/pd3"
)

const StatusLength = 32

type Status struct {
	RawHex         string `json:"raw_hex"`
	Marker         byte   `json:"marker"`
	PacketLength   byte   `json:"packet_length"`
	BrotherCode    byte   `json:"brother_code"`
	DeviceIdentity string `json:"device_identity"`
	PTD600Identity bool   `json:"pt_d600_identity"`
	StatusType     byte   `json:"status_type"`
	RequestedBytes uint32 `json:"requested_bytes"`
	HeaderValid    bool   `json:"header_valid"`
}

func ParseStatus(data []byte) (Status, error) {
	if len(data) != StatusLength {
		return Status{}, fmt.Errorf("status response is %d bytes; want %d", len(data), StatusLength)
	}

	return Status{
		RawHex:         hex.EncodeToString(data),
		Marker:         data[0],
		PacketLength:   data[1],
		BrotherCode:    data[2],
		DeviceIdentity: hex.EncodeToString(data[3:6]),
		PTD600Identity: data[3] == pd3.PTD600Identity[0] && data[4] == pd3.PTD600Identity[1] && data[5] == pd3.PTD600Identity[2],
		StatusType:     data[18],
		RequestedBytes: binary.LittleEndian.Uint32(data[24:28]),
		HeaderValid:    (data[0] == 0x80 || data[0] == 0x81) && data[1] == StatusLength && data[2] == 0x42,
	}, nil
}
