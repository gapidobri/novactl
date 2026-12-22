# NovaStar VX protocol notes (from NovaLCT)

Derived from ILSpy decompilation of NovaLCT (`decompiled/`, not committed).
Source references are `Assembly › Class` names. **Status:** everything below
is from static analysis and has not yet been checked against a VX4S-N or VX1000.
Items marked ⚠ are the most likely to differ on real hardware.

## Architecture

NovaLCT.exe never touches hardware. A separate process, `MarsServerProvider.exe`,
owns the USB, serial and Ethernet links. NovaLCT sends it text-serialised
requests over local TCP. novactl talks to the controller directly over USB or
the network, replacing both.

## Network transport (`WanLanController`, `WanLanDeviceFinder`)

- **Control:** TCP port **5200**, carrying the same frames as USB with no
  wrapper, login or keepalive message. NovaLCT allows 1 s to connect.
- **Discovery:** NovaLCT broadcasts the ASCII text `rqProMI:` to UDP **3800**,
  from local port 3800 on each interface, and collects replies for 2 s. A
  reply starting `rpProMI:` means a controller at the sender's IP, port 5200.
  If it contains `H_SUB_CARD@^^@`, each 4-digit number is the TCP port of one
  sub-card at that IP.
- novactl: `discover`, and `-host IP[:PORT]` with any command. It broadcasts to
  each subnet's own address, because macOS sends 255.255.255.255 out of one
  interface only. Replies are matched to requests by serial, op and address. A
  dropped connection is reopened for the next request; writes aren't resent.
- There is no authentication: anyone on the network can control the wall.
- Tested against a simulated controller only, not yet on hardware.

## USB transport (`Nova.IO.Communication.UsbController`)

- Device: **VID 0x0483, PID 0x5720**. On Windows it uses the libusb-win32 driver
  (`Nova_ProHD.inf`); on macOS, libusb works without a driver.
- Uses configuration 1. Claims the interface with class 0xFF, subclass 6 and
  protocol 0x50, falling back to interface 0 with bulk EP1 in and out.
- `MarsServerProvider.exe.config` sets `UsbCommMode=UDiskMode`:
  1. Send a 31-byte CBW: `"USBC"`, random tag, data length (LE32), flags 0x00,
     LUN 0, CB length 16, opcode **0xA2**, and byte 22 = 1.
  2. Send the frame. If its length is a multiple of 64, follow it with a
     zero-length packet.
  3. Read. If the data starts `AA 55`, it is the reply. Otherwise use the
     "old logic": send a CBW with flags 0x80, opcode **0xA3** and the expected
     length, read the data, then read the 13-byte `"USBS"` CSW.
  - ⚠ NovaLCT computes the old-logic read length from frame bytes [17] and
    [18] (off by one), so it usually asks for far more than it needs.
    novactl asks for the exact length. A short bulk read should behave the
    same, but this needs checking on hardware.
- `ComMode` sends raw frames, with no CBW.
- Opening the device drains stale input: up to 10 reads, 1 s timeout each.

## Frame format (`TGProtocolFramework › CommPackageRequestThirdGeneration`)

| off | len | field |
|---|---|---|
| 0 | 2 | `55 AA` request / `AA 55` reply |
| 2 | 1 | ack (0 = success in replies) |
| 3 | 1 | serial (random 0–254) |
| 4 | 1 | source: 0xFE = PC |
| 5 | 1 | destination: controller index in the cascade, 0xFF = all |
| 6 | 1 | device type: 0 = controller (sender), 1 = receiving card |
| 7 | 1 | output port (0-based), 0xFF = all |
| 8 | 2 | receiving card index on that port, 0xFFFF = all |
| 10 | 1 | op: 0 = read, 1 = write |
| 11 | 1 | reserved |
| 12 | 2 | register address, low 16 bits |
| 14 | 2 | register address, high 16 bits |
| 16 | 2 | length (read: bytes wanted; write: data length) |
| 18 | n | data (write requests and read replies only) |
| end | 2 | checksum = 0x5555 + Σ bytes[2 … end-2], LE16 |

All values are little-endian. Golden test: NovaLCT's `UsbCmdMaker.MakeTestPackCmd`
packet is reproduced byte for byte in `internal/proto/frame_test.go`.

## Operations

| Feature | Target | Register | Len | Notes |
|---|---|---|---|---|
| Model ID | controller | `0x00000002` | 2 | Same value as NovaLCT's `NSCardType`: VX4S-N = 0x612A, VX1000 = 0x620C |
| Serial number | controller | `0x00000016` | 8 | Shown as hex |
| Controller name | controller | `0x14000000` | 88 | Valid if b[0] = 0xA8; name length is b[17]; UTF-8 from b[18] |
| Cascade detect | controller | model ID at index 0, 1, 2… | | Stops at the first index that fails (`ControllerProcessor.HandshakeEquipment`) |
| Version method | controller | `0x0000001F` | 1 | `0x55` = the newer version block is supported |
| Version block (new) | controller | `0x18201000` | 256 | Decimal version in b[4..7]; UTF-8 remark from b[8] |
| MCU / FPGA version (old) | controller | `0x04000004` / `0x04100004` | 4 | Each byte LSB first, in hex, joined with `.` |
| Card count | controller | write `01` → `0x02800000` (port 0, card 0x00FF), then poll read `0x02800010` | 19 | Done when b[0] = 2; then 3 bytes per port (present, count LE16); 0xFF ends the list. A hidden NovaLCT feature (right-click on the connection indicator) that polls every 3 s, up to 3 times. ⚠ Only 6 ports fit. NovaLCT's version window doesn't use it: it probes card 0, 1, 2… on each port, up to the model's port count (`CustomTransform.GetPortNumber`: VX4S / VX4S-N = 4, VX1000 = 10). novactl falls back to the same probing. |
| Card model | card | `0x00000000` | 2 | |
| Card FPGA / MCU version | card | `0x08000004` / `0x09000004` | 4 | |
| Card status | card | `0x0A000000` | 4 | b0: bit7 = valid, bit0 = negative; b1 = temperature × 2 °C; b2: bit7 = valid, low 7 bits = humidity %; b3: bit7 = valid, low 7 bits = voltage × 0.1 V |
| Global brightness | card | `0x02000001` | 1 | 0–255; NovaLCT shows value/255 as a percentage |
| R / G / B brightness | card | `0x02000002`–`0x02000004` | 1 each | Used for colour temperature |
| Test pattern | card | `0x02000101` | 1 | 0 = normal, 2 red, 3 green, 4 blue, 5 white, 6 horizontal lines, 7 vertical lines, 8 diagonal, 9 grey ramp, 10 aging |
| Blackout (kill) | card | `0x02000100` | 1 | 0 = normal, 0xFF = black |
| Freeze (lock) | card | `0x02000102` | 1 | 0 = normal, 0xFF = freeze |
| Card parameter table | card | `0x02000000` | 512 | Receiving card config; see below |
| Module run-line table | card | `0x03000000` | TotalPoints × 2 (≤ 1664) | Read after the parameter table |
| R / G / B gamma tables | card | `0x05000000` / `0x05000200` / `0x05000400` | 512 each | |

### Receiving card configuration (`ScannerPropertyReader`, `ScanBoardProperty.FromArray`)

NovaLCT reads the 512-byte parameter table at `0x02000000`, then the module
run-line table and the three gamma tables. After that come chip-specific
extras: IR cabinet, flash topology, scan sequence, and per-chip registers.
novactl reads the common tables as plain reads (NovaLCT's "read file"
requests are ordinary reads that the server saves to a file), split into
256-byte requests like everything else. It skips a
table the card NACKs, as NovaLCT does. The chip-specific extras aren't read
yet.

Parameter table fields (multi-byte values little-endian; unused bytes 0xFF):

| Byte | Field |
|---|---|
| 0 | gamma × 10 |
| 1 / 2 / 3 / 4 / 5 | brightness, R, G, B, virtual-red |
| 7 | drive type: 0 concurrent, 5 serial |
| 8 | DCLK high ratio (& 0x7F) |
| 9 | data direction: 0 horizontal, 1 vertical |
| 10 / 11 | module width / height (px) |
| 12 | driver chip (`ChipType`); 0xFF → 255 + LE16 at 503 |
| 13 | scan (1 static, N = 1/N) |
| 14 | OE polarity |
| 15 | decoder (`DecodeType`) |
| 16 | data groups |
| 17–20 | data group order (nibbles) |
| 21 / 22 | modules per cabinet, X / Y |
| 23 / 25 | cabinet width / height (px, LE16) |
| 27 | physical data groups |
| 29 | points in run-line table (LE16) |
| 37 | gray depth (overridden by 473 & 0x7F if 10–16) |
| 39, 40 | `RefNumPerVs` per `FromArray`: (b40 >> 1) << 8 \| b39. ⚠ On the MBI5252 wall the card holds 77, but the `.rcfgx` XML says 64 for an identical table, so the UI value is derived some other way. novactl doesn't show it. |
| 41 | line bias |
| 103 | low nibble chip subtype, high nibble decoder subtype |
| 508 | IO extend |

`ScannerPropertyReaderConfig.ReadConfigBin` shows how NovaLCT stores these
blocks in a config bin. It has a 64-byte header with a CRC16 (seed 0x5555)
over the rest, stored at bytes 8–9. Then come chunks, each with a 32-byte
header: LE32 length at 0, LE32 card address at 6. In that layout the
parameter table is split into four chunks: `0x02000000`, `0x02000054`,
`0x0200009B` and `0x02000130`. novactl saves its own JSON format instead
(`novactl-rcfg/1`); it is not NovaLCT's `.rcfgx`.

### Screen Control sequences (`UC_SceeenControlOperate`)

- **Pattern:** test mode = N, wait 30 ms, lock = 0, kill = 0.
- **Normal:** lock = 0, test mode = 1, then test mode = 0, then kill = 0.
  NovaLCT always sends the two "normal" values as a 1→0 pair.
- NovaLCT writes per (controller, port) with card = 0xFFFF, and to redundant
  backup ports as well. novactl broadcasts by default.

### Addressing used by NovaLCT

- The multi-batch brightness dialog and the screen-config test mode broadcast
  to all controllers, ports and cards (0xFF / 0xFF / 0xFFFF). novactl does the
  same by default.
- The main display-adjust dialog writes once per (controller, port) pair, with
  card = 0xFFFF. Use `novactl --port N …` for that.
- Colour temperature: the Kelvin value is looked up in
  `CommonData/ColorTRGBMapping.bin`. That file is XML; only the `deg_2`
  entries are used, which cover 1700–9900 K in 100 K steps. Red, green and
  blue are then written as **three separate writes**.

## Resolved from code

- Port and card numbering: byte 0 = output 1 and card 1 (`ReadVisionInfo`
  shows `PortAddr + 1` and `ScanBoardAddr + 1`).
- Normal-video test pattern: see Screen Control sequences above.
- The VX1000 has no special handling anywhere in the communication or
  screen-control code. It uses the same protocol and registers as the VX4S.
- Demo mode (`DemoDeviceLogic`) builds fake device entries for the user
  interface only. It does not fake protocol replies.

## Independent confirmation (public sources)

| Item | NovaLCT (this analysis) | novasun docs¹ | MCTRL300 project² |
|---|---|---|---|
| Frame layout, 0x5555 + byte-sum LE checksum | ✓ | ✓ (4 published request packets and 1 reply match byte for byte, see `TestNovasunPublishedPackets`) | ✓ |
| Global brightness `0x02000001`, 0–255 | ✓ | ✓ | ✓ (hardware capture) |
| R/G/B brightness from `0x02000002` | ✓ | ✓ | – |
| Test pattern `0x02000101`, values 2–10 | ✓ | ✓ | ✓ (2–9) |
| Normal video | sends 1 then 0 | 0 | 1 |
| Kill `0x02000100`, lock `0x02000102`, 0 / 0xFF | ✓ | ✓ (COEX doc) | – |
| Controller model ID `0x00000002`, card model `0x00000000` | ✓ | ✓ | – |
| Card status block `0x0A000000` (temp ×0.5, humidity, voltage ×0.1) | ✓ | ✓ | – |
| Broadcast 0xFF / 0xFF / 0xFFFF, device type 0 = controller, 1 = card | ✓ | ✓ | per port with card 0xFFFF |
| Ack codes 1 timeout, 2 / 3 checksum, 4 unknown, 255 invalid | – | ✓ | – |

- **Normal video:** the sources disagree (0 vs 1). NovaLCT's 1→0 pair ends
  on 0 and passes through 1, so it satisfies both. novactl keeps it.
- **Broadcast acks:** novasun says broadcast writes don't get a meaningful
  acknowledgement. novactl now ignores the ack code on broadcast writes.
- **Erratum:** the published blue-pattern write acknowledgement has checksum
  `D7 58`, but both the formula and NovaLCT's validator give `D9 56`. It is
  treated as a document error.
- **Not independently confirmed:** the receiving-card version registers
  (`0x08000004` / `0x09000004`). novasun lists card firmware at
  `0x00000002` (4 bytes) instead. Check both on hardware.
- **USB** (`0483:5720`, UDisk CBW framing): no public source covers it. Those
  projects use the CP210x serial bridge (MCTRL300, `10c4:ea60`, 115200 8N1)
  or TCP 5200. They don't use the VX's native USB.

¹ https://github.com/legofsalmon/novasun (docs/protocol-register-bus.md; cites NovaStar M3 and COEX protocol documents, and partly NovaLCT decompilation)
² https://github.com/dietervansteenwegen/Novastar_MCTRL300_basic_controller (commands taken from logic-analyzer captures)

## Observed on hardware

VX4S-N (USB product string "Nova VX4SN", USB serial "00000000001B"), Nov 2026:

- USB: full speed. One vendor interface (class 0xFF, subclass 6, protocol
  0x50), bulk EP 0x81 IN and 0x01 OUT, 64-byte max packet.
- UDisk mode, **direct reply path**: after the 0xA2 CBW and the frame, the
  `AA 55` reply arrives on the next bulk IN with no CSW before or after it.
  No 0xA3 read is needed.
- Model ID `2A 61` = 0x612A (VX4S_N). The serial register returns
  `16 04 0C 00 FE 02 00 00`.
- Name register 0x14000000: **ack 4 (unknown command)**, and the 88 bytes of
  data are all zero. This model has no name.
- Cascade: sender index 1 answers with ack 4 and a zeroed model ID, which ends
  the chain. So ack 4 also means "no such controller", not only a timeout.
- Card-count register 0x02800000/0x02800010: **ack 4**, so it isn't supported.
  Probing is used instead and found 20 + 20 + 20 cards on outputs 1-3,
  which the user confirmed matches the physical wall.
- **Max 256 data bytes per request.** A card read of 257–500 bytes gets
  ack 4. A 512-byte read stalls the bulk endpoint: no reply, and the next
  CBW write in the same process also stalls. Reopening the device in a new
  process recovers, though the first process after a stall may still fail.
  NovaLCT never hits this because it splits every read and write into
  `MaxCommuPackageSize` parts (default 256; `PackageBase.GetPartInfo`), and
  novactl now does the same. NovaLCT can raise the limit when controller
  register 0x06 reads 0xA8, taking the new limit from the LE16 at 0x07
  (`ControllerProcessor.ReadMaxPackageSize`). The NovaCTL app does this for
  reads; writes, and the `novactl` command, always use 256.
- **VX1000 (2026-12-22, model 0x620C, 60 cards of model 0x4509 on 2 ports):**
  reading works: cards, layout, brightness, status and whole card
  configurations. Register 0x06 reads `A8 00 04`, and card reads of 1024 bytes
  return the same data as 256. A request takes 5-6 ms, against 1-2 ms on the
  VX4S-N. The app compared all 60 cards in 110 s.
  Sending a card configuration to the whole wall from the app works.
- **Commands confirmed on the wall (2026-12-01, 4 cards, model 0x4509, FPGA/MCU
  4.5.0.0; controller MCU/FPGA 1.1.0.0):** `versions`, `status` (29–33 °C,
  4.4–4.5 V), `test` patterns, `colortemp`, `screen black|freeze|normal`,
  `brightness`, `rcfg`/`verify`/`apply`/`save`. The front-panel brightness
  shows up in the cards' brightness register.
- Occasionally the first card read of a run gets no reply, so a port probed as
  empty; card probing now retries the first card once.
- **Speed:** the reply arrives within 1 ms and no CSW follows. novactl used
  to poll 50 ms for that CSW after every request (about 35 s per apply).
  It now stops polling after the first miss: a full verify takes 1.1 s.
- `rcfg` on port 1 card 0 (Dec 2026) read all five tables: 128 × 128 px
  cabinet, 8 × 1 modules of 16 × 128 px, MBI5252, Decode138, 1/16 scan,
  gamma 2.4, brightness 10. Not yet compared with NovaLCT's Receiving Card tab.
- macOS: with libusb auto-detach on, gousb's unconditional kernel-driver
  detach fails without root ("bad access"). Claiming without detaching is
  tried first.

### `.rcfgx` files (`RcfgxFileHelper`)

A `.rcfgx` is a zip holding `<name>.xml` (NovaLCT's serialized
`ScanBoardProperty`, with labels) and `<name>.bin` (the exact writes needed
to apply it). The bin starts with a 64-byte header (`RCCB`, CRC at 8–9), then
blocks with a 32-byte header: LE32 total length, LE16 device type (1 = card),
LE32 address, LE32 data length, LE16 delay in ms at offset 14 (NovaLCT's own
parser reads only its low byte and skips the rest), zero padding, then the
data. The 0x02xxxxxx blocks are folded into the 512-byte parameter table,
apart from 0x02000800.

`legend_mini.rcfgx` (the user's wall, "Legend mini 3.91", MBI5252, 16 × 128
modules) checked against `novactl rcfg` on port 1 card 0: the parameter
table, the run-line table and all three gamma tables are **byte-identical**.
The XML confirms 128 × 128 cabinet, 8 × 1 modules of 16 × 128, Scan_16,
gamma 24 (2.4), chip code 51 (MBI5252).

Block order in that file, which is the apply sequence:

1. `0x010000FA` = `5A` (`RcfgxKillModeAddr`, blacks the screen during config), delay 100
2. Parameter table (`0x02000400`, `0x02000000`), run-line and other `0x03…`
   tables, `0x04000000` (128 KiB, scanner alignment / run-line table),
   gamma `0x05000000` (2 KiB), OE `0x06…`, chip RAM A–D `0x0E/0F/10/1A…`,
   `0x11/13…`, chip registers `0x1B…`, group swap `0x1C…`, `0x26/28/50…`
3. `0x010000C1` = `03` (`RecaculateFreParameterAddr`)
4. `0x45000250` = `50` (`Scanner_CloseThermalCompensationSwitchAddr`)
5. `0x010000C1` = `00`, delay 3000
6. `0x01000012` = `00` (`RecaculateParameterAddr`), delay 2000

The delay is a wait **after** the write: NovaLCT passes it to
`SendRequestWritePack(pack, delay)`, and `SendDalay` waits 100 ms after
the `RcfgxKillMode` write.

`novactl rcfg verify legend_mini.rcfgx` (read-only, about 630 reads, 33 s)
on port 1 card 0: 22 of 30 tables are identical, including the 128 KiB
`0x04000000` table, gamma, OE and chip RAM. The parameter tables differ only
in byte 1 (brightness: file 10, card 25 after someone changed it).
`0x11000000`, `0x13000000`, `0x1B000000`, `0x26000000`, `0x28000000` and
`0x50000000` all read back the same filler (`FF FF FF 50 … BC 07 00 00`),
whatever the address, so they can't be verified by reading.
NovaLCT's sender is `ScanBoradParamAccessor.SendConfigArray`. It checks
the CRC, writes `RcfgxKillMode` = 0x5A and waits 100 ms, then writes every
block in file order (skipping `0x02000200` and the file's own kill-mode
block), sleeping each block's delay after its write. If the file has no
`0x45000250` block, it adds one with 0x50. For a whole screen or a whole
port it sends **once as a broadcast** (port 0xFF and/or card 0xFFFF), not
card by card.

NovaLCT doesn't verify a send: `SendConfigArray` has no read-back, and it
reports success once the writes are acknowledged. In `ledproc_capture.pcapng`
it only re-reads about 5 KB per card afterwards, to refresh its own pages, and
never reads the 128 KB table at `0x04000000`. The NovaCTL app reads back
everything but that table after a send, and that one too on "Full check".

First live apply (Dec 2026, port 1 card 0, `-keep-brightness`): all 632
writes got ack 0, and the read-back is unchanged (the card already held
this config). **The picture never went black**, so this firmware may
ignore `RcfgxKillMode`, or 0x5A may not mean black here.
Broadcast apply to all 4 cards on port 1 (user run, without
`-keep-brightness`): brightness visibly changed 25 → 10, so applied
writes **do take effect**. Again no blackout.
Open: the file has no write that undoes `RcfgxKillMode`. Presumably the
recompute writes at the end bring the picture back; to be confirmed on the
first live apply.

**Retrieving an `.rcfgx` from a card** (`novactl rcfg -o FILE.rcfgx`): reads
the blocks above in file order and adds the same control writes and delays.
The addresses that "read back filler" don't return stored data: the card
answers ack 0 with its read buffer, whose first page is the last page read
from the big `0x03`/`0x04` tables (`0x03005700` in NovaLCT's session in
`ledproc_capture.pcapng`, `0x0401FF00` after a novactl verify). This covers
`0x11000000`, `0x13000000`, `0x1B000000`-`3FF`, `0x26000000`, `0x28000000` and
`0x50000000`. NovaLCT stores that echo: in `legend_mini.rcfgx` all of these
except `0x28` equal `0x03005700`. novactl detects them by reading each block
after two different table pages, and leaves them out. So a retrieved file
doesn't set them; whether a card that never had them needs them is unknown.
The file has no XML (NovaLCT then rejects it). The block list is only known
for card model 0x4509 with MBI5252; others are refused.
Retrieving works on real cards behind a VX1000 (Dec 2026), and leaves out the
same six blocks there.

### Screen connection (card positions)

The controller holds, per output port, a table at `0x03000000 + 4096 * port`
(`EthernetPortScannerXAddr`, `EthernetPortOccupancy`): one entry per card in
cabling order, LE16 X then LE16 Y of the card's area within the port's region.
NovaLCT writes all 1024 entries (`MAX_PORT_LOADED_COUNT`), repeating the real
cards, so only the first n (n = cards found on the port) mean anything
(`ScreenCofigAccessor`, `SetEthernetPortScannerXY`). Cabinet sizes come from
each card's parameter table (bytes 23/25). `novactl layout` reads both. On
the wall (read 2026-12-01):

    port 1: (0,0) (128,0) (128,128) (0,128), 128 x 128 each  →   1 2
                                                                 4 3

NovaLCT's Screen Configuration send + Save in `ledproc_capture.pcapng`
(2026-12-01 21:46:58–21:47:14, one port, 2 × 2 cabinets of 128 px). All
writes go to the controller (device type 0) unless marked "card":

| time | address | data | NovaLCT name / meaning |
|---|---|---|---|
| 46:58.2 | `0x02000011` (dst FF) | `26 12 01 21 46 58` | `RtcoAddr`: the PC clock, yy mm dd hh mm ss as hex digits |
| 47:05.7 | `0x02000018`–`1B` (dst FF) | `00` each | master/slave, redundancy, physical data groups |
| | `0x0200004A` | `00` | `ComplexCfgScreenFlag` (not a complex screen) |
| | `0x020000F0` | `00` | `VirtualMapAddrNew` |
| | `0x02000028` / `2A` | `0`, `0` | `DviOffsetX/Y`: where the screen starts on the input |
| | `0x02000024` / `26` | `256`, `256` | `DviWidth/Height`: input area used |
| | `0x0200002C` | `256` | `RealDviWidth` |
| | `0x02000055` / `57` | `0`, `0` | port 1 `PortOffsetX/Y` in the input area |
| | `0x02000051` / `53` | `256`, `256` | port 1 `PortWidth/Height` |
| | `0x03100000` | `04 00` | `NumberOfCardOrBoardInPort` (port 1: 4 cards) |
| | `0x02000050` | `00` | port 1 `PortEnable` |
| 47:06.2 | `0x03000000` | 4096 B | port 1 card position table (above) |
| | card port 1 all, `0x0200009A` | `00` | `ScaleInfo` |
| | card 0, 3, 1, 2: `0x02000017` / `19` | `128`, `128` | each card's width / height |
| 47:06.3 | card all, `0x01000012` (res 8) | `AA` | recalculate parameters; then ~3 s pause |
| 47:09.7 | `0x020001EC` | `00 01 00 01` | `SenderVideoEnclosing` |
| | `0x020000AE` (dst FF) | `01` | `Sender_TopoEndCmd` |
| | `0x020000D4` | `00 00 60 00 60` | `Sender_EnableSyncAndTotalData` |
| 47:12.0 | `0x05066000` | 256 B "SSPE…" | `SenderModulationInfo` |
| 47:12.1 | `0x05000000` (dst FF port FF card FFFF) | `00 00 00 00` | erase NovaLCT's saved-screen header |
| | `0x02100000` (dst FF) | `55 00` | `Sender_ScreenConfigFlag` |
| 47:12.3 | `0x05000000`… | 8493 B "NSSD…" | NovaLCT's own copy of the screen (for "Read from HW") |
| 47:12.5 | save (see "Saving to flash") | | controller `0x01000001` res 6 (acked after 2.1 s), distributor, 3D |

Per-port controller registers are 9 bytes apart from `PortEnableAddr`
(`0x02000050`): enable (1), width (2), height (2), offset X (2), offset Y (2),
for ports 1–4 (`PortOccupancy` = 9). Ports 5–8 start at `0x020000B0`, 9–16 at
`0x02000130`. Card counts are 32 bytes apart from `0x03100000`, and from
`0x03100200` for ports 9–16; the 2-byte values between are for function cards.
All values are LE16. (From NovaLCT's code; the capture only has port 1.
Until 2026-12-22 novactl wrote port n's count to `0x03100000` + 2(n-1).)

Read from the VX1000 on 2026-12-22 (30 cards each on ports 1 and 2): the
addresses above hold for all 10 ports. Ports 3, 5, 7 and 9 have the same count
and area as port 1, and 4, 6, 8 and 10 the same as port 2; why isn't known
(perhaps backup ports). novactl writes only the ports in the layout. The old bug had
left 30 in `0x03100002`; it was set back to 0, not saved to flash.

`novactl layout set` sends the rows above that it needs (screen offset and
size, each port's area, card counts and positions, recalculate, video
enclosing, topology end), in that order, and skips the clock, redundancy
settings, cabinet sizes (already in the cards), "SSPE" and "NSSD". So after a
novactl layout change NovaLCT's "Read from HW" still shows its own last copy.
`layout save` sends only the controller save (`0x01000001`, reserved 6); the
VX4S-N acknowledged it after 2.1 s, so novactl waits up to 5 s.
The same writes work on the wall from the NovaCTL app (Dec 2026).

Not decoded: the "NSSD" blob format (`NewSoftSpaceBasicAccessor`) and the
"SSPE" block.

### Saving to flash

Captured from NovaLCT on the VX4S-N wall (`ledproc_capture.pcapng`, 2026-12-01;
`novactl decode -full` shows byte 11 as `res=` and byte 6 as `devtype=`).

**Brightness page "Save"**: this is the save that reached the cards:

    21:49:39.550  > write card dst=0 port=FF card=FFFF res=0 0x01000011 = 00   ack 0 at once
    21:49:39.614  > read  card dst=0 port=0  card=0    res=9 0x02000200 len=256
    21:49:40.114  < ack 1                    (busy: the reply takes ~0.5 s)
                    ... 5 more polls, ~0.6 s apart, all ack 1 ...
    21:49:45.236  < ack 0, data 09 45 04 05 00 01 ...   (done after ~5.7 s)

The poll is `PollingScannerRegisterAccessor.ReadRegisterState`, which reads
`REGISTERSTATE_ADDR` from the first card of the first linked port with
`Reserved2` = 9 and a 3 s timeout, until ack 0. `novactl rcfg save` sends the
same write and poll (every 100 ms, at most 60 times).

On the wall, novactl's all-cards save (NovaLCT's exact frame) was kept after
a power cycle of controller and cabinets (saved at brightness 1, came back at
1; confirmed again at 10), **even though the first poll answered ack 0 at once and never busy**. So
the busy phase is not a reliable sign of whether it saved; only a power cycle
is. A save addressed to one card (port 0, card 0) also never showed busy, and
the brightness was reported as not kept; possibly only that one cabinet saved,
so this is unconfirmed. novactl always sends NovaLCT's all-cards form.

**Screen Configuration "Save"** (`Form_LEDScreenConfig.SendSaveParams`) sent
these, all with `Reserved2` = 6 (`SpecialPackID.SAVE_PARAMS_ID`):

| device type | dst / port / card | write | what | ack after |
|---|---|---|---|---|
| 0 sender | FF / 0 / 0 | `0x01000001` = 00 | `SetSaveSendCardsParameters` (controller) | 2.1 s |
| 3 distributor | FF / FF / FFFF | `0x05000000` = 00 | `SetSaveDistributeParameters` | 1 ms |
| 4 | FF / FF / FFFF | `0x01000011` = 00 | `SetParameterSender3D` (3D settings) | 3 ms |

The receiving-card step (`SetParameterStore2SpiFlash`: card write `0x01000011`
= 00 with `Reserved2` = 6, between the distributor and 3D steps) is sent only
when `_solidify` is set, and wasn't sent in this capture. NovaLCT's code then
waits width × height × 70 / 1024 ms, rather than polling. `0x01000010`
(`ParameterReloadFromSpiFlash`) reloads the saved config. `FrmFlashHW` writes
`01` instead of `00`.

**NovaLCT's .rcfgx send in the same capture** matches `rcfg apply` block for
block (632 writes, same order and addresses). It begins with an extra
`0x0100009D` = A5 write to card 0, 9 s before the kill-mode write. Five parts
differ from `legend_mini.rcfgx`:
- the two parameter-table brightness bytes carry the wall's current 25, not
  the file's 10, as `-keep-brightness` does;
- `0x11000100`, `0x13000100` and `0x1B000100` (256 bytes each) carry a generated
  table (`84 07 00 00 94 07 00 00 …`) instead of the file's `FF`s.

All of these are areas that can't be read back. NovaLCT probably rebuilt the
data from the config it had loaded rather than sending the file's bytes.

## Open questions for hardware testing

1. VX1000: everything above.
2. Receiving-card firmware version register: `0x08000004` / `0x09000004`
   (NovaLCT) vs `0x00000002` (novasun).
3. ~~Whether the front-panel brightness overrides the cards~~: on the
   VX4S-N, changing it on the front panel changes the brightness novactl reads
   from the cards (0x02000001), so it is the same value.
4. Card config: compare `novactl rcfg` with NovaLCT's Receiving Card tab
   and a capture of NovaLCT's "Read from receiving card". (Read size is
   resolved: 256 per request, see "Observed on hardware".)

## First hardware session checklist

1. Connect the controller's USB-B control port straight to the Mac, not
   through a VM.
2. `novactl usbprobe > probe-vx4sn.txt`. It lists the USB devices, dumps the
   descriptors, tries UDisk framing then plain framing, and reports which
   reply path the device used. If the controller has a different USB ID, add
   `-vid XXXX -pid YYYY`.
3. `novactl -capture first.pcapng --trace list`
4. `novactl cards`, then `novactl cards -probe` (does the controller's own
   count agree with probing?).
5. `novactl versions`, `novactl status`.
6. Writes, watching the screen: `brightness 50%`, `brightness`, `test red`,
   `test off`, `colortemp 3200`, `colortemp 6500`, `screen black`,
   `screen normal`.
7. Repeat for the VX1000.
8. With NovaLCT on Windows, record the same actions and compare them with
   `novactl decode`.

Flags for awkward hardware: `-timeout 3s`, `-retries 3`, `-mode com`.

## Parity testing

- **Command bytes:** `go test ./...` checks frames against bytes taken from
  NovaLCT code, and checks each command's write sequence against NovaLCT's.
- **Recorded traffic:**
  1. On Windows, record NovaLCT doing one action with USBPcap or Wireshark
     (USBPcap interface), and save it as `.pcapng`.
  2. On the Mac, do the same action with
     `novactl -capture mine.pcapng <command>`. This records the raw USB
     transfers, including the UDisk wrappers, so it also shows which reply
     method the device uses.
  3. Compare: `diff <(novactl decode -requests novalct.pcapng) <(novactl decode -requests mine.pcapng)`.
     Serial numbers are left out of the default output, so only real
     differences show up.
  - `novactl decode -full` adds timestamps, bus.device and serials.
    `-usbdev B.D` picks one device when a recording has several (the summary
    line lists them).
  - NovaLCT polls in the background (monitoring, connection checks), so its
    recordings contain more traffic. Start the recording right before the
    action, or remove the polling lines before comparing.
- **Cross-checks:** set a value with one tool, read it back with the other.
- `--fake` runs every command against a simulated VX4S-N, and works with
  `-capture`.
