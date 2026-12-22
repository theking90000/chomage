package networking

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/networking/plan"
)

// RelayTraffic covers one observation pass. A reply proves that the
// source's relay forwards traffic. Silence only describes that pair.
type RelayTraffic struct {
	paths  map[string]bool // observed relay to whether any peer replied through it
	missed []string
}

// Probe every indirect peer, even after a reply or timeout. An execution
// error leaves the observation incomplete and must stop the entire pass.
func (r *RelayTraffic) Probe(m networkplan.Topology, local, via string, ping func(string) (bool, error)) error {
	if local == "" || m[local].Address != local || m[local].Endpoint != "" || !m[via].Relay || m[via].Endpoint == "" {
		return errors.New("cannot verify the outbound peer and its authorized relay")
	}
	found, replied := false, false
	for _, ip := range slices.Sorted(maps.Keys(m)) {
		if ip == local || m[ip].Endpoint != "" {
			continue
		}
		found = true
		ok, err := ping(ip)
		if err != nil {
			return err
		}
		if ok {
			replied = true
		} else {
			r.missed = append(r.missed, ip+" (source "+local+")")
		}
	}
	if !found {
		return errors.New("no indirect WireGuard destinations to probe")
	}
	if r.paths == nil {
		r.paths = make(map[string]bool)
	}
	r.paths[via] = r.paths[via] || replied
	return nil
}

func (r RelayTraffic) Forwarding(via string) bool { return r.paths[via] }

// Trial keeps a common working path even when individual peers are silent.
// Independent watchers use common windows when no path is working.
func (r RelayTraffic) Trial(relays []string, now time.Time, reachable func(string) (bool, error)) (next, status string, err error) {
	var missing string
	if len(r.missed) > 0 {
		missing = ", no reply from " + strings.Join(r.missed, ", ")
	}
	var working []string
	for _, via := range relays {
		if r.Forwarding(via) {
			working = append(working, via)
		}
	}
	if len(working) > 0 {
		via := strings.Join(working, ", ")
		if len(r.paths) == 1 && missing == "" {
			return "", "verified bidirectional traffic through " + via, nil
		}
		status = "partial connectivity through " + via + missing
		if len(r.paths) == 1 {
			return "", status, nil
		}
		// Different observed next hops partition the managed peers even
		// when each group gets replies. Reunite them in topology order
		// using only relays that carried traffic on this pass.
		for _, ip := range working {
			up, err := reachable(ip)
			if err != nil {
				return "", "", err
			}
			if up {
				return ip, status + ", trying " + ip + " for all managed peers pending traffic checks", nil
			}
		}
		return "", status, nil
	}
	if missing == "" {
		return "", "", errors.New("missing WireGuard traffic observations")
	}
	status = "indirect connectivity unavailable" + missing
	for i := range relays {
		ip := relays[(int(now.Unix()/60)+i)%len(relays)]
		up, err := reachable(ip)
		if err != nil {
			return "", "", err
		}
		if up {
			if _, active := r.paths[ip]; active && len(r.paths) == 1 {
				break
			}
			return ip, status + ", trying " + ip + " pending traffic checks", nil
		}
	}
	return "", status, nil
}
