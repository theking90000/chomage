// Package api contains the public dns.chomage.dev/v1 declarations.
package api

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

const (
	Group     = "dns.chomage.dev"
	Version   = "v1"
	Namespace = "chomage-apps"
)

type DNSZone struct {
	metav1.ObjectMeta `json:"metadata"`
	Spec              ZoneSpec `json:"spec"`
	Status            Status   `json:"status,omitempty"`
}

type ZoneSpec struct {
	Domain   string `json:"domain"`
	Provider string `json:"provider"`
	Key      string `json:"key"`
	ZoneID   string `json:"zoneID,omitempty"`
}

type DNSRecord struct {
	metav1.ObjectMeta `json:"metadata"`
	Spec              RecordSpec `json:"spec"`
	Status            Status     `json:"status,omitempty"`
}

type RecordSpec struct {
	Domain string `json:"domain"`
	Type   string `json:"type"`
	Value  string `json:"value"`
	Zone   string `json:"zone,omitempty"`
}

type ZoneReference struct {
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Generation int64  `json:"generation"`
	ZoneID     string `json:"zoneID"`
}

type Status struct {
	OwnerID            string             `json:"ownerID,omitempty"`
	ZoneID             string             `json:"zoneID,omitempty"`
	Zone               *ZoneReference     `json:"zone,omitempty"`
	VerifiedUntil      *metav1.Time       `json:"verifiedUntil,omitempty"`
	ObservedGeneration int64              `json:"observedGeneration"`
	Conditions         []metav1.Condition `json:"conditions"`
	Proposal           *Proposal          `json:"proposal,omitempty"`
}

// Proposal is a preview from declared intent, never a verified binding.
type Proposal struct {
	Zone           string   `json:"zone"`
	ZoneUID        string   `json:"zoneUID"`
	ZoneGeneration int64    `json:"zoneGeneration"`
	Contributors   int      `json:"contributors"`
	Targets        []string `json:"targets"`
}
