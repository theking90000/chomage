// Package policy validates the chart values shared by the updater and CLI.
package policy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/Masterminds/semver/v3"
	"k8s.io/apimachinery/pkg/util/validation"
)

const Annotation = "updater.chomage.dev/policy"

type Policy struct {
	Semver   string `json:"semver,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Interval string `json:"interval"`
}

var tagPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)

func Decode(data []byte) (map[string]Policy, error) {
	var rules map[string]Policy
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rules); err != nil {
		return nil, err
	}
	for name, p := range rules {
		if err := p.Validate(name); err != nil {
			return nil, err
		}
	}
	return rules, nil
}

var intervalPattern = regexp.MustCompile(`^([0-9]+[hms])+$`)

func (p Policy) Validate(name string) error {
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return fmt.Errorf("invalid policy name %q", name)
	}
	if d, err := time.ParseDuration(p.Interval); err != nil || d < time.Minute || !intervalPattern.MatchString(p.Interval) {
		return fmt.Errorf("policy %s needs an interval of at least 1m using h, m or s", name)
	}
	if (p.Semver == "") == (p.Tag == "") {
		return fmt.Errorf("policy %s requires exactly one of tag or semver", name)
	}
	if p.Tag != "" && !tagPattern.MatchString(p.Tag) {
		return fmt.Errorf("invalid tag for %s", name)
	}
	if p.Semver != "" {
		if _, err := semver.NewConstraint(p.Semver); err != nil {
			return fmt.Errorf("invalid semver for %s: %w", name, err)
		}
	}
	return nil
}

func (p Policy) Accepts(tag string) bool {
	if p.Tag != "" {
		return tag == p.Tag
	}
	v, err := semver.NewVersion(tag)
	r, e := semver.NewConstraint(p.Semver)
	return err == nil && e == nil && r.Check(v)
}
