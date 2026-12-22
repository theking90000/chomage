package catalog

// Bootstrap owns the provider approvals. The in-cluster API controller owns
// only the observations in a separate ConfigMap in the workload namespace.
const (
	Controller   = "chomage-extensions"
	Approvals    = "chomage-api-providers"
	Observations = "chomage-api-observations"
	Owner        = "extensions"
)

type Observation struct {
	Path        string   `json:"path,omitempty"`
	UID         string   `json:"uid"`
	Generation  int64    `json:"generation"`
	Digest      string   `json:"digest,omitempty"`
	Reason      string   `json:"reason"`
	Definitions []string `json:"definitions,omitempty"`
}
