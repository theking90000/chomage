// Package publish applies declarations to the current Resources inventory.
package publish

import (
	"bufio"
	"errors"
	"io"
	"path"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// Select identifies declaration files by name.
func Select(name string) bool {
	ext := path.Ext(name)
	return ext == ".yaml" || ext == ".yml"
}

// Declarations collects the documents from one source revision.
type Declarations []unstructured.Unstructured

// Decode appends the documents in one selected file.
func (d *Declarations) Decode(input string) error {
	docs := yaml.NewYAMLReader(bufio.NewReader(strings.NewReader(input)))
	for {
		data, err := docs.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("cannot read YAML document")
		}
		var obj unstructured.Unstructured
		if err := yaml.UnmarshalStrict(data, &obj.Object); err != nil {
			// A decoder error can include the contents of the declaration.
			return errors.New("invalid YAML declaration")
		}
		if obj.Object != nil {
			*d = append(*d, obj)
		}
	}
}
