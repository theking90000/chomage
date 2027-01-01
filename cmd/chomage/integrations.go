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
	"auto-updater":     {Add: addAutoUpdater, Doctor: doctorAutoUpdater},
	"backup":           {Add: addBackup, Doctor: doctorBackup},
	"certs":            {Add: addCerts, Doctor: doctorCerts},
	"dns":              {Add: addDNS, Doctor: doctorDNS},
	"edge":             {Add: addEdge, Doctor: doctorEdge},
	"ingress":          {Add: addIngress, Doctor: doctorIngress},
	"metrics-server":   {Add: addMetricsServer, Doctor: doctorMetricsServer},
	"storage":          {Add: addStorage, Doctor: doctorStorage},
	"remote-storage":   {Add: addRemoteStorage, Doctor: doctorRemoteStorage},
	"portable-storage": {Add: addPortableStorage, Doctor: doctorPortableStorage},
	"operator":         {NeedsIdentity: true, Add: addOperator, Doctor: doctorOperator},
	"git-editor":       {NeedsIdentity: true, Add: addGitEditor, Doctor: doctorGitEditor},
	"git-watch":        {Add: addGitWatch, Doctor: doctorGitWatch},
}

func integrationNames() []string { return slices.Sorted(maps.Keys(integrations)) }
