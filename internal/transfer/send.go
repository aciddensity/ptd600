package transfer

import (
	"context"
	"encoding/binary"
	"fmt"

	"brother-d600-updater/internal/pd3"
	"brother-d600-updater/internal/ptouch"
)

const MaxChunkLength = 0x200

type Transport interface {
	WriteFrame([]byte) error
	ReadStatus() ([]byte, error)
	ReadCompletionStatus(context.Context) ([]byte, error)
}

type Progress struct {
	Component string
	BytesSent int
	Total     int
}

type Result struct {
	Component    string
	Version      string
	BytesSent    int
	ChunksSent   int
	StatusesRead int
}

func Send(ctx context.Context, transport Transport, descriptor, payload []byte, progress func(Progress)) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if len(descriptor) != pd3.HeaderLength {
		return Result{}, fmt.Errorf("descriptor is %d bytes; want %d", len(descriptor), pd3.HeaderLength)
	}
	header, err := pd3.ParseHeader(descriptor)
	if err != nil {
		return Result{}, fmt.Errorf("validate descriptor: %w", err)
	}
	if !header.PTD600Compatible {
		return Result{}, fmt.Errorf("descriptor device identity %s is not PT-D600", header.DeviceIdentity)
	}
	switch header.Component {
	case "FP-MAIN", "FP-FONT", "FP-COLOR":
	default:
		return Result{}, fmt.Errorf("component %q is not permitted for update", header.Component)
	}
	if uint64(header.PayloadLength) != uint64(len(payload)) {
		return Result{}, fmt.Errorf("descriptor declares %d payload bytes; got %d", header.PayloadLength, len(payload))
	}

	result := Result{Component: header.Component, Version: header.Version}
	if err := transport.WriteFrame([]byte{0x1b, 'i', 'F', 'D'}); err != nil {
		return result, fmt.Errorf("write begin-download command: %w", err)
	}
	if err := transport.WriteFrame(descriptor); err != nil {
		return result, fmt.Errorf("write descriptor: %w", err)
	}

	statusData, err := transport.ReadStatus()
	if err != nil {
		return result, fmt.Errorf("read initial transfer status: %w", err)
	}
	result.StatusesRead++

	for {
		status, err := ptouch.ParseStatus(statusData)
		if err != nil {
			return result, fmt.Errorf("parse transfer status: %w", err)
		}
		if !status.HeaderValid || !status.PTD600Identity {
			return result, fmt.Errorf("transfer status has an invalid PT-D600 header")
		}
		if status.StatusType != 1 {
			return result, fmt.Errorf("transfer status type is %d; want 1", status.StatusType)
		}
		if status.ErrorInformation1 != 0 || status.ErrorInformation2 != 0 {
			return result, fmt.Errorf("transfer status reports printer errors: %s", status.ErrorDescription)
		}
		if progress != nil && result.BytesSent > 0 {
			progress(Progress{Component: result.Component, BytesSent: result.BytesSent, Total: len(payload)})
		}
		if result.BytesSent == len(payload) {
			return result, nil
		}

		requested := int(status.RequestedBytes)
		if requested == 0 {
			_ = transport.WriteFrame([]byte{0, 0, 0, 0})
			return result, fmt.Errorf("printer requested no data with %d of %d bytes remaining", len(payload)-result.BytesSent, len(payload))
		}
		if remaining := len(payload) - result.BytesSent; requested > remaining {
			requested = remaining
		}

		for requested > 0 {
			if err := ctx.Err(); err != nil {
				_ = transport.WriteFrame([]byte{0, 0, 0, 0})
				return result, err
			}
			chunkLength := requested
			if chunkLength > MaxChunkLength {
				chunkLength = MaxChunkLength
			}
			lengthFrame := make([]byte, 4)
			binary.LittleEndian.PutUint32(lengthFrame, uint32(chunkLength))
			if err := transport.WriteFrame(lengthFrame); err != nil {
				return result, fmt.Errorf("write chunk length: %w", err)
			}
			end := result.BytesSent + chunkLength
			if err := transport.WriteFrame(payload[result.BytesSent:end]); err != nil {
				return result, fmt.Errorf("write payload chunk: %w", err)
			}
			result.BytesSent = end
			result.ChunksSent++
			requested -= chunkLength
		}

		if result.BytesSent == len(payload) {
			statusData, err = transport.ReadCompletionStatus(ctx)
		} else {
			statusData, err = transport.ReadStatus()
		}
		if err != nil {
			return result, fmt.Errorf("read transfer status after %d bytes: %w", result.BytesSent, err)
		}
		result.StatusesRead++
	}
}
