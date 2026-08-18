package orchestrator

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"

	"brother-d600-updater/internal/pd3"
	"brother-d600-updater/internal/ptouch"
	"brother-d600-updater/internal/updates"
)

type mockDevice struct {
	events                []string
	inventories           []ptouch.FileList
	payloadLength         int
	bytesReceived         int
	expectingData         bool
	nextDataLength        int
	rejectTransfer        bool
	transferredComponents []string
}

func (d *mockDevice) Connect(context.Context) error {
	d.events = append(d.events, "connect")
	return nil
}

func (d *mockDevice) Initialize(context.Context) error {
	d.events = append(d.events, "initialize")
	return nil
}

func (d *mockDevice) Status(context.Context) (ptouch.Status, error) {
	d.events = append(d.events, "status")
	return ptouch.ParseStatus(controlStatus())
}

func (d *mockDevice) Inventory(context.Context) (ptouch.FileList, error) {
	d.events = append(d.events, "inventory")
	if len(d.inventories) == 0 {
		return ptouch.FileList{}, errors.New("no scripted inventory remains")
	}
	inventory := d.inventories[0]
	d.inventories = d.inventories[1:]
	return inventory, nil
}

func (d *mockDevice) ChangeMode(context.Context) error {
	d.events = append(d.events, "change-mode")
	return nil
}

func (d *mockDevice) Restart(context.Context) error {
	d.events = append(d.events, "restart")
	return nil
}

func (d *mockDevice) Reconnect(context.Context) error {
	d.events = append(d.events, "reconnect")
	return nil
}

func (d *mockDevice) WriteFrame(data []byte) error {
	if bytes.Equal(data, []byte{0x1b, 'i', 'F', 'D'}) {
		d.events = append(d.events, "transfer:begin")
		d.payloadLength = 0
		d.bytesReceived = 0
		d.expectingData = false
		return nil
	}
	if len(data) == pd3.HeaderLength && data[0] == 0x90 {
		d.events = append(d.events, "transfer:descriptor")
		header, err := pd3.ParseHeader(data)
		if err != nil {
			return err
		}
		d.payloadLength = int(header.PayloadLength)
		d.transferredComponents = append(d.transferredComponents, header.Component)
		return nil
	}
	if d.expectingData {
		if len(data) != d.nextDataLength {
			return errors.New("payload frame length differs from its prefix")
		}
		d.bytesReceived += len(data)
		d.expectingData = false
		return nil
	}
	if len(data) != 4 {
		return errors.New("expected a four-byte chunk length")
	}
	d.nextDataLength = int(binary.LittleEndian.Uint32(data))
	if d.nextDataLength == 0 {
		return nil
	}
	d.expectingData = true
	return nil
}

func (d *mockDevice) ReadStatus() ([]byte, error) {
	statusType := byte(1)
	if d.rejectTransfer {
		statusType = 0
	}
	remaining := d.payloadLength - d.bytesReceived
	requested := remaining
	if requested > 600 {
		requested = 600
	}
	status := controlStatus()
	status[18] = statusType
	binary.LittleEndian.PutUint32(status[24:28], uint32(requested))
	return status, nil
}

func (d *mockDevice) ReadCompletionStatus(context.Context) ([]byte, error) {
	d.events = append(d.events, "completion-status")
	return d.ReadStatus()
}

func TestRunUpdatesRestartsAndVerifies(t *testing.T) {
	installed := testHeader(t, "FP-MAIN", "V0102ALL_USA", []byte{0, 0, 6}, 700)
	image := testImage(t, "FP-MAIN", "V0104ALL_USA", []byte{0, 0, 6}, 700)
	device := &mockDevice{inventories: []ptouch.FileList{
		testInventory(installed),
		testInventory(image.Header),
	}}

	report, err := Run(context.Background(), device, testPackage(image), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Restarted || !report.Verified || len(report.Transfers) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	wantEvents := []string{
		"initialize", "status", "inventory",
		"transfer:begin", "transfer:descriptor",
		"completion-status",
		"change-mode", "restart", "reconnect",
		"status", "inventory",
	}
	if !reflect.DeepEqual(device.events, wantEvents) {
		t.Fatalf("events = %v; want %v", device.events, wantEvents)
	}
}

func TestFinalizeCompletedTransferRestartsAndVerifiesWithoutPayload(t *testing.T) {
	image := testImage(t, "FP-MAIN", "V0104ALL_USA", []byte{0, 0, 6}, 700)
	device := &mockDevice{inventories: []ptouch.FileList{testInventory(image.Header)}}

	report, err := Finalize(context.Background(), device, testPackage(image))
	if err != nil {
		t.Fatal(err)
	}
	if !report.Restarted || !report.Verified || !reflect.DeepEqual(report.Components, []string{"FP-MAIN"}) {
		t.Fatalf("unexpected report: %+v", report)
	}
	wantEvents := []string{"connect", "change-mode", "restart", "reconnect", "status", "inventory"}
	if !reflect.DeepEqual(device.events, wantEvents) {
		t.Fatalf("events = %v; want %v", device.events, wantEvents)
	}
	if len(device.transferredComponents) != 0 || device.bytesReceived != 0 {
		t.Fatal("finalization sent firmware payload")
	}
}

func TestRunTransfersMultipleImagesInPackageOrderAndFinalizesOnce(t *testing.T) {
	installedFont := testHeader(t, "FP-FONT", "V0100ALL_USA", []byte{0, 0, 3}, 100)
	installedColor := testHeader(t, "FP-COLOR", "V0100ALL_USA", []byte{0, 0x10, 3}, 100)
	font := testImage(t, "FP-FONT", "V0101ALL_USA", []byte{0, 0, 3}, 100)
	color := testImage(t, "FP-COLOR", "V0101ALL_USA", []byte{0, 0x10, 3}, 100)
	device := &mockDevice{inventories: []ptouch.FileList{
		testInventory(installedFont, installedColor),
		testInventory(font.Header, color.Header),
	}}

	report, err := Run(context.Background(), device, testPackage(font, color), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Restarted || !report.Verified || len(report.Transfers) != 2 {
		t.Fatalf("unexpected report: %+v", report)
	}
	wantComponents := []string{"FP-FONT", "FP-COLOR"}
	if !reflect.DeepEqual(device.transferredComponents, wantComponents) {
		t.Fatalf("transferred components = %v; want %v", device.transferredComponents, wantComponents)
	}
	changeModes := 0
	restarts := 0
	for _, event := range device.events {
		if event == "change-mode" {
			changeModes++
		}
		if event == "restart" {
			restarts++
		}
	}
	if changeModes != 1 || restarts != 1 {
		t.Fatalf("finalization counts: change-mode=%d restart=%d", changeModes, restarts)
	}
}

func TestRunSkipsCurrentComponentWithoutRestart(t *testing.T) {
	image := testImage(t, "FP-FONT", "V0101ALL_USA", []byte{0, 0, 3}, 100)
	device := &mockDevice{inventories: []ptouch.FileList{testInventory(image.Header)}}

	report, err := Run(context.Background(), device, testPackage(image), nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Restarted || !report.Verified || len(report.Transfers) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	wantEvents := []string{"initialize", "status", "inventory"}
	if !reflect.DeepEqual(device.events, wantEvents) {
		t.Fatalf("events = %v; want %v", device.events, wantEvents)
	}
}

func TestRunDoesNotFinalizeFailedTransfer(t *testing.T) {
	installed := testHeader(t, "FP-MAIN", "V0102ALL_USA", []byte{0, 0, 6}, 100)
	image := testImage(t, "FP-MAIN", "V0104ALL_USA", []byte{0, 0, 6}, 100)
	device := &mockDevice{
		inventories:    []ptouch.FileList{testInventory(installed)},
		rejectTransfer: true,
	}

	report, err := Run(context.Background(), device, testPackage(image), nil)
	if err == nil {
		t.Fatal("expected a transfer error")
	}
	if report.Restarted || report.Verified {
		t.Fatalf("failed transfer was finalized: %+v", report)
	}
	for _, event := range device.events {
		if event == "change-mode" || event == "restart" {
			t.Fatalf("failed transfer reached %q", event)
		}
	}
}

func TestRunReportsPostUpdateMismatch(t *testing.T) {
	installed := testHeader(t, "FP-MAIN", "V0102ALL_USA", []byte{0, 0, 6}, 100)
	image := testImage(t, "FP-MAIN", "V0104ALL_USA", []byte{0, 0, 6}, 100)
	device := &mockDevice{inventories: []ptouch.FileList{
		testInventory(installed),
		testInventory(installed),
	}}

	report, err := Run(context.Background(), device, testPackage(image), nil)
	if err == nil {
		t.Fatal("expected a post-update verification error")
	}
	if !report.Restarted || report.Verified {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestRunRefusesMissingInstalledComponent(t *testing.T) {
	image := testImage(t, "FP-MAIN", "V0104ALL_USA", []byte{0, 0, 6}, 100)
	device := &mockDevice{inventories: []ptouch.FileList{{}}}

	report, err := Run(context.Background(), device, testPackage(image), nil)
	if err == nil {
		t.Fatal("expected a non-actionable plan error")
	}
	if len(report.Transfers) != 0 || report.Restarted {
		t.Fatalf("non-actionable plan started an update: %+v", report)
	}
}

func controlStatus() []byte {
	status := make([]byte, 32)
	status[0] = 0x81
	status[1] = 0x20
	status[2] = 0x42
	copy(status[3:6], pd3.PTD600Identity[:])
	return status
}

func testHeader(t *testing.T, component, version string, target []byte, payloadLength int) pd3.Header {
	t.Helper()
	descriptor := testDescriptor(component, version, target, payloadLength)
	header, err := pd3.ParseHeader(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	return header
}

func testImage(t *testing.T, component, version string, target []byte, payloadLength int) updates.Image {
	t.Helper()
	descriptor := testDescriptor(component, version, target, payloadLength)
	header, err := pd3.ParseHeader(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	return updates.Image{
		Name:       component + ".PD3",
		Header:     header,
		Descriptor: descriptor,
		Payload:    make([]byte, payloadLength),
	}
}

func testDescriptor(component, version string, target []byte, payloadLength int) []byte {
	descriptor := make([]byte, pd3.HeaderLength)
	descriptor[0] = 0x90
	descriptor[1] = pd3.HeaderLength
	copy(descriptor[2:5], pd3.PTD600Identity[:])
	copy(descriptor[5:8], target)
	binary.LittleEndian.PutUint32(descriptor[0x10:0x14], uint32(payloadLength))
	binary.LittleEndian.PutUint64(descriptor[0x14:0x1c], 116444736000000000)
	copy(descriptor[0x20:0x40], component)
	copy(descriptor[0x40:0x80], version)
	return descriptor
}

func testInventory(headers ...pd3.Header) ptouch.FileList {
	records := make([]ptouch.FileRecord, 0, len(headers))
	for index := range headers {
		header := headers[index]
		records = append(records, ptouch.FileRecord{Index: index, Descriptor: &header})
	}
	return ptouch.FileList{Count: len(records), Records: records}
}

func testPackage(images ...updates.Image) updates.Package {
	return updates.Package{Path: "test.zip", PDZ: []updates.PDZ{{Name: "test.PDZ", Images: images}}}
}
