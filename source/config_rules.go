package main

import (
	_ "embed"
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

// Offline projection of the published Codex config schema. Only validation
// keywords are retained. No external references, paths or code are resolved.
//
//go:embed config-rules.json
var ruleBytes []byte

type configRule struct {
	Ref                                string `json:"$ref"`
	Type, Format, Pattern              string
	Properties, Definitions            map[string]*configRule
	AllOf, OneOf, AnyOf                []*configRule
	AdditionalProperties               json.RawMessage
	Items, Not                         *configRule
	Required                           []string
	Enum                               []any
	Minimum, Maximum, ExclusiveMinimum *float64
	MinLength, MaxLength               *int
	extra                              *configRule
}

var readRules = sync.OnceValues(func() (*configRule, error) {
	var top configRule
	d := json.NewDecoder(strings.NewReader(string(ruleBytes)))
	d.DisallowUnknownFields()
	if err := d.Decode(&top); err != nil {
		return nil, err
	}
	return &top, top.prepare()
})

func (r *configRule) prepare() error {
	if r == nil {
		return nil
	}
	if a := r.AdditionalProperties; len(a) > 0 && a[0] == '{' {
		if err := json.Unmarshal(a, &r.extra); err != nil {
			return err
		}
	}
	for _, m := range []map[string]*configRule{r.Definitions, r.Properties} {
		for _, sub := range m {
			if e := sub.prepare(); e != nil {
				return e
			}
		}
	}
	for _, group := range [][]*configRule{r.AllOf, r.AnyOf, r.OneOf, {r.extra, r.Items, r.Not}} {
		for _, sub := range group {
			if e := sub.prepare(); e != nil {
				return e
			}
		}
	}
	return nil
}

var simpleSettingName = regexp.MustCompile("^[a-zA-Z0-9_-]+$")

// Never quote an arbitrary key, directory, account name or value in a report.
// Optional or future schema extensions are compatibility questions only.
func configMismatch(b []byte) string {
	root, e := readRules()
	if e != nil || root == nil || len(root.Properties) == 0 {
		return "The embedded configuration rules could not be loaded."
	}
	var v map[string]any
	if toml.Unmarshal(b, &v) != nil {
		return "The settings could not be checked against the local rules."
	}
	c := ruleCheck{root, 200000}
	why := c.check(root, v, "config", 0)
	if c.left < 0 {
		return "The configuration exceeds the local validation budget."
	}
	return why
}

type ruleCheck struct {
	root *configRule
	left int
}

func (c *ruleCheck) check(r *configRule, x any, path string, depth int) string {
	c.left--
	if c.left < 0 || depth > 96 || r == nil {
		c.left = -1
		return "Configuration check unavailable."
	}
	next := func(s *configRule, y any, p string) string { return c.check(s, y, p, depth+1) }
	if r.Ref != "" {
		return next(c.root.Definitions[strings.TrimPrefix(r.Ref, "#/definitions/")], x, path)
	}
	if len(r.Required) > 0 {
		if table, ok := x.(map[string]any); ok {
			for _, k := range r.Required {
				if _, ok := table[k]; !ok {
					return path + " is missing a required field."
				}
			}
		}
	}
	if r.Not != nil && next(r.Not, x, path) == "" {
		return path + " combines incompatible settings."
	}
	for _, s := range r.AllOf {
		if why := next(s, x, path); why != "" {
			return why
		}
	}
	for i, group := range [][]*configRule{r.AnyOf, r.OneOf} {
		if len(group) == 0 {
			continue
		}
		matches := 0
		for _, s := range group {
			if next(s, x, path) == "" {
				matches++
			}
		}
		if matches == 0 || i == 1 && matches != 1 {
			return path + " does not match a recognized option."
		}
	}
	if len(r.Enum) > 0 {
		matched := false
		for _, e := range r.Enum {
			if reflect.DeepEqual(x, e) {
				matched = true
				break
			}
		}
		if !matched {
			return path + " has an option outside the embedded rules."
		}
	}
	mismatch := path + " expects " + r.Type + " data."
	switch r.Type {
	case "object":
		table, ok := x.(map[string]any)
		if !ok {
			return mismatch
		}
		keys := make([]string, 0, len(table))
		for k := range table {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			s, ok := r.Properties[key]
			label := path + ".*"
			if ok {
				label = path + "." + key
			} else {
				if string(r.AdditionalProperties) == "false" {
					return path + " contains a setting outside the embedded rules."
				}
				s = r.extra
				if s == nil {
					continue
				}
				if r.Pattern != "" && !simpleSettingName.MatchString(key) {
					return path + " has an unfamiliar key format."
				}
			}
			if why := next(s, table[key], label); why != "" {
				return why
			}
		}
	case "array":
		arr, ok := x.([]any)
		if !ok {
			return mismatch
		}
		if r.Items != nil {
			for _, v := range arr {
				if why := next(r.Items, v, path+"[]"); why != "" {
					return why
				}
			}
		}
	case "string":
		val, ok := x.(string)
		if !ok {
			return mismatch
		}
		n := utf8.RuneCountInString(val)
		if r.MinLength != nil && n < *r.MinLength || r.MaxLength != nil && n > *r.MaxLength || r.Pattern != "" && !simpleSettingName.MatchString(val) {
			return path + " has an unrecognized length or format."
		}
	case "boolean":
		if _, ok := x.(bool); !ok {
			return mismatch
		}
	case "integer", "number":
		var n float64
		switch v := x.(type) {
		case int64:
			n = float64(v)
		case float64:
			if r.Type == "integer" {
				return mismatch
			}
			n = v
		default:
			return mismatch
		}
		if math.IsNaN(n) || math.IsInf(n, 0) || r.Minimum != nil && n < *r.Minimum || r.Maximum != nil && n > *r.Maximum || r.ExclusiveMinimum != nil && n <= *r.ExclusiveMinimum {
			return path + " is outside its allowed range."
		}
		if strings.HasPrefix(r.Format, "uint") && n < 0 || r.Format == "uint8" && n > 255 || r.Format == "uint16" && n > 65535 || r.Format == "uint32" && n > 4294967295 || r.Format == "int32" && (n < -2147483648 || n > 2147483647) {
			return path + " exceeds its numeric range."
		}
	case "":
	default:
		return "Unknown configuration rule."
	}
	return ""
}
