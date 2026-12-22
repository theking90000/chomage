package delivery

// ComponentStatus describes the last observed HelmRelease and, once Flux
// has applied the bundle, its Deployment. Reasons never include raw messages.
type ComponentStatus struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

func (s ComponentStatus) String() string {
	line := s.Name + " · " + s.State
	if s.Reason != "" {
		line += " · " + s.Reason
	}
	return line
}

// Each check produces a fresh snapshot in distribution order. Keep the last
// one for the final report, but only print transitions while polling.
func (r *Result) componentReporter(step func(string)) func([]ComponentStatus) {
	return func(next []ComponentStatus) {
		for i, status := range next {
			if i >= len(r.Components) || status != r.Components[i] {
				step(status.String())
			}
		}
		r.Components = next
	}
}
