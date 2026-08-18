# PT-D600 Firmware Update Protocol

This document records the protocol information used by this project. It separates confirmed PT-D600 behavior from related Brother raster protocol information.

## Evidence

The implementation uses three types of evidence:

1. USB responses from a PT-D600 with serial number `000M6Z291871`.
2. Static analysis of the original Windows update program and transfer driver.
3. Brother raster command references for related P-touch models.

The related command references define the common 32-byte status layout. The PT-D600 firmware transfer protocol changes the meaning of some fields.

The analysis used these Windows files:

| File          | SHA-256                                                            |
| ------------- | ------------------------------------------------------------------ |
| `PtTrExp.exe` | `0fb9641de890682866d88305ffd725190e4b00ec69ecf25b803d584692b53c66` |
| `TRDRV.dll`   | `fdd7b3ac6b61f7d7177318d7665242143b349579f47199a43238f5fcbcb98595` |
| `ptfilot.dll` | `15eddf830d1f42c2f8bd58e9e8bd96d0c8eb7f29091607eff605c6e6059ec68b` |

These files came from the Brother update packages. They are not part of this repository.

Related Brother references:

- [PT-H500/P700/E500 Raster Command Reference](https://download.brother.com/welcome/docp000771/cv_pth500p700e500_eng_raster_111.pdf)
- [Brother SC-370PC Command Reference](https://download.brother.com/welcome/docp010104/cv_sc370pc_jpn_raster_100.pdf)

These references are not PT-D600 specifications. Use their value tables only where PT-D600 observations confirm the same structure.

## USB transport

The PT-D600 uses one USB printer interface.

| Property            | Value    |
| ------------------- | -------- |
| Vendor ID           | `04f9`   |
| Product ID          | `2074`   |
| Interface           | `0`      |
| Bulk OUT endpoint   | `0x02`   |
| Bulk IN endpoint    | `0x81`   |
| Maximum packet size | 64 bytes |

The device is self-powered. The Linux updater claims interface 0 for each complete update session. If `usblp` owns the interface, the updater disconnects it before the claim. The updater releases the interface and reconnects `usblp` during cleanup.

### Transfer-mode prerequisite

The PT-D600 must be in Transfer mode before an image transfer. No known USB command starts this mode.

Use this procedure:

1. Turn the printer off.
2. Disconnect the USB cable from the printer.
3. Press and hold the **Preview** key.
4. While you hold the **Preview** key, press and hold the **Power** key.
5. When the printer starts in Transfer mode, release the keys.
6. Connect the USB cable.

Brother specifies this procedure in its [PT-D600 firmware-update instructions](https://support.brother.com/g/b/sp/faqend.aspx?c=as_ot&faqid=faqp00100594_000&ftype3=100173&lang=en&prod=d600eas).

Transfer mode uses the same USB identity, `04f9:2074`, as the normal mode. Both modes also return the same observed status response to `ESC i F S`. Thus, the USB descriptor and the status command do not identify Transfer mode.

In Transfer mode, the updater sends `ESC i F I` and `ESC i F S` before it reads. The printer then returns one 32-byte status reply. Waiting for a reply before `ESC i F S` causes a timeout. A second read also causes a timeout.

In normal mode, the printer accepts `ESC i F D` and the 128-byte descriptor. It then returns a zero-length IN packet and does not return the 32-byte transfer status. No payload bytes are sent after this failure.

## File-transfer commands

The following commands are confirmed by `TRDRV.dll` and the Go simulations.

| Operation                  | ASCII form     | Bytes            | Response                        |
| -------------------------- | -------------- | ---------------- | ------------------------------- |
| Initialize transfer driver | `ESC i F I`    | `1b 69 46 49`    | Send `ESC i F S` before reading |
| Request status             | `ESC i F S`    | `1b 69 46 53`    | 32-byte status                  |
| Request extended inventory | `ESC i F l 00` | `1b 69 46 6c 00` | Count and descriptor records    |
| Begin image download       | `ESC i F D`    | `1b 69 46 44`    | Send a descriptor next          |
| Change mode                | `ESC i F M`    | `1b 69 46 4d`    | 32-byte acknowledgement         |
| Restart                    | `ESC i F m`    | `1b 69 46 6d`    | None                            |

Uppercase and lowercase command bytes are significant.

### Transfer-status probe

Use `-transfer-probe` to inspect the response after the initialization and status commands. The probe consumes, validates, and reports the reply.

The probe sends only these commands:

1. Send `ESC i F I`.
2. Send `ESC i F S`.
3. Read and validate the 32-byte reply.
4. Report the reply.
5. Close the USB connection.

The probe does not request inventory. It does not send `ESC i F D`, a PD3 descriptor, or payload data.

### Pending-status probe

Use `-pending-status` after a final transfer-status timeout. This probe reads one queued status packet without sending a USB command. Use `-pending-timeout` to set the read timeout. The permitted maximum is two minutes.

This probe can determine if the printer queued a completion status after the updater closed the previous USB connection.

If the probe returns an accepted completion acknowledgement, use `-finalize-update` with the same package. This recovery command sends `ESC i F M` and reads its acknowledgement. It then sends `ESC i F m`, reconnects by serial number, and verifies the installed descriptors. It does not send the download command, a descriptor, or payload data.

### Extended inventory

The inventory response starts with a little-endian 16-bit record count. The records start immediately after the count.

The printer can return a zero-length USB packet before the inventory response. The updater ignores this packet and continues to read within the original timeout.

Each record is a 128-byte PD3 descriptor. The first USB packet can contain the count and the first 62 descriptor bytes.

Do not request only the two count bytes from Linux `usbfs`. The remaining bytes in the packet cause an `EOVERFLOW` error.

### Image transfer

The image transfer sequence is:

1. Send `ESC i F D`.
2. Send the complete 128-byte PD3 descriptor.
3. Read a 32-byte status.
4. Read the requested byte count from offsets 24 through 27.
5. Send the requested payload bytes in chunks of 512 bytes or less.
6. Prefix each chunk with its little-endian 32-bit length.
7. Read another status after each requested batch.
8. Continue until the complete payload has an accepted final status.

Status type `0x01` is required during transfer. A zero requested length before completion is a transfer failure.

The printer can re-enumerate before the host receives the final status. The updater repeats bounded reads on the current connection while the printer remains at the same USB address. This behavior keeps the interface claimed during slow flash programming. If the printer disappears or changes address, the updater closes the old connection and finds the same serial number again. It reads the queued completion status from the new connection without sending a command. The `-completion-timeout` option limits the complete recovery operation.

If the USB address changes after the final status, the mode-change command can encounter a stale connection. The updater finds the same serial number, opens the current device, and retries the mode-change command once.

During the first physical V1.04 update, the printer accepted all 5,767,040 payload bytes in approximately seven minutes. The final read timed out after two seconds on USB device address 16. The printer then appeared at address 17 and remained in Transfer mode. A no-command read on address 17 returned status type `0x01`, zero requested bytes, and no errors. The recovery finalization sent the mode-change and restart commands, and the post-restart inventory matched the V1.04 descriptor.

A zero chunk length is an abort frame. It is not a successful end marker.

### Finalization

The original updater sends the mode-change command after all selected images transfer successfully. It requires status type `0x01` from that command.

The updater then sends the restart command without reading a response. The USB device disconnects and returns with a new device address.

The Go updater finds the new device by serial number. The printer is then in normal mode, so the updater does not send `ESC i F I` again. It reads the status and inventory, and then it compares each installed descriptor with the package descriptor.

## Status response

The status response has a 32-byte base section. Multi-byte phase values are big-endian. The firmware requested-byte value is little-endian.

On Linux, each status read supplies a 64-byte receive buffer to `usbfs`. The observed result is still exactly 32 bytes. A 32-byte receive buffer can cause `EOVERFLOW` in Transfer mode, even when the printer returns a 32-byte status. The updater rejects a nonzero result that is not exactly 32 bytes.

The updater ignores a zero-length IN packet and reads again within the original timeout. This action does not send more data to the printer.

| Offset | Size | Name                  | Interpretation                                                               |
| -----: | ---: | --------------------- | ---------------------------------------------------------------------------- |
|      0 |    1 | Marker                | `0x80` in the raster reference; `0x81` observed during PT-D600 file transfer |
|      1 |    1 | Packet length         | `0x20`                                                                       |
|      2 |    1 | Brother code          | ASCII `B`, `0x42`                                                            |
|    3–5 |    3 | Device identity       | PT-D600 is `30 6a 30`                                                        |
|      6 |    1 | Unknown PT-D600 field | `0x01` in the observed status; reserved in related raster references         |
|      7 |    1 | Reserved              | `0x00` observed                                                              |
|      8 |    1 | Error information 1   | Zero means that this byte reports no error                                   |
|      9 |    1 | Error information 2   | Zero means that this byte reports no error                                   |
|     10 |    1 | Media width           | Millimeters in related P-touch references                                    |
|     11 |    1 | Media type            | See the media table                                                          |
|     12 |    1 | Color count           | Model-dependent                                                              |
|     13 |    1 | Font field            | Model-dependent                                                              |
|     14 |    1 | Japanese font field   | Model-dependent                                                              |
|     15 |    1 | Mode                  | `0x00` means not specified in related references                             |
|     16 |    1 | Density               | Model-dependent                                                              |
|     17 |    1 | Media length          | Millimeters in related P-touch references                                    |
|     18 |    1 | Status type           | See the status-type table                                                    |
|     19 |    1 | Phase type            | See the phase table                                                          |
|  20–21 |    2 | Phase number          | Big-endian phase number                                                      |
|     22 |    1 | Notification number   | Zero means no notification in related references                             |
|     23 |    1 | Expansion length      | Additional status bytes after the base section                               |
|  24–27 |    4 | Requested bytes       | Little-endian byte count during firmware transfer                            |
|  28–31 |    4 | Unknown               | Preserved in `raw_hex`                                                       |

Offsets 24 through 29 contain color and hardware fields in some raster references. The PT-D600 file-transfer driver uses offsets 24 through 27 as a requested-byte count.

### Status types

|         Value | Human-readable value                     | Confidence                                                                             |
| ------------: | ---------------------------------------- | -------------------------------------------------------------------------------------- |
|        `0x00` | `reply_to_status_request`                | Observed on the PT-D600 and defined by related Brother references                      |
|        `0x01` | `completion_or_transfer_acknowledgement` | Required by the PT-D600 transfer driver; related references call it printing completed |
|        `0x02` | `error`                                  | Defined by related Brother references                                                  |
|        `0x03` | `exit_interface_mode_unused`             | Defined as unused by related references                                                |
|        `0x04` | `powered_off`                            | Defined by related Brother references                                                  |
|        `0x05` | `notification`                           | Defined by related Brother references                                                  |
|        `0x06` | `phase_change`                           | Defined by related Brother references                                                  |
| `0x07`–`0x20` | `unused`                                 | Defined by related Brother references                                                  |
| `0x21`–`0xff` | `reserved`                               | Defined by related Brother references                                                  |

The value at offset 18 is a response type. It is not the persistent operating mode.

### Error bits

The related PT-H500 raster reference defines these error bits. The decoder labels them, but a PT-D600 error response is still required to confirm each meaning.

| Byte |   Mask | Human-readable value   |
| ---: | -----: | ---------------------- |
|    8 | `0x01` | `no_media`             |
|    8 | `0x04` | `cutter_jam`           |
|    8 | `0x08` | `weak_batteries`       |
|    8 | `0x40` | `high_voltage_adapter` |
|    9 | `0x01` | `wrong_media`          |
|    9 | `0x10` | `cover_open`           |
|    9 | `0x20` | `overheating`          |

Unknown set bits get an `unknown_error` description. The original byte values remain in the JSON report.

### Phase values

| Phase type | Phase number | Human-readable value         |
| ---------: | -----------: | ---------------------------- |
|     `0x00` |          `0` | `idle_reception_possible`    |
|     `0x00` |          `1` | `feeding`                    |
|     `0x01` |          `0` | `printing`                   |
|     `0x01` |         `20` | `cover_open_while_receiving` |

Other phase values remain visible as numeric values and get an `unknown` description.

### Media types

The related PT-H500 raster reference defines these values. They are useful for PT-D600 diagnostics, but they are not confirmed for every tape type.

|  Value | Human-readable value      |
| -----: | ------------------------- |
| `0x00` | `no_media`                |
| `0x01` | `laminated_tape`          |
| `0x03` | `non_laminated_tape`      |
| `0x11` | `heat_shrink_tube`        |
| `0x17` | `heat_shrink_tube_3_to_1` |
| `0xff` | `incompatible_tape`       |

### Notifications

The related PT-H500 raster reference defines notification `0x01` as `cover_open` and `0x02` as `cover_closed`. Zero means no notification.

### Observed idle response

The PT-D600 returned this response to `ESC i F S`:

```text
81 20 42 30 6a 30 01 00 00 00 00 00 00 00 00 00
00 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00
```

The known interpretation is:

- The header and PT-D600 identity are valid.
- The error bytes report no error.
- The mode byte is `0x00`, or `not_specified`.
- The status type is `reply_to_status_request`.
- Phase `(0, 0)` is `idle_reception_possible`.
- The derived state is `idle`.
- The requested firmware byte count is zero.

Byte 6 is `0x01`. Its PT-D600 meaning is not known.

The status command reports these decoded fields for that response:

```json
{
  "errors": [],
  "error_description": "none",
  "media_type": 0,
  "media_type_description": "no_media",
  "mode": 0,
  "mode_description": "not_specified",
  "status_type": 0,
  "status_type_description": "reply_to_status_request",
  "phase_type": 0,
  "phase_number": 0,
  "phase_description": "idle_reception_possible",
  "state": "idle",
  "ready_for_commands": true
}
```

## Update package layout

The downloaded update file is a ZIP archive. It contains one or more PDZ files, which are also ZIP archives.

Each PDZ contains one or more PD3 images. A PD3 image has a 128-byte descriptor followed by its payload.

### PD3 descriptor

| Offset | Size | Name              | Encoding                        |
| -----: | ---: | ----------------- | ------------------------------- |
|      0 |    1 | Format            | `0x90`                          |
|      1 |    1 | Descriptor length | `0x80`                          |
|    2–4 |    3 | Device identity   | PT-D600 is `30 6a 30`           |
|    5–7 |    3 | Target code       | Raw bytes shown as hexadecimal  |
|  12–15 |    4 | Integrity field   | Algorithm not identified        |
|  16–19 |    4 | Payload length    | Little-endian unsigned integer  |
|  20–27 |    8 | Build timestamp   | Windows FILETIME, little-endian |
|  32–63 |   32 | Component         | NUL-padded ASCII                |
| 64–127 |   64 | Version           | NUL-padded ASCII                |

Confirmed target codes are:

| Target code | Component  |
| ----------- | ---------- |
| `000106`    | `FP-BOOT`  |
| `000006`    | `FP-MAIN`  |
| `000003`    | `FP-FONT`  |
| `001003`    | `FP-COLOR` |

The updater permits writes only to `FP-MAIN`, `FP-FONT`, and `FP-COLOR`. It rejects `FP-BOOT` images.

## Installed inventory observed

The test printer returned four descriptors:

| Component  | Target   | Installed version |
| ---------- | -------- | ----------------- |
| `FP-BOOT`  | `000106` | `V0100ALL_USA`    |
| `FP-MAIN`  | `000006` | `V0102ALL_USA`    |
| `FP-FONT`  | `000003` | `V0101ALL_USA`    |
| `FP-COLOR` | `001003` | `V0101ALL_USA`    |

The firmware package contains `FP-MAIN` version `V0104ALL_USA`. The character-set package contains `FP-FONT` and `FP-COLOR` version `V0101ALL_USA`.

## Unknowns and constraints

- The meaning of status byte 6 is unknown.
- The PD3 integrity-field algorithm is unknown.
- The mode byte does not identify the proprietary file-transfer state in observed responses.
- The related raster references can differ from PT-D600 firmware behavior.
- A live firmware write has not yet been validated on physical hardware.

Preserve `raw_hex` in diagnostic reports. New observations can extend these tables without losing unknown fields.
