//go:build linux

package usbfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"brother-d600-updater/internal/pd3"
)

type scriptedConnection struct {
	writes      []string
	events      []string
	input       []byte
	zeroReads   int
	bulkCalls   int
	bulkSizes   []int
	readSizes   []int
	bulkErrors  []error
	writeErrors []error
	closed      bool
}

func (c *scriptedConnection) writeExact(data []byte, _ time.Duration) error {
	c.writes = append(c.writes, string(data))
	c.events = append(c.events, "write:"+string(data))
	if len(c.writeErrors) > 0 {
		err := c.writeErrors[0]
		c.writeErrors = c.writeErrors[1:]
		return err
	}
	return nil
}

func (c *scriptedConnection) bulk(_ uint32, data []byte, _ time.Duration) (int, error) {
	c.events = append(c.events, "read")
	c.bulkCalls++
	c.bulkSizes = append(c.bulkSizes, len(data))
	if len(c.bulkErrors) > 0 {
		err := c.bulkErrors[0]
		c.bulkErrors = c.bulkErrors[1:]
		return 0, err
	}
	if c.zeroReads > 0 {
		c.zeroReads--
		return 0, nil
	}
	length := len(data)
	if len(c.readSizes) > 0 {
		if length > c.readSizes[0] {
			length = c.readSizes[0]
		}
		c.readSizes = c.readSizes[1:]
	}
	if length > len(c.input) {
		length = len(c.input)
	}
	copy(data, c.input[:length])
	c.input = c.input[length:]
	return length, nil
}

func TestTransferProbeReadsOneFullUSBPacketAndStops(t *testing.T) {
	want := updaterStatus(0)
	want[22] = 1
	connection := &scriptedConnection{
		input:     want,
		readSizes: []int{32},
	}
	updater := &Updater{timeout: time.Second, connection: connection}

	got, err := updater.ProbeTransferStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("probe packet = %x; want %x", got, want)
	}
	if !reflect.DeepEqual(connection.writes, []string{"\x1biFI", "\x1biFS"}) {
		t.Fatalf("writes = %q", connection.writes)
	}
	wantEvents := []string{"write:\x1biFI", "write:\x1biFS", "read"}
	if !reflect.DeepEqual(connection.events, wantEvents) {
		t.Fatalf("USB events = %q; want %q", connection.events, wantEvents)
	}
	if !reflect.DeepEqual(connection.bulkSizes, []int{64}) {
		t.Fatalf("bulk read sizes = %v; want [64]", connection.bulkSizes)
	}
}

func TestPendingStatusReadsWithoutWritingACommand(t *testing.T) {
	want := updaterStatus(1)
	connection := &scriptedConnection{input: want, readSizes: []int{32}}
	updater := &Updater{
		device:     Device{Serial: "test-serial"},
		openDevice: func(Device) (protocolConnection, error) { return connection, nil },
	}

	got, err := updater.PendingStatus(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("pending status = %x; want %x", got, want)
	}
	if len(connection.writes) != 0 || !reflect.DeepEqual(connection.events, []string{"read"}) {
		t.Fatalf("USB events = %q; expected one read and no writes", connection.events)
	}
}

func TestCompletionStatusRecoversAfterUSBReenumeration(t *testing.T) {
	oldDevice := Device{Serial: "test-serial", Bus: 3, Address: 16}
	newDevice := Device{Serial: "test-serial", Bus: 3, Address: 17}
	oldConnection := &scriptedConnection{bulkErrors: []error{syscall.ETIMEDOUT}}
	want := updaterStatus(1)
	newConnection := &scriptedConnection{input: want, readSizes: []int{32}}
	findCalls := 0
	updater := &Updater{
		device:            oldDevice,
		timeout:           time.Millisecond,
		completionTimeout: time.Second,
		pollInterval:      time.Millisecond,
		connection:        oldConnection,
		findDevices: func() ([]Device, error) {
			findCalls++
			if findCalls == 1 {
				return nil, nil
			}
			return []Device{newDevice}, nil
		},
		openDevice: func(device Device) (protocolConnection, error) {
			if device != newDevice {
				t.Fatalf("opened device %+v; want %+v", device, newDevice)
			}
			return newConnection, nil
		},
	}

	got, err := updater.ReadCompletionStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("completion status = %x; want %x", got, want)
	}
	if !oldConnection.closed || updater.device != newDevice || updater.connection != newConnection {
		t.Fatalf("completion recovery state: oldClosed=%t device=%+v", oldConnection.closed, updater.device)
	}
	if len(newConnection.writes) != 0 || !reflect.DeepEqual(newConnection.events, []string{"read"}) {
		t.Fatalf("new-device USB events = %q; expected one read and no writes", newConnection.events)
	}
}

func TestCompletionStatusKeepsClaimWhileSameDeviceFinishes(t *testing.T) {
	device := Device{Serial: "test-serial", Bus: 3, Address: 17}
	want := updaterStatus(1)
	connection := &scriptedConnection{
		input:      want,
		readSizes:  []int{32},
		bulkErrors: []error{syscall.ETIMEDOUT},
	}
	updater := &Updater{
		device:            device,
		timeout:           time.Millisecond,
		completionTimeout: time.Second,
		pollInterval:      time.Millisecond,
		connection:        connection,
		findDevices:       func() ([]Device, error) { return []Device{device}, nil },
	}

	got, err := updater.ReadCompletionStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) || connection.closed || connection.bulkCalls != 2 {
		t.Fatalf("same-device completion: status=%x closed=%t reads=%d", got, connection.closed, connection.bulkCalls)
	}
}

func TestCompletionStatusHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	connection := &scriptedConnection{}
	updater := &Updater{connection: connection}

	if _, err := updater.ReadCompletionStatus(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("completion error = %v; want context canceled", err)
	}
	if connection.bulkCalls != 0 {
		t.Fatalf("completion performed %d reads after cancellation", connection.bulkCalls)
	}
}

func TestCompletionStatusPreservesCancellationDuringRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	connection := &scriptedConnection{bulkErrors: []error{syscall.ETIMEDOUT}}
	updater := &Updater{
		device:            Device{Serial: "test-serial", Bus: 3, Address: 17},
		timeout:           time.Millisecond,
		completionTimeout: time.Second,
		pollInterval:      time.Second,
		connection:        connection,
		findDevices: func() ([]Device, error) {
			cancel()
			return nil, syscall.EIO
		},
	}

	_, err := updater.ReadCompletionStatus(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("completion error = %v; want context canceled", err)
	}
	if !strings.Contains(err.Error(), syscall.EIO.Error()) {
		t.Fatalf("completion error = %v; want last transient error", err)
	}
	if connection.bulkCalls != 1 {
		t.Fatalf("completion performed %d reads; want 1", connection.bulkCalls)
	}
}

func TestChangeModeRecoversStaleConnectionBeforeRetry(t *testing.T) {
	oldDevice := Device{Serial: "test-serial", Bus: 3, Address: 17}
	newDevice := Device{Serial: "test-serial", Bus: 3, Address: 18}
	oldConnection := &scriptedConnection{writeErrors: []error{syscall.ENODEV}}
	newConnection := &scriptedConnection{input: updaterStatus(1), readSizes: []int{32}}
	updater := &Updater{
		device:            oldDevice,
		timeout:           time.Millisecond,
		completionTimeout: time.Second,
		reconnectTimeout:  time.Second,
		pollInterval:      time.Millisecond,
		connection:        oldConnection,
		findDevices:       func() ([]Device, error) { return []Device{newDevice}, nil },
		openDevice:        func(Device) (protocolConnection, error) { return newConnection, nil },
	}

	if err := updater.ChangeMode(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !oldConnection.closed || updater.device != newDevice {
		t.Fatalf("mode-change recovery state: oldClosed=%t device=%+v", oldConnection.closed, updater.device)
	}
	wantEvents := []string{"write:\x1biFM", "read"}
	if !reflect.DeepEqual(newConnection.events, wantEvents) {
		t.Fatalf("new-device events = %q; want %q", newConnection.events, wantEvents)
	}
}

func TestChangeModePreservesCancellationDuringConnectionRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	connection := &scriptedConnection{writeErrors: []error{syscall.ENODEV}}
	updater := &Updater{
		device:           Device{Serial: "test-serial", Bus: 3, Address: 17},
		reconnectTimeout: time.Second,
		pollInterval:     time.Second,
		connection:       connection,
		findDevices: func() ([]Device, error) {
			cancel()
			return nil, syscall.EIO
		},
	}

	err := updater.ChangeMode(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mode-change error = %v; want context canceled", err)
	}
	if !strings.Contains(err.Error(), syscall.ENODEV.Error()) || !strings.Contains(err.Error(), syscall.EIO.Error()) {
		t.Fatalf("mode-change error = %v; want initial disconnect and last transient error", err)
	}
}

func TestInitializeRejectsNonInitializationStatus(t *testing.T) {
	connection := &scriptedConnection{input: updaterStatus(1), readSizes: []int{32}}
	updater := &Updater{timeout: time.Second, connection: connection}

	if err := updater.Initialize(context.Background()); err == nil {
		t.Fatal("expected initialization status type 1 to be rejected")
	}
}

func TestReadStatusUsesUSBPacketBufferAndReturnsOneStatus(t *testing.T) {
	want := updaterStatus(0)
	connection := &scriptedConnection{input: append([]byte(nil), want...)}

	got, err := readStatus(connection, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("status = %x; want %x", got, want)
	}
	if !reflect.DeepEqual(connection.bulkSizes, []int{64}) {
		t.Fatalf("bulk read sizes = %v; want [64]", connection.bulkSizes)
	}
}

func TestReadStatusContinuesAfterZeroLengthPacket(t *testing.T) {
	want := updaterStatus(1)
	connection := &scriptedConnection{input: append([]byte(nil), want...), zeroReads: 1}

	got, err := readStatus(connection, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("status = %x; want %x", got, want)
	}
	if !reflect.DeepEqual(connection.bulkSizes, []int{64, 64}) {
		t.Fatalf("bulk read sizes = %v; want [64 64]", connection.bulkSizes)
	}
}

func TestReadStatusRejectsUnexpectedPacketLength(t *testing.T) {
	connection := &scriptedConnection{input: bytes.Join([][]byte{updaterStatus(0), updaterStatus(1)}, nil)}

	if _, err := readStatus(connection, time.Second); err == nil {
		t.Fatal("expected a 64-byte status packet to be rejected")
	}
}

func TestReadExactContinuesAfterZeroLengthPacket(t *testing.T) {
	want := updaterStatus(1)
	connection := &scriptedConnection{input: append([]byte(nil), want...), zeroReads: 1}
	got := make([]byte, len(want))

	if err := readExact(connection, got, time.Second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("status = %x; want %x", got, want)
	}
	if connection.bulkCalls != 2 {
		t.Fatalf("bulk reads = %d; want 2", connection.bulkCalls)
	}
}

func TestReadExtendedFileListContinuesAfterZeroLengthPacket(t *testing.T) {
	descriptor := make([]byte, 128)
	descriptor[0] = 0x90
	descriptor[1] = 0x80
	input := append([]byte{1, 0}, descriptor...)
	connection := &scriptedConnection{input: input, zeroReads: 1}

	count, data, err := readExtendedFileList(connection, time.Second, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || !bytes.Equal(data, descriptor) {
		t.Fatalf("file list count = %d, data = %x", count, data)
	}
	if !reflect.DeepEqual(connection.bulkSizes, []int{64, 64, 66}) {
		t.Fatalf("bulk read sizes = %v; want [64 64 66]", connection.bulkSizes)
	}
}

func TestClaimInterfaceDisconnectsOnlyUSBLPAfterBusyClaim(t *testing.T) {
	var requests []uintptr
	ioctl := func(request uintptr, argument unsafe.Pointer) syscall.Errno {
		requests = append(requests, request)
		if len(requests) == 1 {
			return syscall.EBUSY
		}
		detach := (*disconnectClaim)(argument)
		if detach.Interface != InterfaceNumber || detach.Flags != 1 {
			t.Fatalf("disconnect claim = %+v", detach)
		}
		if got := string(detach.Driver[:5]); got != "usblp" {
			t.Fatalf("disconnect driver = %q; want usblp", got)
		}
		return 0
	}

	detached, err := claimInterface(InterfaceNumber, ioctl)
	if err != nil {
		t.Fatal(err)
	}
	if !detached {
		t.Fatal("expected usblp to be disconnected")
	}
	if len(requests) != 2 || requests[0]&0xff != usbdevfsClaimNR || requests[1]&0xff != usbdevfsDetachNR {
		t.Fatalf("ioctl requests = %#x", requests)
	}
}

func TestClaimInterfaceDoesNotDisconnectDriverWhenClaimSucceeds(t *testing.T) {
	calls := 0
	detached, err := claimInterface(InterfaceNumber, func(uintptr, unsafe.Pointer) syscall.Errno {
		calls++
		return 0
	})
	if err != nil {
		t.Fatal(err)
	}
	if detached || calls != 1 {
		t.Fatalf("detached = %t, ioctl calls = %d; want false, 1", detached, calls)
	}
}

func TestConnectionCloseReleasesInterfaceAndReconnectsKernelDriver(t *testing.T) {
	file, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	var requests []uintptr
	connection := &connection{
		file:                 file,
		interfaceNumber:      InterfaceNumber,
		detachedKernelDriver: true,
		ioctl: func(request uintptr, argument unsafe.Pointer) syscall.Errno {
			requests = append(requests, request)
			if request&0xff == usbdevfsIoctlNR {
				connect := (*interfaceIoctl)(argument)
				wantCommand := int32((usbdevfsType << 8) | usbdevfsConnectNR)
				if connect.Interface != int32(InterfaceNumber) || connect.Command != wantCommand || connect.Data != nil {
					t.Fatalf("connect ioctl = %+v", connect)
				}
			}
			return 0
		},
	}

	connection.close()

	if len(requests) != 2 || requests[0]&0xff != usbdevfsReleaseNR || requests[1]&0xff != usbdevfsIoctlNR {
		t.Fatalf("ioctl requests = %#x", requests)
	}
	if _, err := file.Stat(); err == nil {
		t.Fatal("USB device file is still open")
	}
}

func (c *scriptedConnection) close() {
	c.closed = true
}

func TestUpdaterIssuesControlCommandsAndReleasesConnectionForRestart(t *testing.T) {
	descriptor := make([]byte, 128)
	descriptor[0] = 0x90
	descriptor[1] = 0x80
	copy(descriptor[2:5], pd3.PTD600Identity[:])
	initializationStatus := updaterStatus(0)
	status := updaterStatus(0)
	ack := updaterStatus(1)
	fileList := append([]byte{1, 0}, descriptor...)
	connection := &scriptedConnection{
		input:     bytes.Join([][]byte{initializationStatus, status, fileList, ack}, nil),
		readSizes: []int{32, 32, 64, 66, 32},
	}
	updater := &Updater{
		device:            Device{Serial: "test-serial", Bus: 3, Address: 9},
		timeout:           time.Second,
		completionTimeout: time.Second,
		reconnectTimeout:  time.Second,
		connection:        connection,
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

	wantWrites := []string{"\x1biFI", "\x1biFS", "\x1biFS", "\x1biFl\x00", "\x1biFM", "\x1biFm"}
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
	updater := &Updater{timeout: time.Second, completionTimeout: time.Second, connection: connection}

	if err := updater.ChangeMode(context.Background()); err == nil {
		t.Fatal("expected the mode-change acknowledgement to be rejected")
	}
	if !reflect.DeepEqual(connection.writes, []string{"\x1biFM"}) {
		t.Fatalf("writes = %q", connection.writes)
	}
}

func TestNewUpdaterRequiresSafeReconnectInputs(t *testing.T) {
	validOptions := UpdaterOptions{Timeout: time.Second, CompletionTimeout: time.Minute, ReconnectTimeout: 30 * time.Second}
	if _, err := NewUpdater(Device{}, validOptions); err == nil {
		t.Fatal("expected an error for a missing serial number")
	}
	device := Device{Serial: "test-serial"}
	options := validOptions
	options.Timeout = 0
	if _, err := NewUpdater(device, options); err == nil {
		t.Fatal("expected an error for an invalid USB timeout")
	}
	options = validOptions
	options.CompletionTimeout = 0
	if _, err := NewUpdater(device, options); err == nil {
		t.Fatal("expected an error for an invalid completion timeout")
	}
	options = validOptions
	options.ReconnectTimeout = 0
	if _, err := NewUpdater(device, options); err == nil {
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
