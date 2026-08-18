package transfer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"

	"brother-d600-updater/internal/pd3"
)

type Simulation struct {
	Component                  string `json:"component"`
	Version                    string `json:"version"`
	PayloadLength              int    `json:"payload_length"`
	RequestedBatchLength       int    `json:"requested_batch_length"`
	OutputFrames               int    `json:"output_frames"`
	ChunkFrames                int    `json:"chunk_frames"`
	StatusesRead               int    `json:"statuses_read"`
	OutputBytes                int    `json:"output_bytes"`
	DescriptorSHA256           string `json:"descriptor_sha256"`
	PayloadSHA256              string `json:"payload_sha256"`
	ReconstructedPayloadSHA256 string `json:"reconstructed_payload_sha256"`
	TranscriptSHA256           string `json:"transcript_sha256"`
	Verified                   bool   `json:"verified"`
}

type simulatedPrinter struct {
	descriptor        []byte
	payloadLength     int
	batchLength       int
	frames            int
	outputBytes       int
	expectingData     bool
	nextDataLength    int
	nextStatusAt      int
	statusInitialized bool
	reconstructed     bytes.Buffer
	transcript        hash.Hash
}

func Simulate(ctx context.Context, descriptor, payload []byte, batchLength int) (Simulation, error) {
	if batchLength <= 0 || uint64(batchLength) > uint64(^uint32(0)) {
		return Simulation{}, fmt.Errorf("batch length %d is outside the permitted uint32 range", batchLength)
	}
	printer := &simulatedPrinter{
		descriptor:    descriptor,
		payloadLength: len(payload),
		batchLength:   batchLength,
		transcript:    sha256.New(),
	}
	printer.reconstructed.Grow(len(payload))

	result, err := Send(ctx, printer, descriptor, payload, nil)
	if err != nil {
		return Simulation{}, fmt.Errorf("simulate transfer: %w", err)
	}
	if printer.expectingData {
		return Simulation{}, fmt.Errorf("simulation ended while waiting for a %d-byte data frame", printer.nextDataLength)
	}
	reconstructed := printer.reconstructed.Bytes()
	descriptorHash := sha256.Sum256(descriptor)
	payloadHash := sha256.Sum256(payload)
	reconstructedHash := sha256.Sum256(reconstructed)
	header, err := pd3.ParseHeader(descriptor)
	if err != nil {
		return Simulation{}, fmt.Errorf("parse simulated descriptor: %w", err)
	}
	verified := result.BytesSent == len(payload) && bytes.Equal(reconstructed, payload)
	if !verified {
		return Simulation{}, fmt.Errorf("simulation reconstructed %d of %d payload bytes", len(reconstructed), len(payload))
	}

	return Simulation{
		Component:                  header.Component,
		Version:                    header.Version,
		PayloadLength:              len(payload),
		RequestedBatchLength:       batchLength,
		OutputFrames:               printer.frames,
		ChunkFrames:                result.ChunksSent,
		StatusesRead:               result.StatusesRead,
		OutputBytes:                printer.outputBytes,
		DescriptorSHA256:           hex.EncodeToString(descriptorHash[:]),
		PayloadSHA256:              hex.EncodeToString(payloadHash[:]),
		ReconstructedPayloadSHA256: hex.EncodeToString(reconstructedHash[:]),
		TranscriptSHA256:           hex.EncodeToString(printer.transcript.Sum(nil)),
		Verified:                   verified,
	}, nil
}

func (p *simulatedPrinter) WriteFrame(data []byte) error {
	switch p.frames {
	case 0:
		if !bytes.Equal(data, []byte{0x1b, 'i', 'F', 'D'}) {
			return fmt.Errorf("first frame is %x; want begin-download command", data)
		}
	case 1:
		if !bytes.Equal(data, p.descriptor) {
			return fmt.Errorf("second frame does not match the PD3 descriptor")
		}
	default:
		if p.expectingData {
			if len(data) != p.nextDataLength {
				return fmt.Errorf("data frame is %d bytes; declared length is %d", len(data), p.nextDataLength)
			}
			if p.reconstructed.Len()+len(data) > p.payloadLength {
				return fmt.Errorf("data frame exceeds the declared payload length")
			}
			_, _ = p.reconstructed.Write(data)
			p.expectingData = false
			p.nextDataLength = 0
			if p.statusInitialized && p.reconstructed.Len() > p.nextStatusAt {
				return fmt.Errorf("sender exceeded the requested batch boundary")
			}
		} else {
			if len(data) != 4 {
				return fmt.Errorf("chunk-length frame is %d bytes; want 4", len(data))
			}
			length := int(binary.LittleEndian.Uint32(data))
			if length == 0 {
				return fmt.Errorf("unexpected abort frame in successful simulation")
			}
			if length > MaxChunkLength {
				return fmt.Errorf("chunk length is %d; maximum is %d", length, MaxChunkLength)
			}
			p.expectingData = true
			p.nextDataLength = length
		}
	}

	lengthPrefix := make([]byte, 4)
	binary.LittleEndian.PutUint32(lengthPrefix, uint32(len(data)))
	_, _ = p.transcript.Write(lengthPrefix)
	_, _ = p.transcript.Write(data)
	p.frames++
	p.outputBytes += len(data)
	return nil
}

func (p *simulatedPrinter) ReadStatus() ([]byte, error) {
	if p.frames < 2 {
		return nil, fmt.Errorf("status requested before command and descriptor")
	}
	if p.expectingData {
		return nil, fmt.Errorf("status requested while waiting for payload data")
	}
	if p.statusInitialized && p.reconstructed.Len() != p.nextStatusAt {
		return nil, fmt.Errorf("status requested at byte %d; batch boundary is %d", p.reconstructed.Len(), p.nextStatusAt)
	}

	remaining := p.payloadLength - p.reconstructed.Len()
	requested := remaining
	if requested > p.batchLength {
		requested = p.batchLength
	}
	p.nextStatusAt = p.reconstructed.Len() + requested
	p.statusInitialized = true

	status := make([]byte, 32)
	status[0] = 0x81
	status[1] = 0x20
	status[2] = 0x42
	copy(status[3:6], pd3.PTD600Identity[:])
	status[18] = 1
	binary.LittleEndian.PutUint32(status[24:28], uint32(requested))
	return status, nil
}

func (p *simulatedPrinter) ReadCompletionStatus(context.Context) ([]byte, error) {
	return p.ReadStatus()
}
