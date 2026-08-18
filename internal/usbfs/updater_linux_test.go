//go:build linux

package usbfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
	"time"

	"brother-d600-updater/internal/pd3"
)

type scriptedConnection struct {
	writes []string
	input  []byte
	closed bool
}

func (c *scriptedConnection) writeExact(data []byte, _ time.Duration) error {
	c.writes = append(c.writes, string(data))
	return nil
}

func (c *scriptedConnection) readExact(data []byte, _ time.Duration) error {
	if len(c.input) < len(data) {
		return errors.New("scripted USB input exhausted")
	}
	copy(data, c.input[:len(data)])
	c.input = c.input[len(data):]
	return nil
}

func (c *scriptedConnection) bulk(_ uint32, data []byte, _ time.Duration) (int, error) {
	length := len(data)
	if length > len(c.input) {
		length = len(c.input)
	}
	copy(data, c.input[:length])
	c.input = c.input[length:]
	return length, nil
}

func (c *scriptedConnection) close() {
	c.closed = true
}

func TestUpdaterIssuesControlCommandsAndReleasesConnectionForRestart(t *testing.T) {
	descriptor := make([]byte, 128)
	descriptor[0] = 0x90
	descriptor[1] = 0x80
	copy(descriptor[2:5], pd3.PTD600Identity[:])
	status := updaterStatus(0)
	ack := updaterStatus(1)
	fileList := append([]byte{1, 0}, descriptor...)
	connection := &scriptedConnection{input: bytes.Join([][]byte{status, fileList, ack}, nil)}
	updater := &Updater{
		device:           Device{Serial: "test-serial", Bus: 3, Address: 9},
		timeout:          time.Second,
		reconnectTimeout: time.Second,
		connection:       connection,
	}

	if err := updater.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := updater.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	list, err := updater.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 {
		t.Fatalf("inventory count = %d; want 1", list.Count)
	}
	if err := updater.ChangeMode(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := updater.Restart(context.Background()); err != nil {
		t.Fatal(err)
	}

	wantWrites := []string{"\x1biFI", "\x1biFS", "\x1biFl\x00", "\x1biFM", "\x1biFm"}
	if !reflect.DeepEqual(connection.writes, wantWrites) {
		t.Fatalf("writes = %q; want %q", connection.writes, wantWrites)
	}
	if !connection.closed || updater.connection != nil {
		t.Fatal("restart did not release the USB connection")
	}
}

func TestUpdaterReconnectWaitsForDepartureAndSelectsSerial(t *testing.T) {
	oldDevice := Device{Serial: "test-serial", Bus: 3, Address: 9}
	newDevice := Device{Serial: "test-serial", Bus: 3, Address: 10}
	connection := &scriptedConnection{}
	findCalls := 0
	updater := &Updater{
		device:            oldDevice,
		timeout:           time.Second,
		reconnectTimeout:  100 * time.Millisecond,
		pollInterval:      time.Millisecond,
		awaitingReconnect: true,
		findDevices: func() ([]Device, error) {
			findCalls++
			switch findCalls {
			case 1:
				return []Device{oldDevice}, nil
			case 2:
				return nil, nil
			default:
				return []Device{newDevice}, nil
			}
		},
		openDevice: func(device Device) (protocolConnection, error) {
			if device != newDevice {
				t.Fatalf("opened device %+v; want %+v", device, newDevice)
			}
			return connection, nil
		},
	}

	if err := updater.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if updater.device != newDevice || updater.connection != connection {
		t.Fatalf("unexpected reconnect state: device=%+v connection=%p", updater.device, updater.connection)
	}
}

func TestUpdaterRejectsModeChangeWithoutAcceptedStatus(t *testing.T) {
	connection := &scriptedConnection{input: updaterStatus(0)}
	updater := &Updater{timeout: time.Second, connection: connection}

	if err := updater.ChangeMode(context.Background()); err == nil {
		t.Fatal("expected the mode-change acknowledgement to be rejected")
	}
	if !reflect.DeepEqual(connection.writes, []string{"\x1biFM"}) {
		t.Fatalf("writes = %q", connection.writes)
	}
}

func TestNewUpdaterRequiresSafeReconnectInputs(t *testing.T) {
	if _, err := NewUpdater(Device{}, time.Second, 30*time.Second); err == nil {
		t.Fatal("expected an error for a missing serial number")
	}
	device := Device{Serial: "test-serial"}
	if _, err := NewUpdater(device, 0, 30*time.Second); err == nil {
		t.Fatal("expected an error for an invalid USB timeout")
	}
	if _, err := NewUpdater(device, time.Second, 0); err == nil {
		t.Fatal("expected an error for an invalid reconnect timeout")
	}
}

func updaterStatus(statusType byte) []byte {
	status := make([]byte, 32)
	status[0] = 0x81
	status[1] = 0x20
	status[2] = 0x42
	copy(status[3:6], pd3.PTD600Identity[:])
	status[18] = statusType
	binary.LittleEndian.PutUint32(status[24:28], 0)
	return status
}
