package main

import (
	"fmt"
	"os"

	"novactl/internal/nova"
	"novactl/internal/usbx"

	"github.com/google/gousb"
)

// usbProbe is meant for the first session with real hardware: it reports
// everything needed to fix the USB layer if something doesn't work.
func usbProbe(o opts) error {
	uo := o.usbOptions()
	vid, pid := uo.VID, uo.PID
	if vid == 0 {
		vid, pid = usbx.DefaultVID, usbx.DefaultPID
	}

	fmt.Printf("== USB devices (looking for %s:%s)\n", vid, pid)
	all, err := usbx.ListAll(gousb.ID(vid), gousb.ID(pid))
	if err != nil {
		fmt.Println("  warning:", err)
	}
	matches := 0
	for _, d := range all {
		mark := "  "
		if d.Match {
			mark, matches = "=>", matches+1
		}
		fmt.Printf("%s %v\n", mark, d)
	}
	if matches == 0 {
		fmt.Println(`
No matching device. Check:
  - the USB cable goes to the controller's USB-B control port and the controller is on
  - the device isn't attached to a virtual machine (UTM/VMware/Parallels USB passthrough)
  - if the controller shows up above with a different ID, rerun with -vid XXXX -pid YYYY`)
		return nil
	}

	for _, mode := range []usbx.Mode{usbx.UDiskMode, usbx.ComMode} {
		uo.Mode = mode
		fmt.Printf("\n== Trying %s framing\n", mode)
		d, err := usbx.Open(uo)
		if err != nil {
			fmt.Println("  open failed:", err)
			continue
		}
		if mode == usbx.UDiskMode {
			fmt.Print(indent(d.Describe()))
		}
		d.Trace = func(dir string, b []byte) {
			arrow := "  >"
			if dir == "in" {
				arrow = "  <"
			}
			fmt.Printf("%s % X\n", arrow, b)
		}
		c := nova.NewClient(d)
		c.Retries = o.retries
		ci, herr := c.Handshake(0)
		st := d.Stats()
		d.Close()
		if herr != nil {
			fmt.Printf("  handshake failed: %v\n", herr)
			continue
		}
		fmt.Printf("  OK: controller %s (0x%04X) serial %s%s\n", ci.Model(), ci.ModelID, ci.Serial, nameSuffix(ci.Name))
		fmt.Printf("  reply path: %s  (exchanges %d, direct %d, cbw-read %d, failures %d)\n",
			st.Preferred, st.Exchanges, st.Direct, st.CBWRead, st.Failures)
		if mode == usbx.ComMode {
			fmt.Println("  note: use -mode com for other commands")
		}
		fmt.Println("\nUSB works. Next: novactl list, novactl cards")
		return nil
	}
	fmt.Fprintln(os.Stderr, "\nNo framing worked. Please keep this output and a `-capture` file for analysis.")
	return fmt.Errorf("controller did not answer")
}

func indent(s string) string {
	out := ""
	for _, l := range splitLines(s) {
		out += "  " + l + "\n"
	}
	return out
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := range len(s) {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
