// Package netx talks to NovaStar controllers over Ethernet, as NovaLCT's
// WanLanController and WanLanDeviceFinder do: bare TG frames over TCP 5200
// (no wrapper, no login), and discovery over UDP 3800.
package netx

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"novactl/internal/proto"
)

// DefaultPort is the controller's TCP control port.
const DefaultPort = 5200

// Address adds the default port to host if it has none.
func Address(host string) (string, error) {
	if h, p, err := net.SplitHostPort(host); err == nil {
		if n, err := strconv.Atoi(p); h == "" || err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("bad controller address %q", host)
		}
		return host, nil
	}
	if ip := net.ParseIP(host); host == "" || ip == nil && !validName(host) {
		return "", fmt.Errorf("bad controller address %q (want IP or IP:PORT)", host)
	}
	return net.JoinHostPort(host, strconv.Itoa(DefaultPort)), nil
}

func validName(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// Conn is a TCP connection to one controller. It implements nova.Transport.
type Conn struct {
	addr    string
	timeout time.Duration
	c       net.Conn // nil after a connection error, until the next Exchange
	buf     []byte   // received bytes not yet consumed
}

// Dial connects to host (IP or IP:PORT). timeout applies to connecting and
// to each exchange; zero means 1 s, like NovaLCT.
func Dial(host string, timeout time.Duration) (*Conn, error) {
	addr, err := Address(host)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = time.Second
	}
	c := &Conn{addr: addr, timeout: timeout}
	return c, c.connect()
}

// SetTimeout changes Dial's timeout, for a request that takes longer.
func (c *Conn) SetTimeout(t time.Duration) { c.timeout = t }

func (c *Conn) connect() error {
	nc, err := net.DialTimeout("tcp", c.addr, c.timeout)
	if err != nil {
		return fmt.Errorf("network: %w", err)
	}
	c.c, c.buf = nc, nil
	return nil
}

func (c *Conn) Close() error {
	if c.c == nil {
		return nil
	}
	err := c.c.Close()
	c.c = nil
	return err
}

// Exchange sends one request frame and returns its reply. A dropped
// connection is reopened by the next Exchange, never by resending here: the
// controller may already have acted on a write.
func (c *Conn) Exchange(req []byte, _ int) ([]byte, error) {
	want, _, err := proto.DecodeRequest(req)
	if err != nil {
		return nil, err
	}
	if c.c == nil {
		if err := c.connect(); err != nil {
			return nil, err
		}
	}
	if err := c.c.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return nil, c.fail(err)
	}
	if _, err := c.c.Write(req); err != nil {
		return nil, c.fail(err)
	}
	chunk := make([]byte, 4096)
	for {
		// TCP may split a reply or deliver one that arrived too late for an
		// earlier request, so take whole frames and match them to req.
		for {
			f := c.next()
			if f == nil {
				break
			}
			if f.Serial == want.Serial && f.Op == want.Op && f.Addr == want.Addr {
				return f.EncodeReply(), nil
			}
		}
		n, err := c.c.Read(chunk)
		c.buf = append(c.buf, chunk[:n]...)
		if err != nil && n == 0 {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return nil, fmt.Errorf("network: no reply from %s within %v", c.addr, c.timeout)
			}
			return nil, c.fail(err)
		}
	}
}

func (c *Conn) fail(err error) error {
	c.Close()
	return fmt.Errorf("network: connection to %s: %w", c.addr, err)
}

// next takes the first complete valid reply frame out of the buffer,
// dropping anything before it, or returns nil if more bytes are needed.
func (c *Conn) next() *proto.Frame {
	for len(c.buf) > 0 {
		f, n, err := proto.DecodeReply(c.buf)
		if err == nil {
			c.buf = c.buf[n:]
			return f
		}
		if errors.Is(err, proto.ErrShort) && c.buf[0] == 0xAA && (len(c.buf) < 2 || c.buf[1] == 0x55) {
			return nil
		}
		c.buf = c.buf[1:]
	}
	return nil
}
