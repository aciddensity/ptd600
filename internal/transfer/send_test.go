package transfer

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	"brother-d600-updater/internal/pd3"
)

type scriptedTransport struct {
	writes          [][]byte
	statuses        [][]byte
	statusReads     int
	completionReads int
}

func (t *scriptedTransport) WriteFrame(data []byte) error {
	t.writes = append(t.writes, append([]byte(nil), data...))
	return nil
}

func (t *scriptedTransport) ReadStatus() ([]byte, error) {
	t.statusReads++
	return t.readStatus()
}

func (t *scriptedTransport) ReadCompletionStatus(context.Context) ([]byte, error) {
	t.completionReads++
	return t.readStatus()
}

func (t *scriptedTransport) readStatus() ([]byte, error) {
	if len(t.statuses) == 0 {
		return nil, errors.New("no scripted status remains")
	}
	status := t.statuses[0]
	t.statuses = t.statuses[1:]
	return append([]byte(nil), status...), nil
}

func TestSendChunksPayloadAndWaitsForFinalStatus(t *testing.T) {
	payload := make([]byte, 600)
	for index := range payload {
		payload[index] = byte(index)
	}
	descriptor := testDescriptor(t, "FP-MAIN", len(payload))
	transport := &scriptedTransport{statuses: [][]byte{testStatus(1, 600), testStatus(1, 0)}}

	result, err := Send(context.Background(), transport, descriptor, payload, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.BytesSent != 600 || result.ChunksSent != 2 || result.StatusesRead != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if transport.statusReads != 1 || transport.completionReads != 1 {
		t.Fatalf("status reads = %d, completion reads = %d", transport.statusReads, transport.completionReads)
	}
	if len(transport.writes) != 6 {
		t.Fatalf("got %d writes; want 6", len(transport.writes))
	}
	if string(transport.writes[0]) != "\x1biFD" {
		t.Fatalf("unexpected command: %x", transport.writes[0])
	}
	if got := binary.LittleEndian.Uint32(transport.writes[2]); got != 512 {
		t.Fatalf("first chunk length = %d", got)
	}
	if got := binary.LittleEndian.Uint32(transport.writes[4]); got != 88 {
		t.Fatalf("second chunk length = %d", got)
	}
}

func TestSendHonorsMultiplePrinterRequests(t *testing.T) {
	payload := make([]byte, 1024)
	descriptor := testDescriptor(t, "FP-FONT", len(payload))
	transport := &scriptedTransport{statuses: [][]byte{
		testStatus(1, 600),
		testStatus(1, 424),
		testStatus(1, 0),
	}}

	result, err := Send(context.Background(), transport, descriptor, payload, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.BytesSent != 1024 || result.ChunksSent != 3 || result.StatusesRead != 3 {
		t.Fatalf("unexpected result: %+v", result)
	}
	lengths := []uint32{
		binary.LittleEndian.Uint32(transport.writes[2]),
		binary.LittleEndian.Uint32(transport.writes[4]),
		binary.LittleEndian.Uint32(transport.writes[6]),
	}
	if lengths[0] != 512 || lengths[1] != 88 || lengths[2] != 424 {
		t.Fatalf("unexpected chunk lengths: %v", lengths)
	}
}

func TestSendReportsAcknowledgedBatchProgress(t *testing.T) {
	payload := make([]byte, 1024)
	descriptor := testDescriptor(t, "FP-MAIN", len(payload))
	transport := &scriptedTransport{statuses: [][]byte{
		testStatus(1, 600),
		testStatus(1, 424),
		testStatus(1, 0),
	}}
	var progress []Progress

	_, err := Send(context.Background(), transport, descriptor, payload, func(update Progress) {
		progress = append(progress, update)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Progress{
		{Component: "FP-MAIN", BytesSent: 600, Total: 1024},
		{Component: "FP-MAIN", BytesSent: 1024, Total: 1024},
	}
	if !reflect.DeepEqual(progress, want) {
		t.Fatalf("progress = %+v; want %+v", progress, want)
	}
}

func TestSendRejectsPayloadBeforeWriting(t *testing.T) {
	transport := &scriptedTransport{}
	descriptor := testDescriptor(t, "FP-MAIN", 10)

	if _, err := Send(context.Background(), transport, descriptor, make([]byte, 9), nil); err == nil {
		t.Fatal("expected a payload-length error")
	}
	if len(transport.writes) != 0 {
		t.Fatalf("validation failure produced %d writes", len(transport.writes))
	}
}

func TestSendRejectsBootComponentBeforeWriting(t *testing.T) {
	transport := &scriptedTransport{}
	descriptor := testDescriptor(t, "FP-BOOT", 10)

	if _, err := Send(context.Background(), transport, descriptor, make([]byte, 10), nil); err == nil {
		t.Fatal("expected a component error")
	}
	if len(transport.writes) != 0 {
		t.Fatalf("validation failure produced %d writes", len(transport.writes))
	}
}

func TestSendAbortsWhenPrinterRequestsNoData(t *testing.T) {
	payload := make([]byte, 10)
	transport := &scriptedTransport{statuses: [][]byte{testStatus(1, 0)}}

	_, err := Send(context.Background(), transport, testDescriptor(t, "FP-COLOR", len(payload)), payload, nil)
	if err == nil {
		t.Fatal("expected a premature-stop error")
	}
	if len(transport.writes) != 3 || binary.LittleEndian.Uint32(transport.writes[2]) != 0 {
		t.Fatalf("expected a zero-length abort frame, got %x", transport.writes)
	}
}

func TestSendRejectsInitialStatusWithoutAbort(t *testing.T) {
	payload := make([]byte, 10)
	transport := &scriptedTransport{statuses: [][]byte{testStatus(0, 10)}}

	_, err := Send(context.Background(), transport, testDescriptor(t, "FP-MAIN", len(payload)), payload, nil)
	if err == nil {
		t.Fatal("expected a status-type error")
	}
	if len(transport.writes) != 2 {
		t.Fatalf("unexpected writes after rejected status: %x", transport.writes)
	}
}

func TestSendRejectsCompletionStatusWithPrinterError(t *testing.T) {
	payload := make([]byte, 10)
	errorStatus := testStatus(1, 0)
	errorStatus[8] = 0x04
	transport := &scriptedTransport{statuses: [][]byte{testStatus(1, 10), errorStatus}}

	result, err := Send(context.Background(), transport, testDescriptor(t, "FP-MAIN", len(payload)), payload, nil)
	if err == nil {
		t.Fatal("expected the printer error status to be rejected")
	}
	if result.BytesSent != len(payload) || transport.completionReads != 1 {
		t.Fatalf("unexpected failed completion result: %+v", result)
	}
}

func testDescriptor(t *testing.T, component string, payloadLength int) []byte {
	t.Helper()
	descriptor := make([]byte, pd3.HeaderLength)
	descriptor[0] = 0x90
	descriptor[1] = pd3.HeaderLength
	copy(descriptor[2:5], pd3.PTD600Identity[:])
	copy(descriptor[5:8], []byte{0, 0, 6})
	binary.LittleEndian.PutUint32(descriptor[0x10:0x14], uint32(payloadLength))
	binary.LittleEndian.PutUint64(descriptor[0x14:0x1c], 116444736000000000)
	copy(descriptor[0x20:0x40], component)
	copy(descriptor[0x40:0x80], "V0104ALL_USA")
	return descriptor
}

func testStatus(statusType byte, requested uint32) []byte {
	status := make([]byte, 32)
	status[0] = 0x81
	status[1] = 0x20
	status[2] = 0x42
	copy(status[3:6], pd3.PTD600Identity[:])
	status[18] = statusType
	binary.LittleEndian.PutUint32(status[24:28], requested)
	return status
}
