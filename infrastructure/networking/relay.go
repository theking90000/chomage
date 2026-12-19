package networking

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// RelayTraffic covers one observation pass. A reply proves that the
// source's relay forwards traffic. Silence only describes that pair.
type RelayTraffic struct {
	paths  map[string]bool // observed relay to whether any peer replied through it
	missed []string
}

// Probe every indirect peer, even after a reply or timeout. An execution
// error leaves the observation incomplete and must stop the entire pass.
func (r *RelayTraffic) Probe(m intent.Topology, local, via string, ping func(string) (bool, error)) error {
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

// Trial returns a new relay only if a change is needed. A partial switch
// can resume towards a verified path, but must never displace a working
// pair. Independent watchers use common windows when no path is working.
func (r RelayTraffic) Trial(relays []string, now time.Time, reachable func(string) (bool, error)) (next, status string, err error) {
	var missing string
	if len(r.missed) > 0 {
		missing = ", no reply from " + strings.Join(r.missed, ", ")
	}
	var working []string
	for via, up := range r.paths {
		if up {
			working = append(working, via)
		}
	}
	if len(working) > 0 {
		slices.Sort(working)
		via := strings.Join(working, ", ")
		status = "verified bidirectional traffic through " + via
		if missing != "" {
			status = "partial connectivity through " + via + missing
		}
		if len(working) == 1 && len(r.paths) > 1 {
			// Only the peers on an unverified path need to move.
			up, err := reachable(working[0])
			if err != nil {
				return "", "", err
			}
			if up {
				return working[0], status + ", trying this relay for the remaining peers", nil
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
