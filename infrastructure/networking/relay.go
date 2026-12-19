package networking

import (
	"slices"
	"time"
)

// RelayTrial chooses a common candidate only after a failed end-to-end
// probe. All endpoints use the same one-minute windows so that independently
// supervised peers can meet after a partial change or a watcher restart.
// A working path stays selected, including when a former relay recovers.
func RelayTrial(relays []string, active string, forwarding bool, now time.Time, reachable func(string) (bool, error)) (string, error) {
	if forwarding && slices.Contains(relays, active) {
		return active, nil
	}
	for i := range relays {
		ip := relays[(int(now.Unix()/60)+i)%len(relays)]
		up, err := reachable(ip)
		if err != nil {
			return "", err
		}
		if up {
			return ip, nil
		}
	}
	return "", nil
}
