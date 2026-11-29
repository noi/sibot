// Package strictyaml decodes the YAML files people edit by hand (config.yaml
// and the definition files), failing on mistakes that would otherwise be
// silently ignored.
package strictyaml

import (
	"bytes"
	"errors"
	"io"

	"go.yaml.in/yaml/v4"
)

// Unmarshal decodes a single YAML document into out. Unknown keys and a
// second document are errors, so a typo or a stray "---" doesn't fall back
// to defaults. Empty input, or only comments, leaves out unchanged.
func Unmarshal(raw []byte, out any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("yaml: more than one document")
	}
	return nil
}
