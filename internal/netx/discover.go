package netx

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	discoverPort  = 3800
	discoverQuery = "rqProMI:"
	discoverReply = "rpProMI:"
	subCardMark   = "H_SUB_CARD@^^@"
)

// DiscoverTime is how long NovaLCT waits for discovery replies.
const DiscoverTime = 2 * time.Second

// Discover broadcasts NovaLCT's search request on every IPv4 network this
// computer is on and returns the controllers that answer, as IP:PORT.
func Discover(wait time.Duration) ([]string, error) {
	dests, err := broadcastAddrs()
	if err != nil {
		return nil, err
	}
	// NovaLCT sends from port 3800 too; use another if NovaLCT has it open.
	pc, err := net.ListenPacket("udp4", ":"+strconv.Itoa(discoverPort))
	if err != nil {
		if pc, err = net.ListenPacket("udp4", ":0"); err != nil {
			return nil, fmt.Errorf("network: %w", err)
		}
	}
	defer pc.Close()
	return discover(pc, dests, wait)
}

func discover(pc net.PacketConn, dests []*net.UDPAddr, wait time.Duration) ([]string, error) {
	var sendErr error
	sent := 0
	for _, d := range dests {
		if _, err := pc.WriteTo([]byte(discoverQuery), d); err != nil {
			sendErr = err
			continue
		}
		sent++
	}
	if sent == 0 {
		if sendErr == nil {
			sendErr = errors.New("no IPv4 network to search")
		}
		return nil, fmt.Errorf("network: search: %w", sendErr)
	}
	if err := pc.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return nil, err
	}
	var found []string
	buf := make([]byte, 2048)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				slices.Sort(found)
				return found, nil
			}
			return found, fmt.Errorf("network: search: %w", err)
		}
		if ua, ok := from.(*net.UDPAddr); ok {
			for _, a := range parseDiscoverReply(ua.IP.String(), string(buf[:n])) {
				if !slices.Contains(found, a) {
					found = append(found, a)
				}
			}
		}
	}
}

// parseDiscoverReply returns the control addresses in a reply from ip: port
// 5200, or for a chassis (H_SUB_CARD) one 4-digit port per sub-card.
func parseDiscoverReply(ip, s string) []string {
	rest, ok := strings.CutPrefix(s, discoverReply)
	if !ok {
		return nil // includes our own broadcast
	}
	if !strings.Contains(rest, "H_SUB_CARD") {
		return []string{net.JoinHostPort(ip, strconv.Itoa(DefaultPort))}
	}
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(rest, subCardMark, "_"), "_") {
		if n, err := strconv.Atoi(p); err == nil && len(p) == 4 && n > 0 {
			out = append(out, net.JoinHostPort(ip, p))
		}
	}
	return out
}

// broadcastAddrs lists each network's own broadcast address: macOS sends
// 255.255.255.255 out of the default interface only, which is usually Wi-Fi
// and not the port the controller is on.
func broadcastAddrs() ([]*net.UDPAddr, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []*net.UDPAddr
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if b := broadcastOf(n); b != nil {
					out = append(out, &net.UDPAddr{IP: b, Port: discoverPort})
				}
			}
		}
	}
	return out, nil
}

func broadcastOf(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	if ip == nil || len(n.Mask) != net.IPv4len {
		return nil
	}
	if ones, _ := n.Mask.Size(); ones > 30 {
		return nil
	}
	b := make(net.IP, net.IPv4len)
	for i := range b {
		b[i] = ip[i] | ^n.Mask[i]
	}
	return b
}
