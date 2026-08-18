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

This software is experimental. The read-only operations and offline simulations have been tested with a PT-D600. A physical PT-D600 successfully received and verified the `FP-MAIN` V1.04 update. The automatic final-status recovery is based on that captured session and deterministic tests, but it has not had a second physical-hardware test.

Brother firmware packages are not included in this repository. Download these packages from the [official PT-D600 download page](https://support.brother.com/g/b/downloadlist.aspx?c=us&lang=en&os=10010&prod=d600eus):

- Select **Firmware Update Tool** to get the FP-MAIN firmware package.
- Select **Font Update Tool** to get the FP-FONT and FP-COLOR package.

The Brother downloads are Windows executables. Run each executable with an archive tool to extract its ZIP package. The examples below use the package names from the tested United States releases.

See [PT-D600 Firmware Update Protocol](docs/protocol.md) for the command sequence, byte layouts, and reverse-engineering evidence.

> [!CAUTION]
> Keep the printer connected to power and USB during a live update. An interruption can cause an incomplete update.

## Requirements

- Linux
- Go 1.22 or later
- A Brother PT-D600 connected through USB
- Permission to open the applicable `/dev/bus/usb` device

The updater claims USB interface 0 for the complete update session. Stop active print jobs before you use the updater.

If `usblp` owns the interface, the updater temporarily disconnects that driver. The updater reconnects `usblp` when the command ends or fails. The updater does not disconnect an unexpected driver.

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

Probe the initialization and status response in Transfer mode:

```bash
sudo ./ptd600 \
  -transfer-probe \
  -serial 000M6Z291871 \
  -timeout 2s
```

This probe sends only `ESC i F I` and `ESC i F S`. It sends both commands before it reads and validates one status reply. It does not request inventory or send firmware data.

Read one queued status without sending a command:

```bash
sudo ./ptd600 \
  -pending-status \
  -pending-timeout 60s \
  -serial 000M6Z291871
```

Use this diagnostic command after a final transfer-status timeout. It performs one bulk IN read and does not send USB data.

If the pending status is an accepted completion acknowledgement, finalize the completed transfer without resending firmware:

```bash
sudo ./ptd600 \
  -finalize-update pfted600w104us.zip \
  -serial 000M6Z291871 \
  -confirm-update 000M6Z291871 \
  -timeout 10s \
  -reconnect-timeout 45s
```

This recovery command sends the mode-change and restart commands. It reconnects by serial number and verifies the installed descriptors against the package. It does not send a firmware descriptor or payload.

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

The updater does not provide a forced downgrade or reinstall option. Do not use firmware downgrade as a protocol test. A downgrade needs a complete authentic PD3 image for the older version and can make the printer unusable.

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

### Start the printer in Transfer mode

The printer must be in Transfer mode before an update. The updater cannot start this mode through USB.

1. Turn the printer off.
2. Disconnect the USB cable from the printer.
3. Press and hold the **Preview** key.
4. While you hold the **Preview** key, press and release the **Power** key.
5. When the printer starts in Transfer mode, release the **Preview** key.
6. Connect the USB cable.

Brother specifies this procedure in its [PT-D600 firmware-update instructions](https://support.brother.com/g/b/sp/faqend.aspx?c=as_ot&faqid=faqp00100594_000&ftype3=100173&lang=en&prod=d600eas).

The USB product ID and the normal status response do not identify Transfer mode. Make sure that the printer display shows Transfer mode. The updater also requires the initialization reply that the printer sends only in Transfer mode.

> CAUTION: Do not start an update in the normal label-editing mode. The printer does not accept the firmware descriptor in that mode.

Update the main firmware:

```bash
sudo ./ptd600 \
  -update pfted600w104us.zip \
  -serial 000M6Z291871 \
  -confirm-update 000M6Z291871 \
  -timeout 2s \
  -completion-timeout 2m \
  -reconnect-timeout 45s
```

Update the character sets:

```bash
sudo ./ptd600 \
  -update pcted600w101us.zip \
  -serial 000M6Z291871 \
  -confirm-update 000M6Z291871 \
  -timeout 2s \
  -completion-timeout 2m \
  -reconnect-timeout 45s
```

Before a transfer, the updater checks the device identity, inventory, component, region suffix, version, and descriptor. It transfers only components with an `update` decision.

The updater reports progress after each printer-requested batch is acknowledged. During final status recovery, it keeps the current interface claimed while the printer remains at the same USB address. If the printer disappears or changes address, the updater finds the same serial number and reads the queued completion status without sending a command. Use `-completion-timeout` to set the total recovery window.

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

## Development transparency

The code in this project was derived with the assistance of OpenAI Codex using `gpt-5.6-sol` with medium reasoning effort.

This independent project is not affiliated with or endorsed by Brother Industries, Ltd. Brother and P-touch are trademarks of their respective owners.

## License

This project is available under the [Apache License 2.0](LICENSE).
