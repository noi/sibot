package main

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// What a plan does, as make deploy sees it.
const (
	planNone  = "none"  // nothing to change
	planImage = "image" // only what a deploy changes: the services' image and traffic
	planOther = "other" // anything else, which a person should look at first
)

type tfPlan struct {
	FormatVersion   string `json:"format_version"`
	ResourceChanges []struct {
		Address string `json:"address"`
		Type    string `json:"type"`
		Change  struct {
			Actions      []string `json:"actions"`
			Before       any      `json:"before"`
			After        any      `json:"after"`
			AfterUnknown any      `json:"after_unknown"`
		} `json:"change"`
	} `json:"resource_changes"`
}

// classifyPlan reads tofu show -json of a saved plan. For a plan that isn't
// just a deploy, it also says what else it changes.
func classifyPlan(r io.Reader) (kind string, reasons []string, err error) {
	var p tfPlan
	if err := json.NewDecoder(r).Decode(&p); err != nil {
		return "", nil, fmt.Errorf("reading the plan: %w", err)
	}
	if p.FormatVersion == "" {
		return "", nil, fmt.Errorf("reading the plan: no format_version; is it tofu show -json output?")
	}
	deploys := false
	for _, rc := range p.ResourceChanges {
		actions := rc.Change.Actions
		switch {
		case slices.Equal(actions, []string{"no-op"}), slices.Equal(actions, []string{"read"}):
			continue
		case rc.Type == "google_cloud_run_v2_service" && slices.Equal(actions, []string{"update"}):
			var paths [][]string
			diffPaths(rc.Change.Before, rc.Change.After, rc.Change.AfterUnknown, nil, &paths)
			if len(paths) == 0 {
				reasons = append(reasons, rc.Address+": update with no known differences")
			}
			for _, path := range paths {
				if deployOwned(path) {
					deploys = true
				} else {
					reasons = append(reasons, rc.Address+": "+strings.Join(path, "."))
				}
			}
		default:
			reasons = append(reasons, rc.Address+": "+strings.Join(actions, ", "))
		}
	}
	switch {
	case len(reasons) > 0:
		return planOther, reasons, nil
	case deploys:
		return planImage, nil, nil
	default:
		return planNone, nil, nil
	}
}

// deployOwned reports whether a changed attribute is one make deploy sets:
// a container's image, or the traffic, which a rollback moves by hand.
func deployOwned(path []string) bool {
	if len(path) > 0 && path[0] == "traffic" {
		return true
	}
	return len(path) == 5 && path[0] == "template" && path[2] == "containers" && path[4] == "image"
}

// diffPaths appends the paths of the leaves that differ between before and
// after, skipping what is only known after apply.
func diffPaths(before, after, unknown any, path []string, out *[][]string) {
	if u, ok := unknown.(bool); ok && u {
		return
	}
	at := func(k string) []string { return append(slices.Clip(path), k) }
	switch a := after.(type) {
	case map[string]any:
		b, ok := before.(map[string]any)
		if !ok {
			*out = append(*out, slices.Clone(path))
			return
		}
		u, _ := unknown.(map[string]any)
		keys := make([]string, 0, len(a)+len(b))
		for k := range a {
			keys = append(keys, k)
		}
		for k := range b {
			if _, ok := a[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			diffPaths(b[k], a[k], u[k], at(k), out)
		}
	case []any:
		b, ok := before.([]any)
		if !ok {
			*out = append(*out, slices.Clone(path))
			return
		}
		u, _ := unknown.([]any)
		for i := range max(len(a), len(b)) {
			var bi, ai, ui any
			if i < len(b) {
				bi = b[i]
			}
			if i < len(a) {
				ai = a[i]
			}
			if i < len(u) {
				ui = u[i]
			}
			diffPaths(bi, ai, ui, at(strconv.Itoa(i)), out)
		}
	default:
		if !reflect.DeepEqual(before, after) {
			*out = append(*out, slices.Clone(path))
		}
	}
}

// readOutput returns a string output of tofu output -json, or "" if the
// state doesn't have it (OpenTofu leaves null outputs out).
func readOutput(r io.Reader, name string) (string, error) {
	var outputs map[string]struct {
		Value any `json:"value"`
	}
	if err := json.NewDecoder(r).Decode(&outputs); err != nil {
		return "", fmt.Errorf("reading tofu output -json: %w", err)
	}
	o, ok := outputs[name]
	if !ok || o.Value == nil {
		return "", nil
	}
	s, ok := o.Value.(string)
	if !ok {
		return "", fmt.Errorf("output %s isn't a string", name)
	}
	return s, nil
}
