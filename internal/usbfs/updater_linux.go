//go:build linux

package usbfs

import (
	"context"
	"fmt"
	"time"

	"brother-d600-updater/internal/ptouch"
)

type protocolConnection interface {
	writeExact([]byte, time.Duration) error
	readExact([]byte, time.Duration) error
	bulk(uint32, []byte, time.Duration) (int, error)
	close()
}

// Updater owns a claimed PT-D600 interface for the complete update session.
type Updater struct {
	device            Device
	timeout           time.Duration
	reconnectTimeout  time.Duration
	pollInterval      time.Duration
	connection        protocolConnection
	awaitingReconnect bool
	findDevices       func() ([]Device, error)
	openDevice        func(Device) (protocolConnection, error)
}

func NewUpdater(device Device, timeout, reconnectTimeout time.Duration) (*Updater, error) {
	if device.Serial == "" {
		return nil, fmt.Errorf("a device serial number is required for update reconnect")
	}
	if timeout <= 0 || timeout > 10*time.Second {
		return nil, fmt.Errorf("timeout %s is outside the permitted range (0, 10s]", timeout)
	}
	if reconnectTimeout <= 0 || reconnectTimeout > 2*time.Minute {
		return nil, fmt.Errorf("reconnect timeout %s is outside the permitted range (0, 2m]", reconnectTimeout)
	}
	return &Updater{
		device:           device,
		timeout:          timeout,
		reconnectTimeout: reconnectTimeout,
		pollInterval:     250 * time.Millisecond,
		findDevices:      FindDevices,
		openDevice: func(device Device) (protocolConnection, error) {
			return device.open()
		},
	}, nil
}

func (u *Updater) Close() {
	if u.connection != nil {
		u.connection.close()
		u.connection = nil
	}
}

func (u *Updater) Initialize(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.connection == nil {
		connection, err := u.openDevice(u.device)
		if err != nil {
			return err
		}
		u.connection = connection
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'I'}, u.timeout); err != nil {
		return fmt.Errorf("write initialize command: %w", err)
	}
	return nil
}

func (u *Updater) Status(ctx context.Context) (ptouch.Status, error) {
	if err := ctx.Err(); err != nil {
		return ptouch.Status{}, err
	}
	if u.connection == nil {
		return ptouch.Status{}, fmt.Errorf("USB interface is not connected")
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'S'}, u.timeout); err != nil {
		return ptouch.Status{}, fmt.Errorf("write status request: %w", err)
	}
	response := make([]byte, ptouch.StatusLength)
	if err := u.connection.readExact(response, u.timeout); err != nil {
		return ptouch.Status{}, fmt.Errorf("read status: %w", err)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		return ptouch.Status{}, err
	}
	return status, nil
}

func (u *Updater) Inventory(ctx context.Context) (ptouch.FileList, error) {
	if err := ctx.Err(); err != nil {
		return ptouch.FileList{}, err
	}
	if u.connection == nil {
		return ptouch.FileList{}, fmt.Errorf("USB interface is not connected")
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'l', 0x00}, u.timeout); err != nil {
		return ptouch.FileList{}, fmt.Errorf("write extended file-list request: %w", err)
	}
	count, data, err := readExtendedFileList(u.connection, u.timeout, ptouch.MaxFileRecords)
	if err != nil {
		return ptouch.FileList{}, err
	}
	list, err := ptouch.ParseExtendedFileList(count, data)
	if err != nil {
		return ptouch.FileList{}, err
	}
	return list, nil
}

func (u *Updater) WriteFrame(data []byte) error {
	if u.connection == nil {
		return fmt.Errorf("USB interface is not connected")
	}
	return u.connection.writeExact(data, u.timeout)
}

func (u *Updater) ReadStatus() ([]byte, error) {
	if u.connection == nil {
		return nil, fmt.Errorf("USB interface is not connected")
	}
	response := make([]byte, ptouch.StatusLength)
	if err := u.connection.readExact(response, u.timeout); err != nil {
		return nil, err
	}
	return response, nil
}

func (u *Updater) ChangeMode(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.connection == nil {
		return fmt.Errorf("USB interface is not connected")
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'M'}, u.timeout); err != nil {
		return fmt.Errorf("write mode-change command: %w", err)
	}
	response := make([]byte, ptouch.StatusLength)
	if err := u.connection.readExact(response, u.timeout); err != nil {
		return fmt.Errorf("read mode-change acknowledgement: %w", err)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		return fmt.Errorf("parse mode-change acknowledgement: %w", err)
	}
	if !status.HeaderValid || !status.PTD600Identity || status.StatusType != 1 {
		return fmt.Errorf("mode-change acknowledgement is not an accepted PT-D600 status")
	}
	return nil
}

func (u *Updater) Restart(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.connection == nil {
		return fmt.Errorf("USB interface is not connected")
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'm'}, u.timeout); err != nil {
		return fmt.Errorf("write restart command: %w", err)
	}
	u.connection.close()
	u.connection = nil
	u.awaitingReconnect = true
	return nil
}

func (u *Updater) Reconnect(ctx context.Context) error {
	if !u.awaitingReconnect {
		return fmt.Errorf("restart has not been requested")
	}
	reconnectContext, cancel := context.WithTimeout(ctx, u.reconnectTimeout)
	defer cancel()

	departureObserved := false
	var lastErr error
	for {
		devices, err := u.findDevices()
		if err != nil {
			lastErr = err
		} else {
			matching := make([]Device, 0, 1)
			originalPresent := false
			for _, device := range devices {
				if device.Serial != u.device.Serial {
					continue
				}
				matching = append(matching, device)
				if device.Bus == u.device.Bus && device.Address == u.device.Address {
					originalPresent = true
				}
			}
			if !originalPresent {
				departureObserved = true
			}
			if departureObserved && len(matching) > 1 {
				return fmt.Errorf("multiple PT-D600 devices report serial %q after restart", u.device.Serial)
			}
			if departureObserved && len(matching) == 1 {
				connection, err := u.openDevice(matching[0])
				if err == nil {
					u.device = matching[0]
					u.connection = connection
					u.awaitingReconnect = false
					return nil
				}
				lastErr = err
			}
		}

		timer := time.NewTimer(u.pollInterval)
		select {
		case <-reconnectContext.Done():
			timer.Stop()
			if lastErr != nil {
				return fmt.Errorf("reconnect PT-D600 serial %q: %w", u.device.Serial, lastErr)
			}
			return fmt.Errorf("reconnect PT-D600 serial %q: %w", u.device.Serial, reconnectContext.Err())
		case <-timer.C:
		}
	}
}
