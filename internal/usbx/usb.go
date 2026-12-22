// Package usbx talks to NovaStar controllers over USB the way NovaLCT's
// MarsServerProvider does (Nova.IO.Communication.UsbController): libusb bulk
// transfers to VID 0x0483 / PID 0x5720.
//
// NovaLCT ships with UsbCommMode=UDiskMode, where every frame is wrapped in a
// USB mass-storage style Command Block Wrapper ("USBC", vendor opcodes 0xA2
// write / 0xA3 read) and the device answers with a 13-byte status ("USBS").
// ComMode sends raw frames on the bulk endpoints.
package usbx

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/gousb"
)

const (
	DefaultVID gousb.ID = 0x0483
	DefaultPID gousb.ID = 0x5720

	cbwLen = 31
	cswLen = 13
)

type Mode int

const (
	UDiskMode Mode = iota // NovaLCT default (MarsServerProvider.exe.config)
	ComMode
)

func (m Mode) String() string { return [...]string{"udisk", "com"}[m] }

// Options select and configure the device.
type Options struct {
	VID, PID gousb.ID // zero = NovaLCT defaults
	Index    int      // which matching device, 0-based
	// Bus and Address, if Bus is non-zero, pick one device as listed by ListAll.
	Bus, Address int
	Mode         Mode
	Timeout      time.Duration // per transfer; zero = 1s like NovaLCT
}

func (o *Options) defaults() {
	if o.VID == 0 {
		o.VID = DefaultVID
	}
	if o.PID == 0 {
		o.PID = DefaultPID
	}
	if o.Timeout == 0 {
		o.Timeout = time.Second
	}
}

// Device is an open USB connection to the first controller in a chain.
type Device struct {
	ctx     *gousb.Context
	dev     *gousb.Device
	done    func()
	in      *gousb.InEndpoint
	out     *gousb.OutEndpoint
	ifNum   int
	timeout time.Duration
	ex      *exchanger
	// Trace, if set, receives every raw USB transfer (for captures/debugging).
	Trace func(dir string, b []byte)
}

// DeviceInfo describes one attached USB device.
type DeviceInfo struct {
	Bus, Address int
	VID, PID     gousb.ID
	Class        gousb.Class
	Match        bool
}

func (d DeviceInfo) String() string {
	return fmt.Sprintf("bus %03d addr %03d  %s:%s  class %s", d.Bus, d.Address, d.VID, d.PID, d.Class)
}

// ListAll lists every attached USB device, marking those matching vid:pid.
func ListAll(vid, pid gousb.ID) ([]DeviceInfo, error) {
	if vid == 0 {
		vid, pid = DefaultVID, DefaultPID
	}
	ctx := gousb.NewContext()
	defer ctx.Close()
	var out []DeviceInfo
	_, err := ctx.OpenDevices(func(d *gousb.DeviceDesc) bool {
		out = append(out, DeviceInfo{Bus: d.Bus, Address: d.Address, VID: d.Vendor, PID: d.Product,
			Class: d.Class, Match: d.Vendor == vid && d.Product == pid})
		return false
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bus != out[j].Bus {
			return out[i].Bus < out[j].Bus
		}
		return out[i].Address < out[j].Address
	})
	return out, err
}

// Open opens a controller.
func Open(o Options) (*Device, error) {
	o.defaults()
	ctx := gousb.NewContext()
	devs, err := ctx.OpenDevices(func(d *gousb.DeviceDesc) bool {
		return d.Vendor == o.VID && d.Product == o.PID && (o.Bus == 0 || d.Bus == o.Bus && d.Address == o.Address)
	})
	if len(devs) == 0 {
		ctx.Close()
		if err != nil {
			return nil, fmt.Errorf("usb: open %s:%s: %w (try running `novactl usbprobe`)", o.VID, o.PID, err)
		}
		return nil, fmt.Errorf("usb: no device %s:%s attached (run `novactl usbprobe` to list USB devices)", o.VID, o.PID)
	}
	if o.Index >= len(devs) {
		for _, d := range devs {
			d.Close()
		}
		ctx.Close()
		return nil, fmt.Errorf("usb: controller %d not found (%d attached)", o.Index, len(devs))
	}
	for i, d := range devs {
		if i != o.Index {
			d.Close()
		}
	}
	d := &Device{ctx: ctx, dev: devs[o.Index], timeout: o.Timeout}
	d.ex = newExchanger(d, o.Mode)
	if err := d.claim(); err != nil {
		d.Close()
		return nil, err
	}
	d.drain()
	return d, nil
}

// claim picks the vendor interface NovaLCT looks for (class 0xFF, subclass 6,
// protocol 0x50) and its bulk endpoints, falling back to interface 0 / EP1.
//
// Kernel-driver detach is tried only as a fallback: on macOS libusb's detach
// needs root even when no driver is attached (gousb detaches every interface
// unconditionally when auto-detach is on), and the vendor interface normally
// has no driver, so claiming directly works without sudo.
func (d *Device) claim() error {
	// gousb formats libusb errors with %v, so they can't be matched with
	// errors.Is; retry with detach on any failure.
	err := d.claimWith(false)
	if err == nil {
		return nil
	}
	if err2 := d.claimWith(true); err2 == nil {
		return nil
	} else if strings.Contains(err2.Error(), "detach kernel driver") {
		return fmt.Errorf("%w (a macOS driver holds the interface; detaching it needs sudo)", err)
	}
	return err
}

func (d *Device) claimWith(detach bool) error {
	_ = d.dev.SetAutoDetach(detach)
	cfg, err := d.dev.Config(1)
	if err != nil {
		return fmt.Errorf("usb: set configuration 1: %w%s", err, hint(err))
	}
	ifNum, alt := 0, 0
	for _, it := range cfg.Desc.Interfaces {
		for _, a := range it.AltSettings {
			if a.Class == gousb.ClassVendorSpec && a.SubClass == 6 && a.Protocol == 0x50 {
				ifNum, alt = a.Number, a.Alternate
			}
		}
	}
	d.ifNum = ifNum
	intf, err := cfg.Interface(ifNum, alt)
	if err != nil {
		cfg.Close()
		return fmt.Errorf("usb: claim interface %d: %w%s", ifNum, err, hint(err))
	}
	d.done = func() { intf.Close(); cfg.Close() }
	inAddr, outAddr := 1, 1
	for _, ep := range intf.Setting.Endpoints {
		if ep.TransferType != gousb.TransferTypeBulk {
			continue
		}
		if ep.Direction == gousb.EndpointDirectionIn {
			inAddr = ep.Number
		} else {
			outAddr = ep.Number
		}
	}
	if d.in, err = intf.InEndpoint(inAddr); err != nil {
		return fmt.Errorf("usb: in endpoint %d: %w", inAddr, err)
	}
	if d.out, err = intf.OutEndpoint(outAddr); err != nil {
		return fmt.Errorf("usb: out endpoint %d: %w", outAddr, err)
	}
	return nil
}

// hint explains common macOS libusb failures.
func hint(err error) string {
	switch {
	case errors.Is(err, gousb.ErrorAccess):
		return " (access denied: another program, e.g. a VM with USB passthrough, may hold the device)"
	case errors.Is(err, gousb.ErrorBusy):
		return " (busy: a macOS driver or another program has claimed the interface; disconnect it from any VM)"
	case errors.Is(err, gousb.ErrorNotFound):
		return " (device vanished: check the cable)"
	}
	return ""
}

// BusAddr returns the USB bus number and device address.
func (d *Device) BusAddr() (bus, addr int) { return d.dev.Desc.Bus, d.dev.Desc.Address }

// Endpoints returns the bulk IN and OUT endpoint addresses (with direction bit).
func (d *Device) Endpoints() (in, out byte) {
	return byte(d.in.Desc.Address), byte(d.out.Desc.Address)
}

// Stats reports which UDisk reply path the device uses, for diagnostics.
func (d *Device) Stats() Stats { return d.ex.stats }

// Describe returns a human-readable dump of the device descriptors.
func (d *Device) Describe() string {
	var b strings.Builder
	desc := d.dev.Desc
	fmt.Fprintf(&b, "device %s:%s  USB %s  class %s  speed %s\n", desc.Vendor, desc.Product, desc.Spec, desc.Class, desc.Speed)
	if m, err := d.dev.Manufacturer(); err == nil {
		fmt.Fprintf(&b, "  manufacturer %q\n", m)
	}
	if p, err := d.dev.Product(); err == nil {
		fmt.Fprintf(&b, "  product      %q\n", p)
	}
	if s, err := d.dev.SerialNumber(); err == nil {
		fmt.Fprintf(&b, "  serial       %q\n", s)
	}
	for _, cfg := range desc.Configs {
		fmt.Fprintf(&b, "  config %d\n", cfg.Number)
		for _, it := range cfg.Interfaces {
			for _, a := range it.AltSettings {
				mark := ""
				if a.Number == d.ifNum {
					mark = "  <- used"
				}
				fmt.Fprintf(&b, "    interface %d alt %d  class %s subclass 0x%02X protocol 0x%02X%s\n",
					a.Number, a.Alternate, a.Class, uint8(a.SubClass), uint8(a.Protocol), mark)
				for _, ep := range a.Endpoints {
					fmt.Fprintf(&b, "      endpoint 0x%02X %s %s maxpacket %d\n", uint8(ep.Address), ep.Direction, ep.TransferType, ep.MaxPacketSize)
				}
			}
		}
	}
	return b.String()
}

func (d *Device) Close() error {
	if d.done != nil {
		d.done()
	}
	if d.dev != nil {
		d.dev.Close()
	}
	return d.ctx.Close()
}

// SetTimeout changes Options.Timeout, for a request that takes longer.
func (d *Device) SetTimeout(t time.Duration) { d.timeout = t }

// SetMode switches framing (used by diagnostics to try both).
func (d *Device) SetMode(m Mode) { d.ex = newExchanger(d, m) }

// Exchange sends one TG request frame and returns the reply bytes.
func (d *Device) Exchange(req []byte, replyLen int) ([]byte, error) {
	return d.ex.Exchange(req, replyLen)
}

func (d *Device) write(b []byte) error {
	if d.Trace != nil {
		d.Trace("out", b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.timeout)
	defer cancel()
	_, err := d.out.WriteContext(ctx, b)
	return err
}

func (d *Device) readTimeout(n int, timeout time.Duration) ([]byte, error) {
	mps := d.in.Desc.MaxPacketSize
	if mps <= 0 {
		mps = 64
	}
	size := max((n+mps-1)/mps*mps, mps)
	buf := make([]byte, size)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	got, err := d.in.ReadContext(ctx, buf)
	if d.Trace != nil && got > 0 {
		d.Trace("in", buf[:got])
	}
	return buf[:got], err
}

func (d *Device) read(n int) ([]byte, error) { return d.readTimeout(n, d.timeout) }

func (d *Device) poll(n int) ([]byte, error) { return d.readTimeout(n, 50*time.Millisecond) }

// drain discards stale data, like UsbController.Open's read loop.
func (d *Device) drain() {
	for range 10 {
		if _, err := d.readTimeout(512, 100*time.Millisecond); err != nil {
			return
		}
	}
}
