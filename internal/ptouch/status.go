package ptouch

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"brother-d600-updater/internal/pd3"
)

const StatusLength = 32

type Status struct {
	RawHex                  string   `json:"raw_hex"`
	Marker                  byte     `json:"marker"`
	PacketLength            byte     `json:"packet_length"`
	BrotherCode             byte     `json:"brother_code"`
	DeviceIdentity          string   `json:"device_identity"`
	PTD600Identity          bool     `json:"pt_d600_identity"`
	ErrorInformation1       byte     `json:"error_information_1"`
	ErrorInformation2       byte     `json:"error_information_2"`
	Errors                  []string `json:"errors"`
	ErrorDescription        string   `json:"error_description"`
	MediaWidthMM            byte     `json:"media_width_mm"`
	MediaType               byte     `json:"media_type"`
	MediaTypeDescription    string   `json:"media_type_description"`
	Mode                    byte     `json:"mode"`
	ModeDescription         string   `json:"mode_description"`
	MediaLengthMM           byte     `json:"media_length_mm"`
	StatusType              byte     `json:"status_type"`
	StatusTypeDescription   string   `json:"status_type_description"`
	PhaseType               byte     `json:"phase_type"`
	PhaseNumber             uint16   `json:"phase_number"`
	PhaseDescription        string   `json:"phase_description"`
	NotificationNumber      byte     `json:"notification_number"`
	NotificationDescription string   `json:"notification_description"`
	ExpansionBytes          byte     `json:"expansion_bytes"`
	RequestedBytes          uint32   `json:"requested_bytes"`
	State                   string   `json:"state"`
	ReadyForCommands        bool     `json:"ready_for_commands"`
	HeaderValid             bool     `json:"header_valid"`
}

func ParseStatus(data []byte) (Status, error) {
	if len(data) != StatusLength {
		return Status{}, fmt.Errorf("status response is %d bytes; want %d", len(data), StatusLength)
	}

	status := Status{
		RawHex:             hex.EncodeToString(data),
		Marker:             data[0],
		PacketLength:       data[1],
		BrotherCode:        data[2],
		DeviceIdentity:     hex.EncodeToString(data[3:6]),
		PTD600Identity:     data[3] == pd3.PTD600Identity[0] && data[4] == pd3.PTD600Identity[1] && data[5] == pd3.PTD600Identity[2],
		ErrorInformation1:  data[8],
		ErrorInformation2:  data[9],
		MediaWidthMM:       data[10],
		MediaType:          data[11],
		Mode:               data[15],
		MediaLengthMM:      data[17],
		StatusType:         data[18],
		PhaseType:          data[19],
		PhaseNumber:        binary.BigEndian.Uint16(data[20:22]),
		NotificationNumber: data[22],
		ExpansionBytes:     data[23],
		RequestedBytes:     binary.LittleEndian.Uint32(data[24:28]),
		HeaderValid:        (data[0] == 0x80 || data[0] == 0x81) && data[1] == StatusLength && data[2] == 0x42,
	}

	status.Errors = decodeErrors(status.ErrorInformation1, status.ErrorInformation2)
	if len(status.Errors) == 0 {
		status.ErrorDescription = "none"
	} else {
		status.ErrorDescription = strings.Join(status.Errors, ",")
	}
	status.MediaTypeDescription = describeMediaType(status.MediaType)
	if status.Mode == 0 {
		status.ModeDescription = "not_specified"
	} else {
		status.ModeDescription = fmt.Sprintf("unknown_0x%02x", status.Mode)
	}
	status.StatusTypeDescription = describeStatusType(status.StatusType)
	status.PhaseDescription = describePhase(status.PhaseType, status.PhaseNumber)
	switch status.NotificationNumber {
	case 0:
		status.NotificationDescription = "none"
	case 1:
		status.NotificationDescription = "cover_open"
	case 2:
		status.NotificationDescription = "cover_closed"
	default:
		status.NotificationDescription = fmt.Sprintf("unknown_0x%02x", status.NotificationNumber)
	}
	status.State = deriveState(status)
	status.ReadyForCommands = status.State == "idle"

	return status, nil
}

func decodeErrors(errorInformation1, errorInformation2 byte) []string {
	errors := make([]string, 0, 4)
	for _, errorBit := range []struct {
		set  bool
		name string
	}{
		{errorInformation1&0x01 != 0, "no_media"},
		{errorInformation1&0x04 != 0, "cutter_jam"},
		{errorInformation1&0x08 != 0, "weak_batteries"},
		{errorInformation1&0x40 != 0, "high_voltage_adapter"},
		{errorInformation2&0x01 != 0, "wrong_media"},
		{errorInformation2&0x10 != 0, "cover_open"},
		{errorInformation2&0x20 != 0, "overheating"},
	} {
		if errorBit.set {
			errors = append(errors, errorBit.name)
		}
	}
	if unknown := errorInformation1 &^ 0x4d; unknown != 0 {
		errors = append(errors, fmt.Sprintf("unknown_error_1_0x%02x", unknown))
	}
	if unknown := errorInformation2 &^ 0x31; unknown != 0 {
		errors = append(errors, fmt.Sprintf("unknown_error_2_0x%02x", unknown))
	}
	return errors
}

func describeMediaType(mediaType byte) string {
	switch mediaType {
	case 0x00:
		return "no_media"
	case 0x01:
		return "laminated_tape"
	case 0x03:
		return "non_laminated_tape"
	case 0x11:
		return "heat_shrink_tube"
	case 0x17:
		return "heat_shrink_tube_3_to_1"
	case 0xff:
		return "incompatible_tape"
	default:
		return fmt.Sprintf("unknown_0x%02x", mediaType)
	}
}

func describeStatusType(statusType byte) string {
	switch statusType {
	case 0:
		return "reply_to_status_request"
	case 1:
		return "completion_or_transfer_acknowledgement"
	case 2:
		return "error"
	case 3:
		return "exit_interface_mode_unused"
	case 4:
		return "powered_off"
	case 5:
		return "notification"
	case 6:
		return "phase_change"
	default:
		if statusType <= 0x20 {
			return fmt.Sprintf("unused_0x%02x", statusType)
		}
		return fmt.Sprintf("reserved_0x%02x", statusType)
	}
}

func describePhase(phaseType byte, phaseNumber uint16) string {
	switch phaseType {
	case 0:
		switch phaseNumber {
		case 0:
			return "idle_reception_possible"
		case 1:
			return "feeding"
		default:
			return fmt.Sprintf("reception_phase_%d", phaseNumber)
		}
	case 1:
		switch phaseNumber {
		case 0:
			return "printing"
		case 20:
			return "cover_open_while_receiving"
		default:
			return fmt.Sprintf("printing_phase_%d", phaseNumber)
		}
	default:
		return fmt.Sprintf("unknown_phase_0x%02x_%d", phaseType, phaseNumber)
	}
}

func deriveState(status Status) string {
	switch {
	case status.ErrorInformation1 != 0 || status.ErrorInformation2 != 0 || status.StatusType == 2:
		return "error"
	case status.StatusType == 4:
		return "powered_off"
	case status.StatusType == 1 && status.RequestedBytes > 0:
		return "firmware_transfer"
	case status.StatusType == 1:
		return "completion_or_acknowledgement"
	case status.StatusType == 0 && status.PhaseDescription == "idle_reception_possible":
		return "idle"
	case status.PhaseDescription == "feeding":
		return "feeding"
	case status.PhaseDescription == "printing":
		return "printing"
	case status.PhaseDescription == "cover_open_while_receiving":
		return "cover_open"
	case status.StatusType == 5:
		return "notification"
	default:
		return "unknown"
	}
}
