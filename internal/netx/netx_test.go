package netx

import (
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"novactl/internal/nova"
	"novactl/internal/proto"
)

// serve runs handle for each request frame on every connection.
func serve(t *testing.T, handle func(conn net.Conn, req []byte, f *proto.Frame)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for {
					req := make([]byte, proto.HeaderLen)
					if _, err := io.ReadFull(conn, req); err != nil {
						return
					}
					n := 2
					if req[10] == proto.OpWrite {
						n += int(req[16]) | int(req[17])<<8
					}
					rest := make([]byte, n)
					if _, err := io.ReadFull(conn, rest); err != nil {
						return
					}
					req = append(req, rest...)
					f, _, err := proto.DecodeRequest(req)
					if err != nil {
						return
					}
					handle(conn, req, f)
				}
			}()
		}
	}()
	return l.Addr().String()
}

func dial(t *testing.T, addr string, timeout time.Duration) *Conn {
	t.Helper()
	c, err := Dial(addr, timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestCommandsOverTCP(t *testing.T) {
	fc := nova.NewFakeVX4SN()
	addr := serve(t, func(conn net.Conn, req []byte, _ *proto.Frame) {
		out, err := fc.Exchange(req, 0)
		if err != nil {
			return // like a missing device: no reply
		}
		// garbage first, then the reply in two segments
		conn.Write(append([]byte{0x00, 0xAA, 0x01}, out[:7]...))
		time.Sleep(2 * time.Millisecond)
		conn.Write(out[7:])
	})
	c := nova.NewClient(dial(t, addr, 200*time.Millisecond))
	cs, err := c.Controllers()
	if err != nil || len(cs) != 1 || cs[0].Name != "Stage" {
		t.Fatalf("%+v, %v", cs, err)
	}
	card := nova.Card(0, 0, 1)
	if err := c.SetBrightness(card, 77); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Brightness(card); err != nil || b != 77 {
		t.Errorf("brightness %d, %v", b, err)
	}
	if _, err := c.ReadCardConfig(card); err != nil {
		t.Errorf("multi-part read: %v", err)
	}
}

func req(serial byte) []byte {
	return (&proto.Frame{Serial: serial, Src: proto.AddrComputer, Addr: 2, Length: 2}).EncodeRequest()
}

func reply(serial, v byte) []byte {
	return (&proto.Frame{Serial: serial, Dst: proto.AddrComputer, Addr: 2, Data: []byte{v, v}}).EncodeReply()
}

func TestLateReplyIsNotMistaken(t *testing.T) {
	addr := serve(t, func(conn net.Conn, _ []byte, f *proto.Frame) {
		if f.Serial == 2 { // the answer to 1 arrives only now
			conn.Write(append(reply(1, 1), reply(2, 2)...))
		}
	})
	c := dial(t, addr, 100*time.Millisecond)
	if _, err := c.Exchange(req(1), 0); err == nil {
		t.Fatal("no timeout")
	}
	b, err := c.Exchange(req(2), 0)
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := proto.FindReply(b); f == nil || f.Serial != 2 || f.Data[0] != 2 {
		t.Errorf("got %v", f)
	}
}

func TestReconnectsWithoutResending(t *testing.T) {
	seen := make(chan byte, 10)
	addr := serve(t, func(conn net.Conn, _ []byte, f *proto.Frame) {
		seen <- f.Serial
		if f.Serial == 1 {
			conn.Close()
			return
		}
		conn.Write(reply(f.Serial, 9))
	})
	c := dial(t, addr, time.Second)
	if _, err := c.Exchange(req(1), 0); err == nil {
		t.Fatal("dropped connection not reported")
	}
	if _, err := c.Exchange(req(2), 0); err != nil {
		t.Fatalf("did not reconnect: %v", err)
	}
	if a, b := <-seen, <-seen; a != 1 || b != 2 || len(seen) != 0 {
		t.Errorf("server saw %d, %d and %d more", a, b, len(seen))
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.0.10": "192.168.0.10:5200", "192.168.0.10:5201": "192.168.0.10:5201", "vx1000.local": "vx1000.local:5200",
		"": "", ":5200": "", "10.0.0.1:x": "", "10.0.0.1:0": "", "http://10.0.0.1": "",
	} {
		got, err := Address(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Address(%q) = %q, %v", in, got, err)
		}
	}
}

func TestDiscover(t *testing.T) {
	dev, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	go func() {
		b := make([]byte, 100)
		n, from, err := dev.ReadFrom(b)
		if err != nil || string(b[:n]) != "rqProMI:" {
			return
		}
		for _, s := range []string{"rqProMI:", "rpProMI:VX", "rpProMI:VX"} {
			dev.WriteTo([]byte(s), from)
		}
	}()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	got, err := discover(pc, []*net.UDPAddr{dev.LocalAddr().(*net.UDPAddr)}, 200*time.Millisecond)
	if err != nil || !slices.Equal(got, []string{"127.0.0.1:5200"}) {
		t.Errorf("%v, %v", got, err)
	}
	sub := parseDiscoverReply("10.0.0.5", "rpProMI:H_SUB_CARD@^^@5201H_SUB_CARD@^^@5202")
	if !slices.Equal(sub, []string{"10.0.0.5:5201", "10.0.0.5:5202"}) {
		t.Errorf("sub-cards %v", sub)
	}
}

func TestBroadcastOf(t *testing.T) {
	for in, want := range map[string]string{"192.168.1.20/24": "192.168.1.255", "10.1.2.3/20": "10.1.15.255", "10.0.0.1/32": "<nil>"} {
		ip, n, _ := net.ParseCIDR(in)
		n.IP = ip
		if got := broadcastOf(n).String(); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
