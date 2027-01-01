package config

import (
	"bytes"

	"github.com/unknwon/goconfig"
)

// Sections uses the same parser as Veloxpack. All loaded sections share the
// driver's process, including helpers referenced by crypt and alias remotes.
// Never propagate parser diagnostics because they can contain credentials.
func Sections(data []byte) (all, selectable []string) {
	file, err := goconfig.LoadFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, nil
	}
	for _, name := range file.GetSectionList() {
		if name == goconfig.DEFAULT_SECTION {
			continue
		}
		all = append(all, name)
		values, err := file.GetSection(name)
		if err == nil && ValidRemote(name) && values["type"] != "" {
			selectable = append(selectable, name)
		}
	}
	return all, selectable
}
