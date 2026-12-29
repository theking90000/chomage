package talos

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
)

// MachineConfiguration returns the current configuration and hardware UUID only when it is safe
// to edit. The caller must clear the returned bytes, which contain private keys.
func (c *Client) MachineConfiguration(ctx context.Context, machine string) ([]byte, string, error) {
	var o Observation
	err := c.configurations(ctx, &o)
	defer clear(o.Persistent)
	if err == nil && o.Hostname != machine && o.FQDN != machine {
		err = errors.New("Talos hostname does not match the requested machine")
	}
	// On first boot Talos can expose only active version 1. Never overwrite
	// a staged configuration or persist a temporary trial.
	if err == nil && (len(o.Persistent) == 0 && o.ActiveVersion != "1" || len(o.Persistent) > 0 && !bytes.Equal(o.Active, o.Persistent)) {
		err = errors.New("Talos configuration has pending changes")
	}
	var id string
	if err == nil {
		id, err = c.hardwareUUID(ctx)
	}
	if err != nil {
		clear(o.Active)
		return nil, "", err
	}
	return o.Active, strings.ToLower(id), nil
}

// EditNetworkRule returns nil for a matching configuration. A nil desired
// rule removes only the named document.
func EditNetworkRule(data []byte, name string, desired *network.RuleConfigV1Alpha1) ([]byte, error) {
	cfg, err := configloader.NewFromBytes(data)
	if err != nil {
		return nil, errors.New("invalid Talos configuration")
	}
	docs := cfg.Documents()
	index := -1
	for i, doc := range docs {
		if d, ok := doc.(*network.RuleConfigV1Alpha1); ok && d.Name() == name {
			index = i
			break
		}
	}
	switch {
	case desired == nil:
		if index < 0 {
			return nil, nil
		}
		docs = slices.Delete(docs, index, index+1)
	case cfg.NetworkRules().DefaultAction() != nethelpers.DefaultActionBlock:
		return nil, errors.New("expected Talos default ingress action block")
	case desired.Name() != name:
		return nil, errors.New("unexpected Talos rule name")
	case index < 0:
		docs = append(docs, desired)
	case reflect.DeepEqual(docs[index], desired):
		return nil, nil
	default:
		docs[index] = desired
	}
	return encode(docs...)
}
