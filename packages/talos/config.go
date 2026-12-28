// Package talos maintains the Cluster and TalosConfiguration definitions,
// builds native Talos configurations and calls the Talos API.
package talos

import (
	"errors"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
)

type metal struct{}

func (metal) String() string        { return "metal" }
func (metal) RequiresInstall() bool { return true }
func (metal) InContainer() bool     { return false }

// Build combines native YAML documents. Talos checks the entire set for
// conflicts before encoding it. The returned bytes can contain secrets.
func Build(documents ...[]byte) ([]byte, error) {
	var docs []config.Document
	for _, data := range documents {
		part, err := configloader.NewFromBytes(data)
		if err != nil {
			return nil, errors.New("invalid Talos document")
		}
		docs = append(docs, part.Documents()...)
	}
	return encode(docs...)
}

func encode(docs ...config.Document) ([]byte, error) {
	cfg, err := container.New(docs...)
	if err != nil || len(docs) == 0 {
		return nil, errors.New("empty or conflicting Talos documents")
	}
	data, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		return nil, errors.New("cannot encode Talos configuration")
	}
	if err := Validate(data); err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

// Validate checks native YAML locally. Parser errors can include secret values.
func Validate(data []byte) error {
	cfg, err := configloader.NewFromBytes(data)
	if err != nil {
		return errors.New("invalid Talos configuration")
	}
	if _, err := cfg.ValidateAsClient(metal{}, validation.WithLocal(), validation.WithStrict()); err != nil {
		return errors.New("Talos configuration failed validation")
	}
	return nil
}
