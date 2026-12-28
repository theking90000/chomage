// Package publish applies declarations to the current Resources inventory.
package publish

import (
	"bufio"
	"errors"
	"io"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// YAML decodes all documents in one stream. Empty documents are ignored.
func YAML(r io.Reader) ([]unstructured.Unstructured, error) {
	var objects []unstructured.Unstructured
	docs := yaml.NewYAMLReader(bufio.NewReader(r))
	for {
		data, err := docs.Read()
		if err == io.EOF {
			return objects, nil
		}
		if err != nil {
			return nil, errors.New("cannot read YAML document")
		}
		var obj unstructured.Unstructured
		if err := yaml.UnmarshalStrict(data, &obj.Object); err != nil {
			// A decoder error can include the contents of the declaration.
			return nil, errors.New("invalid YAML declaration")
		}
		if obj.Object != nil {
			objects = append(objects, obj)
		}
	}
}
