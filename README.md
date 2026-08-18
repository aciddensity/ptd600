# Brother PT-D600 Linux Updater

This project provides a Linux command-line updater for the Brother PT-D600 label printer. The program is written in Go and uses the Linux USB device filesystem directly.

The program can:

- Find a connected PT-D600.
- Read the printer status and component inventory.
- Inspect Brother firmware packages.
- Compare package versions with installed versions.
- Simulate the complete transfer protocol without a USB device.
- Transfer firmware and character-set images to the printer.
- Restart the printer and verify the installed descriptors.

## Project status

This software is experimental. The read-only operations and offline simulations have been tested with a PT-D600. The live update path has not yet been validated on physical hardware.

The repository includes these Brother update packages:

- `pfted600w104us.zip`: FP-MAIN firmware version `V0104ALL_USA`.
- `pcted600w101us.zip`: FP-FONT and FP-COLOR version `V0101ALL_USA`.

See [PT-D600 Firmware Update Protocol](docs/protocol.md) for the command sequence, byte layouts, and reverse-engineering evidence.

> [!CAUTION]
> Keep the printer connected to power and USB during a live update. An interruption can cause an incomplete update.

## Requirements

- Linux
- Go 1.22 or later
- A Brother PT-D600 connected through USB
- Permission to open the applicable `/dev/bus/usb` device

The updater claims USB interface 0 for the complete update session. Stop active print jobs before you use the updater.

If a kernel printer driver owns the interface, the command reports the driver name. Release that driver before you try the command again.

## Clone and build

```bash
git clone git@gitea:/acid/ptd600.git brother-d600-updater
cd brother-d600-updater
make build
```

The build creates the `ptd600` executable in the project directory.

## Read-only operations

List connected PT-D600 printers:

```bash
./ptd600 -list
```

Read the status of a specified printer:

```bash
sudo ./ptd600 -serial 000M6Z291871 -timeout 2s
```

Read the installed component inventory:

```bash
sudo ./ptd600 \
  -inventory \
  -serial 000M6Z291871 \
  -timeout 2s
```

Inspect a firmware package without a printer:

```bash
./ptd600 -inspect pfted600w104us.zip
```

Compare a package with the installed components:

```bash
sudo ./ptd600 \
  -plan pfted600w104us.zip \
  -serial 000M6Z291871 \
  -timeout 2s
```

The plan reports one of these decisions for each component:

- `update`: The package version is newer.
- `current`: The version and descriptor are equal.
- `skip_downgrade`: The installed version is newer.
- `install`, `review`, or `blocked`: The live updater refuses the package.

## Offline transfer simulation

Simulate the firmware transfer:

```bash
./ptd600 -simulate pfted600w104us.zip
```

Simulate the character-set transfers:

```bash
./ptd600 -simulate pcted600w101us.zip
```

The simulation reconstructs each payload from the generated USB frames. It compares the reconstructed SHA-256 value with the package payload.

Use `-batch-length` to change the simulated number of bytes requested by each printer status. The default is 65,536 bytes.

## Live update

Run the plan and simulation before the first live update. Use the same package for all three operations.

The live update requires `-serial`. It also requires the same value in `-confirm-update`. These options prevent an update to an unspecified printer.

Update the main firmware:

```bash
sudo ./ptd600 \
  -update pfted600w104us.zip \
  -serial 000M6Z291871 \
  -confirm-update 000M6Z291871 \
  -timeout 2s \
  -reconnect-timeout 45s
```

Update the character sets:

```bash
sudo ./ptd600 \
  -update pcted600w101us.zip \
  -serial 000M6Z291871 \
  -confirm-update 000M6Z291871 \
  -timeout 2s \
  -reconnect-timeout 45s
```

Before a transfer, the updater checks the device identity, inventory, component, region suffix, version, and descriptor. It transfers only components with an `update` decision.

After all transfers succeed, the updater changes the printer mode and restarts the printer. It finds the printer by serial number and verifies each installed descriptor.

If all package components are current, the command reports a verified result without a transfer or restart.

## Development

Format changed Go files:

```bash
make fmt
```

Run the test suite:

```bash
make test
```

Run all tests and static checks:

```bash
make check
```

The `check` target runs the standard tests, race detector, and `go vet`.

Build a development executable:

```bash
make build
```

The USB tests use scripted connections and do not write to a physical printer. The `-inspect` and `-simulate` operations also do not open USB.

## Supported device

The updater accepts only this USB identity:

- Vendor ID: `04f9`
- Product ID: `2074`
- Product: Brother PT-D600

The current implementation is Linux-specific.
