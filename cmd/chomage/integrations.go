package main

import (
	"maps"
	"slices"
)

type integration struct {
	NeedsIdentity bool
	Add           func(*wizard) error
	Doctor        func(*wizard) error
}

// Integrations check their prerequisites in the checkout, independent of run order.
var integrations = map[string]integration{
	"auto-updater":       {Add: addAutoUpdater, Doctor: doctorAutoUpdater},
	"backup":             {Add: addBackup, Doctor: doctorBackup},
	"backup-scheduler":   chartIntegration("backup-scheduler", "Install Backup before creating a BackupPolicy."),
	"certs":              {Add: addCerts, Doctor: doctorCerts},
	"dns":                {Add: addDNS, Doctor: doctorDNS},
	"edge":               {Add: addEdge, Doctor: doctorEdge},
	"grafana":            chartIntegration("grafana", "Back up grafana-data and its original encryption Credential together."),
	"ingress":            {Add: addIngress, Doctor: doctorIngress},
	"metrics":            chartIntegration("metrics", "Prometheus collects kubelet and API server metrics cluster-wide. Namespace filters apply only to annotated pods."),
	"node-exporter":      chartIntegration("node-exporter", "Host metrics on TCP 9100 are unauthenticated. The firewall allows all Linux node addresses."),
	"kube-state-metrics": chartIntegration("kube-state-metrics", "The exporter reads cluster-wide object state and exposes metrics for all namespaces on Pod port 8080."),
	"metrics-server":     chartIntegration("metrics-server", "After syncing, run kubectl top nodes and kubectl top pods -A."),
	"sso":                {Add: addSSO, Doctor: doctorSSO},
	"storage":            {Add: addStorage, Doctor: doctorStorage},
	"remote-storage":     {Add: addRemoteStorage, Doctor: doctorRemoteStorage},
	"portable-storage":   {Add: addPortableStorage, Doctor: doctorPortableStorage},
	"operator":           {NeedsIdentity: true, Add: addOperator, Doctor: doctorOperator},
	"git-editor":         {NeedsIdentity: true, Add: addGitEditor, Doctor: doctorGitEditor},
	"git-watch":          {Add: addGitWatch, Doctor: doctorGitWatch},
}

func integrationNames() []string { return slices.Sorted(maps.Keys(integrations)) }
