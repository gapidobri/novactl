// Command novactl controls NovaStar LED controllers (VX4S-N, VX1000) over USB
// or the network from macOS, reimplementing a subset of NovaLCT.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"novactl/internal/capture"
	"novactl/internal/netx"
	"novactl/internal/nova"
	"novactl/internal/proto"
	"novactl/internal/usbx"

	"github.com/google/gousb"
)

const usage = `novactl - NovaStar controller tool

Usage: novactl [global flags] <command> [args]

Commands:
  list                     detect controllers on USB and show model/serial/name
                           (with -host: the controller at that address)
  discover                 search the local network for controllers; use an
                           address it prints as -host ADDRESS with any command
  cards [-probe]           count receiving cards on each output port
  versions                 controller and receiving card firmware versions
  status                   receiving card temperature / humidity / voltage
  brightness [N|N%]        read, or set global brightness (0-255 or percent)
  test [PATTERN]           read, or set test pattern: off red green blue white
                           hlines vlines diagonal gray aging
  colortemp [KELVIN]       read, or set colour temperature from NovaLCT's table
  screen normal|black|freeze   NovaLCT Screen Control: live video, blackout, freeze
  layout [-o FILE]         screen connection: which cabinet (PORT.CARD, card =
                           cabling order) is where, as a grid (read-only)
  layout set [-n] [-yes] FILE
                           send a layout grid to the controller (live only)
  layout save [-n] [-yes]  save the controller's settings to its flash
  rcfg [-card N] [-o FILE] read a receiving card's configuration (module, chip,
                           scan, cabinet size...) from card N (0-based) on -port
                           (default port 1); -o saves the raw tables as JSON,
                           or, if FILE ends in .rcfgx, the whole configuration
                           in a form rcfg apply can send to other cards
  rcfg FILE                show a configuration saved with rcfg -o
  rcfg verify [-card N] FILE.rcfgx
                           read-only: compare a card with a NovaLCT .rcfgx
  rcfg save [-card N] [-n] [-yes]
                           save what every card is running now to its flash
                           (as NovaLCT's Save), polling card N for completion.
                           Without -yes it only shows card N's configuration
  rcfg verify -all FILE.rcfgx   same, for every card (on -port, or all ports)
  rcfg apply [-card N | -all] [-n] [-yes] [-keep-brightness] FILE.rcfgx
                           send a NovaLCT .rcfgx to one card, exactly as stored
                           (not saved to flash). -n: dry run, no USB. Without
                           -yes it only prints the plan. Verifies afterwards.
  usbprobe                 first-connection diagnostics: list USB devices, dump
                           descriptors, try both USB framings, report what works
  decode [-full] [-requests] [-usbdev B.D] FILE
                           print NovaStar frames from a USBPcap/Wireshark capture
                           (NovaLCT on Windows) or a novactl -capture file

Comparing with NovaLCT:
  novactl -capture mine.pcapng brightness 128
  diff <(novactl decode -requests novalct.pcapng) <(novactl decode -requests mine.pcapng)

Changes made by brightness/test/colortemp/screen are live only (not saved to cards).

Global flags:
`

type opts struct {
	device, sender, port, retries int
	mode, table, capture, host    string
	vid, pid                      hexID
	timeout                       time.Duration
	fake, trace, probe            bool
}

// hexID parses a USB vendor/product ID such as 0483 or 0x0483.
type hexID uint16

func (h *hexID) String() string { return fmt.Sprintf("%04x", uint16(*h)) }
func (h *hexID) Set(s string) error {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 16)
	*h = hexID(v)
	return err
}

func (o opts) usbOptions() usbx.Options {
	mode := usbx.UDiskMode
	if o.mode == "com" {
		mode = usbx.ComMode
	}
	return usbx.Options{VID: gousb.ID(o.vid), PID: gousb.ID(o.pid), Index: o.device, Mode: mode, Timeout: o.timeout}
}

func main() {
	var o opts
	fs := flag.NewFlagSet("novactl", flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage); fs.PrintDefaults() }
	fs.StringVar(&o.host, "host", "", "connect over the network to this controller, IP or IP:PORT (default port 5200), instead of USB")
	fs.IntVar(&o.device, "device", 0, "which USB controller to use if several are attached")
	fs.IntVar(&o.sender, "sender", 0, "controller index in the cascade (0 = the directly connected one)")
	fs.IntVar(&o.port, "port", 0, "limit writes to this output port (1-based); 0 = all cards")
	fs.StringVar(&o.mode, "mode", "udisk", "USB framing: udisk (NovaLCT default) or com")
	fs.StringVar(&o.table, "table", defaultTable(), "path to NovaLCT CommonData/ColorTRGBMapping.bin")
	fs.BoolVar(&o.fake, "fake", false, "use a simulated VX4S-N instead of USB")
	fs.BoolVar(&o.trace, "trace", false, "print every request and reply frame")
	fs.StringVar(&o.capture, "capture", "", "record this session's traffic to a pcapng file")
	fs.Var(&o.vid, "vid", "USB vendor ID in hex (default 0483)")
	fs.Var(&o.pid, "pid", "USB product ID in hex (default 5720)")
	fs.DurationVar(&o.timeout, "timeout", time.Second, "USB transfer or network reply timeout")
	fs.IntVar(&o.retries, "retries", 1, "extra attempts for reads that time out")
	_ = fs.Parse(os.Args[1:])
	if fs.NArg() == 0 {
		fs.Usage()
		os.Exit(2)
	}
	if err := run(o, fs.Arg(0), fs.Args()[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "novactl:", err)
		os.Exit(1)
	}
}

func defaultTable() string {
	if p := os.Getenv("NOVACTL_CT_TABLE"); p != "" {
		return p
	}
	return "NovaLCT/Bin/CommonData/ColorTRGBMapping.bin"
}

// tracer prints decoded frames for parity comparison with NovaLCT captures.
type tracer struct{ t nova.Transport }

func (tr tracer) Exchange(req []byte, n int) ([]byte, error) {
	if f, _, err := proto.DecodeRequest(req); err == nil {
		fmt.Fprintf(os.Stderr, "> % X\n  %v\n", req, f)
	}
	resp, err := tr.t.Exchange(req, n)
	if err != nil {
		fmt.Fprintf(os.Stderr, "< error: %v\n", err)
		return resp, err
	}
	if f, ferr := proto.FindReply(resp); ferr == nil {
		fmt.Fprintf(os.Stderr, "< % X\n  %v\n", f.EncodeReply(), f)
	} else {
		fmt.Fprintf(os.Stderr, "< % X (unparsed)\n", resp)
	}
	return resp, nil
}

// frameRecorder records frame-level exchanges into a capture (used with
// --fake and --host, where there is no USB layer).
type frameRecorder struct {
	t nova.Transport
	w *capture.Writer
}

func (fr frameRecorder) Exchange(req []byte, n int) ([]byte, error) {
	_ = fr.w.WriteTransfer(capture.Transfer{Time: time.Now(), Bus: 1, Device: 1, Endpoint: 0x01, Data: req})
	resp, err := fr.t.Exchange(req, n)
	if err == nil {
		_ = fr.w.WriteTransfer(capture.Transfer{Time: time.Now(), Bus: 1, Device: 1, Endpoint: 0x81, In: true, Data: resp})
	}
	return resp, err
}

func connect(o opts) (*nova.Client, func(), error) {
	if o.fake && o.host != "" {
		return nil, nil, errors.New("use either -fake or -host, not both")
	}
	var t nova.Transport
	var cw *capture.Writer
	closers := []func(){}
	closer := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}
	if o.capture != "" {
		f, err := os.Create(o.capture)
		if err != nil {
			return nil, nil, err
		}
		closers = append(closers, func() { f.Close() })
		if cw, err = capture.NewWriter(f); err != nil {
			closer()
			return nil, nil, err
		}
	}
	if o.fake {
		t = nova.NewFakeVX4SN()
		if cw != nil {
			t = frameRecorder{t, cw}
		}
	} else if o.host != "" {
		nc, err := netx.Dial(o.host, o.timeout)
		if err != nil {
			closer()
			return nil, nil, err
		}
		closers = append(closers, func() { nc.Close() })
		t = nc
		if cw != nil {
			t = frameRecorder{t, cw}
		}
	} else {
		d, err := usbx.Open(o.usbOptions())
		if err != nil {
			closer()
			return nil, nil, err
		}
		closers = append(closers, func() { d.Close() })
		if cw != nil { // raw USB transfers, including UDisk CBW/CSW wrappers
			bus, addr := d.BusAddr()
			epIn, epOut := d.Endpoints()
			d.Trace = func(dir string, b []byte) {
				tr := capture.Transfer{Time: time.Now(), Bus: uint16(bus), Device: uint16(addr), Endpoint: epOut, Data: b}
				if dir == "in" {
					tr.Endpoint, tr.In = epIn, true
				}
				if len(b) > 0 {
					_ = cw.WriteTransfer(tr)
				}
			}
		}
		t = d
	}
	if o.trace {
		t = tracer{t}
	}
	c := nova.NewClient(t)
	c.Retries = o.retries
	return c, closer, nil
}

// decodeCmd prints the NovaStar frames found in a USB capture.
func decodeCmd(args []string) error {
	fs := flag.NewFlagSet("decode", flag.ExitOnError)
	full := fs.Bool("full", false, "include timestamps, device address and serial numbers")
	dev := fs.String("usbdev", "", "only show this bus.device (see the summary line)")
	reqOnly := fs.Bool("requests", false, "only show requests (PC→controller)")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: novactl decode [-full] [-requests] [-usbdev BUS.DEV] FILE.pcap[ng]")
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer f.Close()
	pkts, err := capture.ReadAll(f)
	if err != nil {
		return err
	}
	events, warnings := capture.Decode(pkts)
	fmt.Fprintf(os.Stderr, "# %s: %d packets, %s\n", fs.Arg(0), len(pkts), capture.Summary(events))
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "# warning:", w)
	}
	for _, e := range events {
		if (*dev != "" && e.Device != *dev) || (*reqOnly && !e.Request) {
			continue
		}
		if *full {
			fmt.Printf("%s %s serial=%-3d res=%d devtype=%d %s\n", e.Time.Format("15:04:05.000000"), e.Device, e.Frame.Serial, e.Frame.Reserved, e.Frame.DeviceType, e.Canonical())
		} else {
			fmt.Println(e.Canonical())
		}
	}
	return nil
}

func run(o opts, cmd string, args []string) error {
	switch cmd {
	case "decode":
		return decodeCmd(args)
	case "discover":
		return discoverCmd(args)
	case "usbprobe":
		if o.host != "" {
			return errors.New("usbprobe is for USB; to test a network connection use novactl -host ADDRESS list")
		}
		return usbProbe(o)
	case "layout":
		return layoutCmd(o, args)
	case "rcfg":
		if len(args) > 0 && (args[0] == "apply" || args[0] == "verify") {
			return rcfgxCmd(o, args[0], args[1:])
		}
		if len(args) > 0 && args[0] == "save" {
			return saveCmd(o, args[1:])
		}
	}
	sub := flag.NewFlagSet(cmd, flag.ExitOnError)
	sub.BoolVar(&o.probe, "probe", false, "count cards by probing each card instead of asking the controller")
	var rcfgCard int
	var rcfgOut string
	if cmd == "rcfg" {
		sub.IntVar(&rcfgCard, "card", 0, "receiving card index on the port (0-based)")
		sub.StringVar(&rcfgOut, "o", "", "save the configuration to this file (.rcfgx: complete, for rcfg apply; otherwise JSON)")
	}
	_ = sub.Parse(args)
	args = sub.Args()
	if cmd == "rcfg" && len(args) > 0 {
		return showCardConfig(args[0])
	}

	c, closeFn, err := connect(o)
	if err != nil {
		return err
	}
	defer closeFn()
	s := byte(o.sender)

	writeTarget := nova.AllCards
	if o.port > 0 {
		writeTarget = nova.Target{Sender: s, DeviceType: proto.DevCard, Port: byte(o.port - 1), Card: proto.BroadcastCard}
	}

	switch cmd {
	case "list":
		cs, err := c.Controllers()
		if err != nil {
			return fmt.Errorf("no controller answered: %w", err)
		}
		for _, ci := range cs {
			fmt.Printf("controller %d: %s (model 0x%04X) serial %s%s\n", ci.Index, ci.Model(), ci.ModelID, ci.Serial, nameSuffix(ci.Name))
		}

	case "cards":
		ports, err := cardsOnPorts(c, s, o.probe)
		if err != nil {
			return err
		}
		total := 0
		for _, p := range ports {
			fmt.Printf("port %d: %d receiving cards\n", p.Port, p.Count)
			total += p.Count
		}
		fmt.Printf("total: %d\n", total)

	case "versions":
		v, err := c.SenderVersions(s)
		if err != nil {
			return err
		}
		fmt.Printf("controller %d: MCU %s", s, v.MCU)
		if v.FPGA != "" {
			fmt.Printf("  FPGA %s", v.FPGA)
		}
		if v.Remark != "" {
			fmt.Printf("  (%s)", v.Remark)
		}
		fmt.Println()
		return forEachCard(c, s, o.probe, func(p, i int, t nova.Target) {
			id, _ := c.CardModelID(t)
			cv, err := c.CardVersions(t)
			if err != nil {
				fmt.Printf("  port %d card %d: %v\n", p, i+1, err)
				return
			}
			fmt.Printf("  port %d card %d: model 0x%04X  FPGA %s  MCU %s\n", p, i+1, id, cv.FPGA, cv.MCU)
		})

	case "status":
		return forEachCard(c, s, o.probe, func(p, i int, t nova.Target) {
			st, err := c.CardStatus(t)
			if err != nil {
				fmt.Printf("port %d card %d: %v\n", p, i+1, err)
				return
			}
			fmt.Printf("port %d card %d: temp %s  humidity %s  voltage %s\n", p, i+1,
				st.Temperature.Format("°C"), st.Humidity.Format("%"), st.Voltage.Format("V"))
		})

	case "brightness":
		if len(args) == 0 {
			v, err := c.Brightness(firstCard(o, s))
			if err != nil {
				return err
			}
			fmt.Printf("brightness %d (%.1f%%)\n", v, float64(v)*100/255)
			return nil
		}
		v, err := parseBrightness(args[0])
		if err != nil {
			return err
		}
		if err := c.SetBrightness(writeTarget, v); err != nil {
			return err
		}
		fmt.Printf("brightness set to %d (%.1f%%)\n", v, float64(v)*100/255)

	case "test":
		if len(args) == 0 {
			m, err := c.TestMode(firstCard(o, s))
			if err != nil {
				return err
			}
			fmt.Println("test pattern:", m)
			return nil
		}
		m, ok := nova.TestModeNames[strings.ToLower(args[0])]
		if !ok {
			return fmt.Errorf("unknown pattern %q", args[0])
		}
		if err := c.SetTestMode(writeTarget, m); err != nil {
			return err
		}
		fmt.Println("test pattern set to", m)

	case "colortemp":
		tbl, err := nova.LoadColorTempTable(o.table)
		if err != nil {
			return fmt.Errorf("%w (set -table or NOVACTL_CT_TABLE)", err)
		}
		if len(args) == 0 {
			rgb, err := c.ChannelBrightness(firstCard(o, s))
			if err != nil {
				return err
			}
			if k, ok := tbl.Reverse(rgb); ok {
				fmt.Printf("colour temperature %dK (R %d G %d B %d)\n", k, rgb.R, rgb.G, rgb.B)
			} else {
				fmt.Printf("custom (R %d G %d B %d)\n", rgb.R, rgb.G, rgb.B)
			}
			return nil
		}
		k, err := strconv.Atoi(strings.TrimSuffix(strings.ToUpper(args[0]), "K"))
		if err != nil {
			return fmt.Errorf("bad kelvin value %q", args[0])
		}
		rgb, err := tbl.Lookup(k)
		if err != nil {
			return err
		}
		if err := c.SetChannelBrightness(writeTarget, rgb); err != nil {
			return err
		}
		fmt.Printf("colour temperature set to %dK (R %d G %d B %d)\n", k, rgb.R, rgb.G, rgb.B)

	case "rcfg":
		if rcfgCard < 0 || rcfgCard > 0xFFFE {
			return fmt.Errorf("bad -card %d", rcfgCard)
		}
		t := firstCard(o, s)
		t.Card = uint16(rcfgCard)
		if isRcfgx(rcfgOut) {
			return retrieveCmd(c, t, rcfgOut)
		}
		cc, err := c.ReadCardConfig(t)
		if err != nil {
			return fmt.Errorf("port %d card %d: %w", int(t.Port)+1, t.Card, err)
		}
		printCardConfig(cc)
		if rcfgOut != "" {
			js, err := json.Marshal(cc)
			if err != nil {
				return err
			}
			if err := os.WriteFile(rcfgOut, append(js, '\n'), 0o644); err != nil {
				return err
			}
			fmt.Printf("saved to %s\n", rcfgOut)
		}

	case "screen":
		modes := map[string]nova.ScreenMode{"normal": nova.ScreenNormal, "black": nova.ScreenBlack, "freeze": nova.ScreenFreeze}
		if len(args) == 0 {
			return errors.New("usage: screen normal|black|freeze")
		}
		m, ok := modes[strings.ToLower(args[0])]
		if !ok {
			return fmt.Errorf("unknown screen mode %q", args[0])
		}
		if err := c.SetScreenMode(writeTarget, m); err != nil {
			return err
		}
		fmt.Println("screen set to", strings.ToLower(args[0]))

	default:
		return fmt.Errorf("unknown command %q (run without arguments for help)", cmd)
	}
	return nil
}

func firstCard(o opts, s byte) nova.Target {
	p := 0
	if o.port > 0 {
		p = o.port - 1
	}
	return nova.Card(s, byte(p), 0)
}

func parseBrightness(s string) (byte, error) {
	if p, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || f < 0 || f > 100 {
			return 0, fmt.Errorf("bad percentage %q", s)
		}
		return byte(f*255/100 + 0.5), nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 255 {
		return 0, fmt.Errorf("brightness must be 0-255 or 0-100%%, got %q", s)
	}
	return byte(n), nil
}

// portsFor returns how many outputs to probe for a model.
func portsFor(model string) int {
	switch model {
	case "VX4S", "VX4S_N":
		return 4
	case "VX1000":
		return 10
	}
	return 16
}

func cardsOnPorts(c *nova.Client, s byte, probe bool) ([]nova.PortCards, error) {
	if !probe {
		// NovaLCT polls every 3 s, 3 times; poll faster for the same total wait.
		ports, err := c.CardCounts(s, time.Second, 9)
		if err == nil {
			return ports, nil
		}
		fmt.Fprintf(os.Stderr, "controller count failed (%v); probing cards instead\n", err)
	}
	ci, err := c.Handshake(s)
	if err != nil {
		return nil, err
	}
	return c.ProbeCards(s, portsFor(ci.Model()), 128), nil
}

func layoutCmd(o opts, args []string) error {
	sub := ""
	if len(args) > 0 && (args[0] == "set" || args[0] == "save") {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("layout "+sub, flag.ExitOnError)
	out := fs.String("o", "", "write the layout to this file (edit it and use layout set)")
	dry := fs.Bool("n", false, "dry run: show the requests without USB")
	yes := fs.Bool("yes", false, "really write to the controller")
	_ = fs.Parse(args)
	s := byte(o.sender)

	if sub == "save" {
		if *dry {
			f := nova.SaveControllerFrame()
			f.Src = proto.AddrComputer
			fmt.Printf("controller save request (not sent):\n  % X\n  %v\n", f.EncodeRequest(), f)
			return nil
		}
		if !*yes {
			fmt.Println("This saves the controller's current settings (including the layout) to its flash,")
			fmt.Println("like NovaLCT's Screen Configuration Save. Re-run with -yes, or -n to see the request.")
			return nil
		}
		o.timeout = max(o.timeout, 5*time.Second) // NovaLCT's took 2.1 s to be acknowledged
		c, closeFn, err := connect(o)
		if err != nil {
			return err
		}
		defer closeFn()
		start := time.Now()
		if err := c.SaveController(); err != nil {
			return fmt.Errorf("controller save: %w", err)
		}
		fmt.Printf("Controller saved (acknowledged after %s). Power-cycle the controller to check.\n", time.Since(start).Round(100*time.Millisecond))
		return nil
	}
	if sub == "set" && fs.NArg() != 1 || sub == "" && fs.NArg() != 0 {
		return errors.New("usage: novactl layout [-o FILE] | layout set [-n] [-yes] FILE | layout save [-n] [-yes]")
	}

	var want *nova.ScreenLayout
	var grid [][]nova.Slot
	var offX, offY int
	if sub == "set" {
		text, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		if grid, offX, offY, err = nova.ParseLayoutGrid(string(text)); err != nil {
			return fmt.Errorf("%s: %w", fs.Arg(0), err)
		}
		if *dry { // dry run: assume 128 px cabinets unless the wall says otherwise
			if want, err = nova.BuildLayout(grid, 128, 128, offX, offY); err != nil {
				return err
			}
			fmt.Printf("Dry run, assuming 128 x 128 px cabinets (a live run uses the cards' size):\n%s", want.FormatGrid())
			printLayoutWrites(want.Writes(s))
			return nil
		}
	}

	c, closeFn, err := connect(o)
	if err != nil {
		return err
	}
	defer closeFn()
	ports, err := cardsOnPorts(c, s, o.probe)
	if err != nil {
		return err
	}
	if len(ports) == 0 {
		return errors.New("no receiving cards found")
	}
	counts := map[int]int{}
	cabW, cabH := 0, 0
	for _, pc := range ports {
		counts[pc.Port] = pc.Count
		for i := range pc.Count {
			b, err := c.Read(nova.Card(s, byte(pc.Port-1), uint16(i)), 0x02000017, 4)
			if err != nil {
				return fmt.Errorf("port %d card %d size: %w", pc.Port, i+1, err)
			}
			w, h := int(b[0])|int(b[1])<<8, int(b[2])|int(b[3])<<8
			if cabW == 0 {
				cabW, cabH = w, h
			} else if w != cabW || h != cabH {
				return fmt.Errorf("port %d card %d is %d x %d px, others %d x %d: mixed cabinets are not supported", pc.Port, i+1, w, h, cabW, cabH)
			}
		}
	}
	cur, curErr := c.ReadScreenLayout(s, counts, cabW, cabH)
	if sub == "" {
		if curErr != nil {
			return fmt.Errorf("current layout: %w", curErr)
		}
		fmt.Print(cur.FormatGrid())
		for _, p := range cur.Ports {
			fmt.Printf("# port %d: %d cards, area %d x %d at (%d, %d)\n", p.Port, len(p.Cards), p.W, p.H, p.X, p.Y)
		}
		if *out != "" {
			if err := os.WriteFile(*out, []byte(cur.FormatGrid()), 0o644); err != nil {
				return err
			}
			fmt.Printf("wrote %s\n", *out)
		}
		return nil
	}

	if want, err = nova.BuildLayout(grid, cabW, cabH, offX, offY); err != nil {
		return err
	}
	for _, p := range want.Ports {
		if counts[p.Port] != len(p.Cards) {
			return fmt.Errorf("layout has %d cabinets on port %d, the wall has %d", len(p.Cards), p.Port, counts[p.Port])
		}
	}
	for p, n := range counts {
		if !slices.ContainsFunc(want.Ports, func(r nova.PortRegion) bool { return r.Port == p }) {
			return fmt.Errorf("port %d has %d cards but isn't in the layout", p, n)
		}
	}
	if curErr == nil {
		fmt.Printf("Current:\n%s\n", cur.FormatGrid())
	} else {
		fmt.Printf("Current layout could not be read as a grid (%v)\n\n", curErr)
	}
	fmt.Printf("New:\n%s", want.FormatGrid())
	ws := want.Writes(s)
	printLayoutWrites(ws)
	if !*yes {
		fmt.Println("\nRe-run with -yes to send (live only; layout save -yes keeps it), or -n for a dry run.")
		return nil
	}
	fmt.Println("\nSending...")
	if err := c.ApplyLayout(ws, nil, nil); err != nil {
		return fmt.Errorf("layout stopped: %w", err)
	}
	back, err := c.ReadScreenLayout(s, counts, cabW, cabH)
	if err != nil {
		return fmt.Errorf("sent, but reading back failed: %w", err)
	}
	if back.FormatGrid() != want.FormatGrid() {
		return fmt.Errorf("sent, but the controller reads back differently:\n%s", back.FormatGrid())
	}
	fmt.Println("Sent and read back OK. Not saved: check the wall, then novactl layout save -yes")
	fmt.Println("(until saved, a controller power cycle should bring back the saved layout).")
	return nil
}

func printLayoutWrites(ws []nova.LayoutWrite) {
	fmt.Println("\nRequests:")
	for _, w := range ws {
		d := fmt.Sprintf("% X", w.Data)
		if len(w.Data) > 8 {
			d = fmt.Sprintf("%d bytes", len(w.Data))
		}
		extra := ""
		if w.Reserved != 0 {
			extra += fmt.Sprintf(" (reserved %d)", w.Reserved)
		}
		if w.After > 0 {
			extra += fmt.Sprintf(", then wait %v", w.After)
		}
		fmt.Printf("  0x%08X  %-14s %s%s\n", w.Addr, d, w.What, extra)
	}
}

func forEachCard(c *nova.Client, s byte, probe bool, fn func(port, idx int, t nova.Target)) error {
	ports, err := cardsOnPorts(c, s, probe)
	if err != nil {
		return err
	}
	if len(ports) == 0 {
		return errors.New("no receiving cards found")
	}
	for _, p := range ports {
		for i := range p.Count {
			fn(p.Port, i, nova.Card(s, byte(p.Port-1), uint16(i)))
		}
	}
	return nil
}

// nameSuffix formats the optional controller name (VX4S-N answers the name
// register with ack 4, i.e. it has no name).
func nameSuffix(n string) string {
	if n == "" {
		return ""
	}
	return fmt.Sprintf(" name %q", n)
}

func printCardConfig(cc *nova.CardConfig) {
	fmt.Println(cc.Source + ":")
	if p, err := cc.Params(); err != nil {
		fmt.Printf("  %v\n", err)
	} else {
		fmt.Print(p.Summary())
	}
	var tables []string
	for _, b := range cc.Blocks {
		tables = append(tables, fmt.Sprintf("%s (%d B)", b.Name, len(b.Data)))
	}
	fmt.Printf("  %-18s %s\n", "tables read:", strings.Join(tables, ", "))
}

func showCardConfig(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if isRcfgx(path) {
		r, err := nova.ParseRcfgx(data)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		printRcfgx(r)
		return nil
	}
	var cc nova.CardConfig
	if err := json.Unmarshal(data, &cc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	printCardConfig(&cc)
	return nil
}

func discoverCmd(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: novactl discover")
	}
	found, err := netx.Discover(netx.DiscoverTime)
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return errors.New("no controller answered. It must be on the same subnet as this computer, and macOS must allow your terminal under Privacy & Security > Local Network. If you know its IP address, try novactl -host IP list")
	}
	for _, a := range found {
		fmt.Println(a)
	}
	return nil
}

func isRcfgx(path string) bool { return strings.EqualFold(filepath.Ext(path), ".rcfgx") }

// retrieveCmd saves card t's configuration as a new .rcfgx. It never
// overwrites: an existing one may be NovaLCT's original, which holds more.
func retrieveCmd(c *nova.Client, t nova.Target, path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists, choose another name", path)
	}
	where := fmt.Sprintf("port %d card %d", int(t.Port)+1, t.Card)
	fmt.Printf("Reading %s (read-only)...\n", where)
	r, omitted, err := c.RetrieveRcfgx(t)
	if err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	r.Info.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	data, err := r.Encode(r.Info.Name)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	printRcfgx(r)
	if len(omitted) > 0 {
		fmt.Print("Left out, because the card doesn't return them:")
		for _, a := range omitted {
			fmt.Printf(" 0x%08X", a)
		}
		fmt.Println()
	}
	if b, ok := r.Brightness(); ok {
		fmt.Printf("The file carries the card's current brightness (%d).\n", b)
	}
	fmt.Printf("saved to %s (for novactl; NovaLCT can't open it)\n", path)
	return nil
}

// dryRun acknowledges every request without touching USB.
type dryRun struct{}

func (dryRun) Exchange(req []byte, _ int) ([]byte, error) {
	f, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	r := &proto.Frame{Serial: f.Serial, Src: f.Dst, Dst: proto.AddrComputer, DeviceType: f.DeviceType,
		Port: f.Port, Card: f.Card, Op: f.Op, Addr: f.Addr, Length: f.Length}
	return r.EncodeReply(), nil
}

func rcfgxCmd(o opts, action string, args []string) error {
	fs := flag.NewFlagSet("rcfg "+action, flag.ExitOnError)
	card := fs.Int("card", 0, "receiving card index on -port (0-based)")
	all := fs.Bool("all", false, "every card on -port, or on the whole controller without -port (broadcast, like NovaLCT)")
	dry := fs.Bool("n", false, "dry run: show the writes without USB")
	yes := fs.Bool("yes", false, "really write to the card")
	keepBright := fs.Bool("keep-brightness", false, "keep the card's current brightness instead of the file's")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: novactl [-port P] rcfg %s [-card N] FILE.rcfgx", action)
	}
	if *card < 0 || *card > 0xFFFE {
		return fmt.Errorf("bad -card %d", *card)
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	r, err := nova.ParseRcfgx(data)
	if err != nil {
		return fmt.Errorf("%s: %w", fs.Arg(0), err)
	}
	t := firstCard(o, byte(o.sender))
	t.Card = uint16(*card)
	where := fmt.Sprintf("sender %d port %d card %d", t.Sender, int(t.Port)+1, t.Card)
	probe := t // a single card to check before writing and to take brightness from
	probe.Card = 0
	if *all {
		t.Card = proto.BroadcastCard
		where = fmt.Sprintf("every card on sender %d port %d", t.Sender, int(t.Port)+1)
		if o.port == 0 {
			t.Port = proto.BroadcastPort
			where = fmt.Sprintf("every card on sender %d", t.Sender)
		}
	} else {
		probe = t
	}
	printRcfgx(r)

	if action == "verify" {
		c, closeFn, err := connect(o)
		if err != nil {
			return err
		}
		defer closeFn()
		fmt.Printf("\nComparing with %s (read-only):\n", where)
		if *all {
			return verifyCards(c, o, r)
		}
		return verifyAndPrint(c, t, r)
	}

	if *dry {
		var tr nova.Transport = dryRun{}
		if o.trace {
			tr = tracer{tr}
		}
		c := nova.NewClient(tr)
		err := c.ApplyRcfgx(t, r, func(time.Duration) {}, func(int, nova.RcfgxBlock) {})
		if err != nil {
			return err
		}
		fmt.Printf("\nDry run OK: these writes would go to %s. Nothing was sent.\n", where)
		return nil
	}
	if !*yes {
		fmt.Printf("\nThis would write the above to %s (black while configuring, not saved to flash).\n", where)
		fmt.Println("Re-run with -yes to send, or -n for a dry run.")
		return nil
	}

	c, closeFn, err := connect(o)
	if err != nil {
		return err
	}
	defer closeFn()
	if _, err := c.CardModelID(probe); err != nil {
		return fmt.Errorf("%s did not answer, nothing sent: %w", where, err)
	}
	if fileB, ok := r.Brightness(); ok {
		cur, err := c.Brightness(probe)
		if err != nil {
			return fmt.Errorf("read brightness, nothing sent: %w", err)
		}
		switch {
		case *keepBright:
			r = r.WithBrightness(cur)
			fmt.Printf("Keeping the card's brightness %d (file has %d).\n", cur, fileB)
		case cur != fileB:
			fmt.Printf("Note: brightness will change from %d to the file's %d (use -keep-brightness to keep it).\n", cur, fileB)
		}
	}
	fmt.Printf("\nSending to %s...\n", where)
	start := time.Now()
	err = c.ApplyRcfgx(t, r, nil, func(i int, b nova.RcfgxBlock) {
		fmt.Printf("  [%2d/%d] 0x%08X %7d B %s\n", i+1, len(r.Blocks), b.Addr, len(b.Data), b.Name())
	})
	if err != nil {
		return fmt.Errorf("apply stopped: %w (the card may be half-configured; re-run apply)", err)
	}
	fmt.Printf("Sent in %s. Reading back:\n", time.Since(start).Round(100*time.Millisecond))
	if *all {
		return verifyCards(c, o, r)
	}
	return verifyAndPrint(c, t, r)
}

func printRcfgx(r *nova.Rcfgx) {
	in := r.Info
	fmt.Printf("%s: %d x %d px cabinet, %d x %d modules of %d x %d px, %s, chip code %d, gamma %.1f\n",
		in.Name, in.Width, in.Height, in.ModuleCols, in.ModuleRows, in.Module.ModulePixelCols,
		in.Module.ModulePixelRows, in.Module.ScanType, in.Module.Chip, float64(in.GammaValue)/10)
	writes := 0
	fmt.Println("  #  address       bytes  writes  then wait  what")
	for i, b := range r.Blocks {
		w := (len(b.Data) + nova.DefaultMaxPacket - 1) / nova.DefaultMaxPacket
		writes += w
		wait := ""
		if b.Delay > 0 {
			wait = b.Delay.String()
		}
		fmt.Printf("  %2d 0x%08X %7d %7d  %9s  %s\n", i+1, b.Addr, len(b.Data), w, wait, b.Name())
	}
	fmt.Printf("  %d blocks, %d bytes, %d write requests\n", len(r.Blocks), r.TotalBytes(), writes)
}

func verifyAndPrint(c *nova.Client, t nova.Target, r *nova.Rcfgx) error {
	checks, err := c.VerifyRcfgx(t, r)
	same, diff, unreadable := 0, 0, 0
	for i, ch := range checks {
		b := ch.Block
		switch {
		case ch.Skipped:
			continue
		case ch.Err != nil:
			unreadable++
			fmt.Printf("  %2d 0x%08X  not readable (%v)\n", i+1, b.Addr, ch.Err)
		case ch.NoReadback:
			unreadable++
			fmt.Printf("  %2d 0x%08X  can't be read back (card returns filler)\n", i+1, b.Addr)
		case ch.Diffs > 0:
			diff++
			fmt.Printf("  %2d 0x%08X  DIFFERENT: %d of %d bytes, first at +%d  %s\n", i+1, b.Addr, ch.Diffs, len(b.Data), ch.FirstOff, b.Name())
			if b.Addr>>24 == 0x02 && ch.Diffs <= 8 {
				for k := range b.Data {
					if ch.Got[k] != b.Data[k] {
						what := ""
						if k == 1 {
							what = " (brightness)"
						}
						fmt.Printf("       byte %d%s: card %d, file %d\n", k, what, ch.Got[k], b.Data[k])
					}
				}
			}
		default:
			same++
			fmt.Printf("  %2d 0x%08X  same  %s\n", i+1, b.Addr, b.Name())
		}
	}
	if err != nil {
		return err
	}
	fmt.Printf("%d tables match, %d differ, %d can't be checked by reading (control writes not checked)\n", same, diff, unreadable)
	return nil
}

// verifyCards compares every card (on -port, or all ports) with r and
// prints one line per card.
func verifyCards(c *nova.Client, o opts, r *nova.Rcfgx) error {
	bad := 0
	err := forEachCard(c, byte(o.sender), o.probe, func(port, idx int, t nova.Target) {
		if o.port > 0 && port != o.port {
			return
		}
		checks, err := c.VerifyRcfgx(t, r)
		if err != nil {
			bad++
			fmt.Printf("  port %d card %2d: %v\n", port, idx, err)
			return
		}
		same, diffs := 0, []string{}
		for _, ch := range checks {
			switch {
			case ch.Skipped, ch.NoReadback, ch.Err != nil:
			case ch.Diffs == 0:
				same++
			case ch.Block.Addr>>24 == 0x02 && ch.Diffs == 1 && ch.FirstOff == 1:
				diffs = append(diffs, fmt.Sprintf("brightness %d (file %d)", ch.Got[1], ch.Block.Data[1]))
			default:
				diffs = append(diffs, fmt.Sprintf("0x%08X: %d bytes", ch.Block.Addr, ch.Diffs))
			}
		}
		status := "matches"
		if diffs = slices.Compact(diffs); len(diffs) > 0 {
			status = "differs: " + strings.Join(diffs, ", ")
			if len(diffs) > 1 || !strings.HasPrefix(diffs[0], "brightness") {
				bad++
			}
		}
		fmt.Printf("  port %d card %2d: %d tables %s\n", port, idx, same, status)
	})
	if err != nil {
		return err
	}
	if bad > 0 {
		return fmt.Errorf("%d card(s) differ from the file beyond brightness", bad)
	}
	return nil
}

func saveCmd(o opts, args []string) error {
	fs := flag.NewFlagSet("rcfg save", flag.ExitOnError)
	card := fs.Int("card", 0, "card on -port to poll for completion (0-based); the save goes to every card")
	dry := fs.Bool("n", false, "dry run: show the requests without USB")
	yes := fs.Bool("yes", false, "really save to flash")
	_ = fs.Parse(args)
	if fs.NArg() != 0 || *card < 0 || *card > 0xFFFE {
		return errors.New("usage: novactl [-port P] rcfg save [-card N] [-n] [-yes]")
	}
	// The cards ignore a save addressed to one card (tried on the VX4S-N
	// wall: never busy, not kept). NovaLCT sends it to every card on sender 0
	// (port FF, card FFFF), so novactl does the same; -port narrows it to one
	// port, which NovaLCT was not seen doing.
	s := byte(o.sender)
	t := nova.Target{Sender: s, DeviceType: proto.DevCard, Port: proto.BroadcastPort, Card: proto.BroadcastCard}
	where := fmt.Sprintf("every card on sender %d", s)
	if o.port > 0 {
		t.Port = byte(o.port - 1)
		where = fmt.Sprintf("every card on sender %d port %d (per-port save is untested; leave out -port to match NovaLCT)", s, o.port)
	}
	probe := firstCard(o, s) // the card polled for completion, as NovaLCT does
	probe.Card = uint16(*card)
	const pollEvery, maxPolls = 100 * time.Millisecond, 60

	if *dry {
		f := nova.SaveFrame(t)
		f.Src = proto.AddrComputer
		fmt.Printf("save request to %s (not sent):\n  % X\n  %v\n", where, f.EncodeRequest(), f)
		fmt.Printf("then poll sender %d port %d card %d: 256-byte read of 0x02000200 (reserved 9)\n", probe.Sender, int(probe.Port)+1, probe.Card)
		fmt.Printf("every %v until it is acknowledged with 0 (ack 1 = still writing flash), at most %d times\n", pollEvery, maxPolls)
		return nil
	}

	c, closeFn, err := connect(o)
	if err != nil {
		return err
	}
	defer closeFn()
	params, err := c.Read(probe, 0x02000000, 512)
	if err != nil {
		return fmt.Errorf("sender %d port %d card %d did not answer, nothing saved: %w", probe.Sender, int(probe.Port)+1, probe.Card, err)
	}
	p, err := nova.ParseCardParams(params)
	if err != nil {
		return err
	}
	fmt.Printf("Card %d on port %d is running:\n%s", probe.Card, int(probe.Port)+1, p.Summary())
	if !*yes {
		fmt.Printf("\nThis would save what %s is running now to flash, so it stays after a power cycle.\n", where)
		fmt.Println("Re-run with -yes to save, or -n to see the requests.")
		return nil
	}
	fmt.Printf("\nSaving %s to flash...\n", where)
	start := time.Now()
	if err := c.SaveCardConfig(t); err != nil {
		return fmt.Errorf("save request: %w", err)
	}
	busy, err := c.WaitSaved(probe, pollEvery, maxPolls, nil)
	took := time.Since(start).Round(100 * time.Millisecond)
	switch {
	case errors.Is(err, nova.ErrSaveTimeout):
		return fmt.Errorf("card still busy after %s; check it with novactl rcfg before powering off", took)
	case err != nil:
		return fmt.Errorf("%w (after %s; the save request was sent)", err, took)
	case busy == 0:
		// Seen on the VX4S-N wall: no busy reply, yet the save was kept
		// after a power cycle. NovaLCT's save once showed ~5 s busy.
		fmt.Printf("Saved (acknowledged in %s; the card did not report busy, which on this wall\n", took)
		fmt.Println("still meant it saved. Power-cycle to be sure.)")
	default:
		fmt.Printf("Saved in %s (card busy for %d polls).\n", took, busy)
	}
	return nil
}
