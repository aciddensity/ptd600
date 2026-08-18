//go:build linux

package usbfs

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"syscall"
	"time"

	"brother-d600-updater/internal/ptouch"
)

type protocolConnection interface {
	writeExact([]byte, time.Duration) error
	bulk(uint32, []byte, time.Duration) (int, error)
	close()
}

func isUSBDisconnect(err error) bool {
	return errors.Is(err, syscall.ENODEV) || errors.Is(err, syscall.ESHUTDOWN) || errors.Is(err, syscall.ENXIO)
}

func readStatus(connection protocolConnection, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("USB read timeout must be positive")
	}
	deadline := time.Now().Add(timeout)
	packet := make([]byte, 64)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, fmt.Errorf("USB status read timed out")
		}
		packetLength, err := connection.bulk(BulkInEndpoint, packet, remaining)
		if err != nil {
			return nil, err
		}
		if packetLength == 0 {
			continue
		}
		if packetLength < 0 || packetLength > len(packet) {
			return nil, fmt.Errorf("USB status read returned invalid packet length %d", packetLength)
		}
		if packetLength != ptouch.StatusLength {
			return nil, fmt.Errorf("USB status packet is %d bytes; want %d: %s", packetLength, ptouch.StatusLength, hex.EncodeToString(packet[:packetLength]))
		}
		return packet[:packetLength], nil
	}
}

// Updater owns a claimed PT-D600 interface for the complete update session.
type Updater struct {
	device            Device
	timeout           time.Duration
	completionTimeout time.Duration
	reconnectTimeout  time.Duration
	pollInterval      time.Duration
	connection        protocolConnection
	awaitingReconnect bool
	findDevices       func() ([]Device, error)
	openDevice        func(Device) (protocolConnection, error)
}

type UpdaterOptions struct {
	Timeout           time.Duration
	CompletionTimeout time.Duration
	ReconnectTimeout  time.Duration
}

func NewUpdater(device Device, options UpdaterOptions) (*Updater, error) {
	if device.Serial == "" {
		return nil, fmt.Errorf("a device serial number is required for update reconnect")
	}
	if options.Timeout <= 0 || options.Timeout > 10*time.Second {
		return nil, fmt.Errorf("timeout %s is outside the permitted range (0, 10s]", options.Timeout)
	}
	if options.CompletionTimeout <= 0 || options.CompletionTimeout > 10*time.Minute {
		return nil, fmt.Errorf("completion timeout %s is outside the permitted range (0, 10m]", options.CompletionTimeout)
	}
	if options.ReconnectTimeout <= 0 || options.ReconnectTimeout > 2*time.Minute {
		return nil, fmt.Errorf("reconnect timeout %s is outside the permitted range (0, 2m]", options.ReconnectTimeout)
	}
	return &Updater{
		device:            device,
		timeout:           options.Timeout,
		completionTimeout: options.CompletionTimeout,
		reconnectTimeout:  options.ReconnectTimeout,
		pollInterval:      250 * time.Millisecond,
		findDevices:       FindDevices,
		openDevice: func(device Device) (protocolConnection, error) {
			return device.open()
		},
	}, nil
}

func (u *Updater) matchingDevices() ([]Device, error) {
	devices, err := u.findDevices()
	if err != nil {
		return nil, err
	}
	matching := make([]Device, 0, 1)
	for _, device := range devices {
		if device.Serial == u.device.Serial {
			matching = append(matching, device)
		}
	}
	return matching, nil
}

func (u *Updater) Close() {
	if u.connection != nil {
		u.connection.close()
		u.connection = nil
	}
}

func (u *Updater) Connect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.connection != nil {
		return nil
	}
	connection, err := u.openDevice(u.device)
	if err != nil {
		return err
	}
	u.connection = connection
	return nil
}

func (u *Updater) Initialize(ctx context.Context) error {
	_, err := u.initialize(ctx)
	return err
}

func (u *Updater) initialize(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if u.connection == nil {
		connection, err := u.openDevice(u.device)
		if err != nil {
			return nil, err
		}
		u.connection = connection
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'I'}, u.timeout); err != nil {
		return nil, fmt.Errorf("write initialize command: %w", err)
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'S'}, u.timeout); err != nil {
		return nil, fmt.Errorf("write initialization status request: %w", err)
	}
	response, err := readStatus(u.connection, u.timeout)
	if err != nil {
		return nil, fmt.Errorf("read initialization status: %w; start the printer in Transfer mode", err)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		return nil, fmt.Errorf("parse initialization status: %w", err)
	}
	if !status.HeaderValid || !status.PTD600Identity || status.StatusType != 0 {
		return nil, fmt.Errorf("initialization status is not a PT-D600 status reply")
	}
	return response, nil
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
	response, err := readStatus(u.connection, u.timeout)
	if err != nil {
		return ptouch.Status{}, fmt.Errorf("read status: %w", err)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		return ptouch.Status{}, err
	}
	return status, nil
}

func (u *Updater) ProbeTransferStatus(ctx context.Context) ([]byte, error) {
	return u.initialize(ctx)
}

func (u *Updater) PendingStatus(ctx context.Context, timeout time.Duration) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if timeout <= 0 || timeout > 2*time.Minute {
		return nil, fmt.Errorf("pending-status timeout %s is outside the permitted range (0, 2m]", timeout)
	}
	if u.connection == nil {
		connection, err := u.openDevice(u.device)
		if err != nil {
			return nil, err
		}
		u.connection = connection
	}
	response, err := readStatus(u.connection, timeout)
	if err != nil {
		return nil, fmt.Errorf("read pending status without sending a command: %w", err)
	}
	return response, nil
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
	return readStatus(u.connection, u.timeout)
}

func (u *Updater) ReadCompletionStatus(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if u.connection == nil {
		return nil, fmt.Errorf("USB interface is not connected")
	}
	completionContext, cancel := context.WithTimeout(ctx, u.completionTimeout)
	defer cancel()
	completionDeadline, _ := completionContext.Deadline()
	var lastErr error
	for {
		if u.connection != nil {
			readTimeout := u.timeout
			if remaining := time.Until(completionDeadline); remaining < readTimeout {
				readTimeout = remaining
			}
			response, err := readStatus(u.connection, readTimeout)
			if err == nil {
				return response, nil
			}
			lastErr = err
			if isUSBDisconnect(err) {
				u.connection.close()
				u.connection = nil
			}
		}

		matching, err := u.matchingDevices()
		if err != nil {
			lastErr = err
		} else {
			if len(matching) > 1 {
				return nil, fmt.Errorf("multiple PT-D600 devices report serial %q during completion recovery", u.device.Serial)
			}
			if len(matching) == 1 {
				sameAddress := matching[0].Bus == u.device.Bus && matching[0].Address == u.device.Address
				if u.connection == nil || !sameAddress {
					if u.connection != nil {
						u.connection.close()
						u.connection = nil
					}
					connection, openErr := u.openDevice(matching[0])
					if openErr != nil {
						lastErr = openErr
					} else {
						u.device = matching[0]
						u.connection = connection
					}
				}
			} else if u.connection != nil {
				u.connection.close()
				u.connection = nil
			}
		}

		timer := time.NewTimer(u.pollInterval)
		select {
		case <-completionContext.Done():
			timer.Stop()
			if lastErr != nil {
				return nil, fmt.Errorf("recover final status for PT-D600 serial %q: %w (last transient error: %v)", u.device.Serial, completionContext.Err(), lastErr)
			}
			return nil, fmt.Errorf("recover final status for PT-D600 serial %q: %w", u.device.Serial, completionContext.Err())
		case <-timer.C:
		}
	}
}

func (u *Updater) recoverConnection(ctx context.Context) error {
	if u.connection != nil {
		u.connection.close()
		u.connection = nil
	}
	recoveryContext, cancel := context.WithTimeout(ctx, u.reconnectTimeout)
	defer cancel()
	var lastErr error
	for {
		matching, err := u.matchingDevices()
		if err != nil {
			lastErr = err
		} else if len(matching) > 1 {
			return fmt.Errorf("multiple PT-D600 devices report serial %q during connection recovery", u.device.Serial)
		} else if len(matching) == 1 {
			connection, openErr := u.openDevice(matching[0])
			if openErr != nil {
				lastErr = openErr
			} else {
				u.device = matching[0]
				u.connection = connection
				return nil
			}
		}

		timer := time.NewTimer(u.pollInterval)
		select {
		case <-recoveryContext.Done():
			timer.Stop()
			if lastErr != nil {
				return fmt.Errorf("recover PT-D600 serial %q connection: %w (last transient error: %v)", u.device.Serial, recoveryContext.Err(), lastErr)
			}
			return fmt.Errorf("recover PT-D600 serial %q connection: %w", u.device.Serial, recoveryContext.Err())
		case <-timer.C:
		}
	}
}

func (u *Updater) ChangeMode(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.connection == nil {
		return fmt.Errorf("USB interface is not connected")
	}
	if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'M'}, u.timeout); err != nil {
		if !isUSBDisconnect(err) {
			return fmt.Errorf("write mode-change command: %w", err)
		}
		if recoveryErr := u.recoverConnection(ctx); recoveryErr != nil {
			return fmt.Errorf("recover after mode-change write failed with %v: %w", err, recoveryErr)
		}
		if err := u.connection.writeExact([]byte{0x1b, 'i', 'F', 'M'}, u.timeout); err != nil {
			return fmt.Errorf("write mode-change command after reconnect: %w", err)
		}
	}
	response, err := u.ReadCompletionStatus(ctx)
	if err != nil {
		return fmt.Errorf("read mode-change acknowledgement: %w", err)
	}
	status, err := ptouch.ParseStatus(response)
	if err != nil {
		return fmt.Errorf("parse mode-change acknowledgement: %w", err)
	}
	if !status.HeaderValid || !status.PTD600Identity || status.StatusType != 1 || status.ErrorInformation1 != 0 || status.ErrorInformation2 != 0 {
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
		matching, err := u.matchingDevices()
		if err != nil {
			lastErr = err
		} else {
			originalPresent := false
			for _, device := range matching {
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
