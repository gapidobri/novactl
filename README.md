# NovaCTL

Control for NovaStar LED walls from a Mac, without NovaLCT. There are two
programs: the NovaCTL app and the `novactl` command line tool.

NovaCTL is not made by or affiliated with NovaStar.

## App

The app shows the wall's cabinets with their temperature and voltage, and
controls brightness (with an optional fade), freeze and blackout. Configuration
mode sets the cabinet layout and cabling, colour temperature, RGB and test
patterns, compares the receiving cards' configurations, and copies one cabinet's
configuration or an `.rcfgx` file to the others.

Changes are live only until you save them to flash. "Revert" undoes them, except
a card configuration: power-cycle the cabinets to get the saved one back. Quitting
never changes the wall.

It needs macOS 13 or later, on Apple silicon or Intel. Open the DMG and drag
NovaCTL to Applications. Connect the controller by USB or to the same network.

### What has been tested

| | |
|---|---|
| VX4S-N over USB, everyday controls | works on a real wall |
| Layout | works on a real wall (VX4S-N) |
| Sending a card configuration in the app | works on a real wall (VX1000) |
| Colour, test patterns in the app | simulated wall only |
| Network connection | simulated controller only |
| VX1000 over USB | reading and sending a card configuration work on a real wall |

A controller on the network has no password: anyone on that network can control
the wall.

## Command line

Needs Go and libusb (`brew install go libusb pkgconf`).

    go build ./cmd/novactl
    ./novactl list
    ./novactl -h

The protocol is described in [docs/PROTOCOL.md](docs/PROTOCOL.md).

## Building the app

Needs Node.js too. In `desktop/`:

    make fake      run against a simulated wall
    make build     app for this Mac only
    make release   signed DMG for any Mac

To release a version:

1. Set `productVersion` in `desktop/wails.json`.
2. Once per Mac, save the notarization login:
   `xcrun notarytool store-credentials novactl`
3. `make release NOTARY_PROFILE=novactl`

Without `NOTARY_PROFILE` the DMG is signed only, and other Macs refuse to open it.

## Licence

[MIT](LICENSE). The app also includes other projects' code; their licences are
in `NovaCTL.app/Contents/Resources/Licenses`.
