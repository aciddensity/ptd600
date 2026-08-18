//go:build linux

package usbfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	VendorID          = "04f9"
	ProductID         = "2074"
	InterfaceNumber   = uint32(0)
	BulkOutEndpoint   = uint32(0x02)
	BulkInEndpoint    = uint32(0x81)
	usbdevfsType      = uintptr('U')
	usbdevfsBulkNR    = uintptr(2)
	usbdevfsClaimNR   = uintptr(15)
	usbdevfsReleaseNR = uintptr(16)
	usbdevfsIoctlNR   = uintptr(18)
	usbdevfsConnectNR = uintptr(23)
	usbdevfsDetachNR  = uintptr(27)
	iocRead           = uintptr(2)
	iocWrite          = uintptr(1)
	maxBulkReadLength = 16 << 10
)

type Device struct {
	SysfsName string `json:"sysfs_name"`
	Bus       int    `json:"bus"`
	Address   int    `json:"address"`
	Product   string `json:"product"`
	Serial    string `json:"serial"`
	Driver    string `json:"kernel_driver,omitempty"`
}

type bulkTransfer struct {
	Endpoint uint32
	Length   uint32
	Timeout  uint32
	Data     unsafe.Pointer
}

type disconnectClaim struct {
	Interface uint32
	Flags     uint32
	Driver    [256]byte
}

type interfaceIoctl struct {
	Interface int32
	Command   int32
	Data      unsafe.Pointer
}

type ioctlFunc func(uintptr, unsafe.Pointer) syscall.Errno

type connection struct {
	file                 *os.File
	interfaceNumber      uint32
	detachedKernelDriver bool
	ioctl                ioctlFunc
}

func FindDevices() ([]Device, error) {
	entries, err := os.ReadDir("/sys/bus/usb/devices")
	if err != nil {
		return nil, fmt.Errorf("enumerate USB sysfs devices: %w", err)
	}

	var devices []Device
	for _, entry := range entries {
		base := filepath.Join("/sys/bus/usb/devices", entry.Name())
		vendorBytes, err := os.ReadFile(filepath.Join(base, "idVendor"))
		if err != nil || strings.TrimSpace(string(vendorBytes)) != VendorID {
			continue
		}
		productIDBytes, err := os.ReadFile(filepath.Join(base, "idProduct"))
		if err != nil || strings.TrimSpace(string(productIDBytes)) != ProductID {
			continue
		}

		busBytes, err := os.ReadFile(filepath.Join(base, "busnum"))
		if err != nil {
			return nil, fmt.Errorf("read bus number for %s: %w", entry.Name(), err)
		}
		addressBytes, err := os.ReadFile(filepath.Join(base, "devnum"))
		if err != nil {
			return nil, fmt.Errorf("read device address for %s: %w", entry.Name(), err)
		}
		bus, err := strconv.Atoi(strings.TrimSpace(string(busBytes)))
		if err != nil {
			return nil, fmt.Errorf("parse bus number for %s: %w", entry.Name(), err)
		}
		address, err := strconv.Atoi(strings.TrimSpace(string(addressBytes)))
		if err != nil {
			return nil, fmt.Errorf("parse device address for %s: %w", entry.Name(), err)
		}

		device := Device{SysfsName: entry.Name(), Bus: bus, Address: address}
		if productBytes, err := os.ReadFile(filepath.Join(base, "product")); err == nil {
			device.Product = strings.TrimSpace(string(productBytes))
		}
		if serialBytes, err := os.ReadFile(filepath.Join(base, "serial")); err == nil {
			device.Serial = strings.TrimSpace(string(serialBytes))
		}
		if driverPath, err := filepath.EvalSymlinks(filepath.Join(base+":1.0", "driver")); err == nil {
			device.Driver = filepath.Base(driverPath)
		}
		devices = append(devices, device)
	}

	return devices, nil
}

func (d Device) ReadStatus(timeout time.Duration) ([]byte, error) {
	if timeout <= 0 || timeout > 10*time.Second {
		return nil, fmt.Errorf("timeout %s is outside the permitted range (0, 10s]", timeout)
	}
	connection, err := d.open()
	if err != nil {
		return nil, err
	}
	defer connection.close()

	request := []byte{0x1b, 'i', 'F', 'S'}
	if err := connection.writeExact(request, timeout); err != nil {
		return nil, fmt.Errorf("write status request: %w", err)
	}

	response, err := readStatus(connection, timeout)
	if err != nil {
		return nil, fmt.Errorf("read status: %w", err)
	}

	return response, nil
}

func (d Device) ReadExtendedFileList(timeout time.Duration, maximumRecords int) (int, []byte, error) {
	if timeout <= 0 || timeout > 10*time.Second {
		return 0, nil, fmt.Errorf("timeout %s is outside the permitted range (0, 10s]", timeout)
	}
	if maximumRecords <= 0 || maximumRecords > 1024 {
		return 0, nil, fmt.Errorf("maximum record count %d is outside the permitted range [1, 1024]", maximumRecords)
	}

	connection, err := d.open()
	if err != nil {
		return 0, nil, err
	}
	defer connection.close()

	request := []byte{0x1b, 'i', 'F', 'l', 0x00}
	if err := connection.writeExact(request, timeout); err != nil {
		return 0, nil, fmt.Errorf("write extended file-list request: %w", err)
	}
	return readExtendedFileList(connection, timeout, maximumRecords)
}

func readExtendedFileList(connection protocolConnection, timeout time.Duration, maximumRecords int) (int, []byte, error) {
	if timeout <= 0 {
		return 0, nil, fmt.Errorf("USB read timeout must be positive")
	}
	deadline := time.Now().Add(timeout)
	firstPacket := make([]byte, 64)
	firstPacketLength := 0
	for firstPacketLength == 0 {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, nil, fmt.Errorf("extended file-list read timed out before the first packet")
		}
		var err error
		firstPacketLength, err = connection.bulk(BulkInEndpoint, firstPacket, remaining)
		if err != nil {
			return 0, nil, fmt.Errorf("read extended file-list first packet: %w", err)
		}
	}
	if firstPacketLength < 2 {
		return 0, nil, fmt.Errorf("extended file-list first packet is %d bytes; need at least 2", firstPacketLength)
	}
	count := int(firstPacket[0]) | int(firstPacket[1])<<8
	if count > maximumRecords {
		return 0, nil, fmt.Errorf("printer reported %d records; safety limit is %d", count, maximumRecords)
	}
	if count == 0 {
		if firstPacketLength != 2 {
			return 0, nil, fmt.Errorf("printer reported no records but returned %d trailing bytes", firstPacketLength-2)
		}
		return 0, []byte{}, nil
	}

	data := make([]byte, count*128)
	initialDataLength := firstPacketLength - 2
	if initialDataLength > len(data) {
		return 0, nil, fmt.Errorf("first packet contains %d record bytes; expected %d total", initialDataLength, len(data))
	}
	copy(data, firstPacket[2:firstPacketLength])
	if err := readExact(connection, data[initialDataLength:], time.Until(deadline)); err != nil {
		return 0, nil, fmt.Errorf("read %d extended file-list records: %w", count, err)
	}
	return count, data, nil
}

func (d Device) open() (*connection, error) {
	path := fmt.Sprintf("/dev/bus/usb/%03d/%03d", d.Bus, d.Address)
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	interfaceNumber := InterfaceNumber
	ioctl := func(request uintptr, argument unsafe.Pointer) syscall.Errno {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), request, uintptr(argument))
		return errno
	}
	detachedKernelDriver, err := claimInterface(interfaceNumber, ioctl)
	if err != nil {
		file.Close()
		if errors.Is(err, syscall.EBUSY) {
			return nil, fmt.Errorf("claim interface 0: it is in use by %q; stop print jobs and unbind that driver first", d.Driver)
		}
		return nil, fmt.Errorf("claim interface 0: %w", err)
	}
	return &connection{
		file:                 file,
		interfaceNumber:      interfaceNumber,
		detachedKernelDriver: detachedKernelDriver,
		ioctl:                ioctl,
	}, nil
}

func claimInterface(interfaceNumber uint32, ioctl ioctlFunc) (bool, error) {
	claimRequest := (iocRead << 30) | (unsafe.Sizeof(interfaceNumber) << 16) | (usbdevfsType << 8) | usbdevfsClaimNR
	if errno := ioctl(claimRequest, unsafe.Pointer(&interfaceNumber)); errno == 0 {
		return false, nil
	} else if !errors.Is(errno, syscall.EBUSY) {
		return false, errno
	}

	detach := disconnectClaim{Interface: interfaceNumber, Flags: 1}
	copy(detach.Driver[:], "usblp")
	detachRequest := (iocRead << 30) | (unsafe.Sizeof(detach) << 16) | (usbdevfsType << 8) | usbdevfsDetachNR
	if errno := ioctl(detachRequest, unsafe.Pointer(&detach)); errno != 0 {
		return false, errno
	}
	return true, nil
}

func (c *connection) close() {
	releaseRequest := (iocRead << 30) | (unsafe.Sizeof(c.interfaceNumber) << 16) | (usbdevfsType << 8) | usbdevfsReleaseNR
	_ = c.ioctl(releaseRequest, unsafe.Pointer(&c.interfaceNumber))
	if c.detachedKernelDriver {
		connectCommand := int32((usbdevfsType << 8) | usbdevfsConnectNR)
		connect := interfaceIoctl{Interface: int32(c.interfaceNumber), Command: connectCommand}
		connectRequest := ((iocRead | iocWrite) << 30) | (unsafe.Sizeof(connect) << 16) | (usbdevfsType << 8) | usbdevfsIoctlNR
		_ = c.ioctl(connectRequest, unsafe.Pointer(&connect))
	}
	_ = c.file.Close()
}

func (c *connection) writeExact(data []byte, timeout time.Duration) error {
	transferred, err := c.bulk(BulkOutEndpoint, data, timeout)
	if err != nil {
		return err
	}
	if transferred != len(data) {
		return fmt.Errorf("short USB write: wrote %d of %d bytes", transferred, len(data))
	}
	return nil
}

func readExact(connection protocolConnection, data []byte, timeout time.Duration) error {
	if timeout <= 0 {
		return fmt.Errorf("USB read timeout must be positive")
	}
	deadline := time.Now().Add(timeout)
	for offset := 0; offset < len(data); {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("USB read timed out after %d of %d bytes", offset, len(data))
		}
		end := len(data)
		if end-offset > maxBulkReadLength {
			end = offset + maxBulkReadLength
		}
		transferred, err := connection.bulk(BulkInEndpoint, data[offset:end], remaining)
		if err != nil {
			return err
		}
		if transferred == 0 {
			continue
		}
		offset += transferred
	}
	return nil
}

func (c *connection) bulk(endpoint uint32, data []byte, timeout time.Duration) (int, error) {
	timeoutMilliseconds := timeout / time.Millisecond
	if timeoutMilliseconds < 1 {
		timeoutMilliseconds = 1
	}
	transfer := bulkTransfer{
		Endpoint: endpoint,
		Length:   uint32(len(data)),
		Timeout:  uint32(timeoutMilliseconds),
		Data:     unsafe.Pointer(&data[0]),
	}
	request := ((iocRead | iocWrite) << 30) | (unsafe.Sizeof(transfer) << 16) | (usbdevfsType << 8) | usbdevfsBulkNR
	transferred, _, errno := syscall.Syscall(syscall.SYS_IOCTL, c.file.Fd(), request, uintptr(unsafe.Pointer(&transfer)))
	if errno != 0 {
		return 0, fmt.Errorf("bulk transfer on endpoint %#x: %w", endpoint, errno)
	}
	return int(transferred), nil
}
