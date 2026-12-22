package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"novactl/internal/netx"
	"novactl/internal/nova"
	"novactl/internal/usbx"
	"novactl/internal/wall"
)

// hardware finds controllers on USB and the local network.
type hardware struct{}

const (
	usbPrefix = "usb:"
	netPrefix = "net:"
)

func (hardware) Find() ([]wall.Device, error) {
	type result struct {
		addrs []string
		err   error
	}
	network := make(chan result, 1)
	go func() {
		a, err := netx.Discover(netx.DiscoverTime)
		network <- result{a, err}
	}()
	var out []wall.Device
	attached, usbErr := usbx.ListAll(0, 0)
	for _, d := range attached {
		if d.Match {
			out = append(out, wall.Device{ID: fmt.Sprintf("%s%d.%d", usbPrefix, d.Bus, d.Address), Via: "USB"})
		}
	}
	n := <-network
	for _, a := range n.addrs {
		out = append(out, wall.Device{ID: netPrefix + a, Via: strings.TrimSuffix(a, ":"+strconv.Itoa(netx.DefaultPort))})
	}
	// Being offline is normal with a USB controller, so a failed network
	// search is not worth reporting.
	if len(out) == 0 && usbErr != nil {
		return nil, usbErr
	}
	return out, nil
}

func (hardware) Open(id string) (wall.Link, error) {
	if a, ok := strings.CutPrefix(id, netPrefix); ok {
		return netx.Dial(a, time.Second)
	}
	var bus, addr int
	if _, err := fmt.Sscanf(id, usbPrefix+"%d.%d", &bus, &addr); err != nil {
		return nil, fmt.Errorf("bad device %q", id)
	}
	d, err := usbx.Open(usbx.Options{Bus: bus, Address: addr})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// simulated is a made-up wall, for NOVACTL_FAKE.
type simulated struct{ w *nova.FakeWall }

type simLink struct{ *nova.FakeWall }

func (simLink) Close() error { return nil }

func (*simulated) Find() ([]wall.Device, error) {
	return []wall.Device{{ID: "fake", Via: "Simulated"}}, nil
}

func (s *simulated) Open(id string) (wall.Link, error) {
	if id != "fake" {
		return nil, errors.New("no such device")
	}
	if s.w == nil {
		s.w = nova.NewFakeWall()
		if os.Getenv("NOVACTL_FAKE") == "vx1000" {
			s.w.AsVX1000()
		}
	}
	return simLink{s.w}, nil
}
