package editor

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
)

var errAddress = errors.New("enter an IPv4 address like 192.0.2.10 or 192.0.2.10:2222")

// Numeric, direct targets avoid workstation SSH aliases and DNS changes.
func parseAddress(raw string) (string, uint16, error) {
	host, port := raw, "22"
	if strings.Contains(raw, ":") {
		var err error
		host, port, err = net.SplitHostPort(raw)
		if err != nil {
			return "", 0, errAddress
		}
	}
	ip, err := netip.ParseAddr(host)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || !ip.Is4() || !coreapi.Address(host) || e != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return "", 0, errAddress
	}
	return host, uint16(n), nil
}

func (t form) machine(ctx context.Context) (string, coreapi.Machine, error) {
	name, err := t.askDefault(ctx, "Machine name", "beacon")
	if err != nil {
		return "", coreapi.Machine{}, err
	}
	if !coreapi.Name(name) {
		return "", coreapi.Machine{}, errors.New("choose a short DNS label for the machine")
	}
	address, err := t.ask(ctx, "Debian IPv4 address with optional SSH port (leave blank to skip provisioning)")
	if err != nil {
		return "", coreapi.Machine{}, err
	}
	if address == "" {
		return name, coreapi.Machine{}, nil
	}
	host, port, err := parseAddress(address)
	if err != nil {
		return "", coreapi.Machine{}, err
	}
	user, err := t.askDefault(ctx, "Account with the machine public key, debian with passwordless sudo or root", "debian")
	if err != nil {
		return "", coreapi.Machine{}, err
	}
	if user != "debian" && user != "root" {
		return "", coreapi.Machine{}, errors.New("use the debian or root account")
	}
	p := &coreapi.Provisioning{Address: host}
	if user != "debian" || port != 22 {
		p.User, p.Port = user, port
	}
	return name, coreapi.Machine{Provisioning: p}, nil
}
