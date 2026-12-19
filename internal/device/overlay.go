package device

// overlay.go — layering one device file over another. An overlay names its
// base with [device] extends and is merged onto the base's TOML before
// anything is decoded: tables merge key by key, and every other value (a
// number, a string, an array, an array of tables) replaces the base's
// whole. The merged document is then decoded as strictly as any device file
// and validated as a whole, so an overlay can produce nothing a hand-written
// file could not.

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/BurntSushi/toml"
)

// mergeTables lays over onto base, in place, and returns base: a table in
// both is merged, anything else in over replaces base's.
func mergeTables(base, over map[string]any) map[string]any {
	for k, v := range over {
		if ov, ok := v.(map[string]any); ok {
			if bv, ok := base[k].(map[string]any); ok {
				base[k] = mergeTables(bv, ov)
				continue
			}
		}
		base[k] = v
	}
	return base
}

// cloneTable deep-copies a decoded TOML table, so merging into the copy
// leaves the original as it was.
func cloneTable(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return cloneTable(v)
	case []map[string]any:
		out := make([]map[string]any, len(v))
		for i, t := range v {
			out[i] = cloneTable(t)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = cloneValue(e)
		}
		return out
	}
	return v
}

// changedKeys lists, sorted, the dotted keys whose value differs between a
// and b: a table is compared key by key, anything else as a whole.
func changedKeys(a, b map[string]any) []string {
	var out []string
	var walk func(prefix string, a, b map[string]any)
	walk = func(prefix string, a, b map[string]any) {
		keys := map[string]bool{}
		for k := range a {
			keys[k] = true
		}
		for k := range b {
			keys[k] = true
		}
		for k := range keys {
			av, bv := a[k], b[k]
			at, aok := av.(map[string]any)
			bt, bok := bv.(map[string]any)
			switch {
			case aok && bok:
				walk(prefix+k+".", at, bt)
			case !reflect.DeepEqual(av, bv):
				out = append(out, prefix+k)
			}
		}
	}
	walk("", a, b)
	sort.Strings(out)
	return out
}

// decodeTable decodes raw into a generic table, the form overlays are
// merged in.
func decodeTable(raw []byte) (map[string]any, error) {
	var m map[string]any
	if _, err := toml.Decode(string(raw), &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// parseTable decodes and validates a merged table as ParseConfig does a
// file, by encoding it back to TOML first: the strict decode (no key the
// format does not define) is what catches a misspelt key in an overlay.
func parseTable(m map[string]any) (Config, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(m); err != nil {
		return Config{}, fmt.Errorf("re-encoding the merged file: %w", err)
	}
	return ParseConfig(buf.Bytes())
}

// overlayBase returns the id an overlay extends, and whether raw is one: an
// overlay is a file whose [device] table has extends. It is an error for
// extends to be anything but an id, or for an overlay to name its own id.
func overlayBase(m map[string]any) (base string, overlay bool, err error) {
	dev, _ := m["device"].(map[string]any)
	v, ok := dev["extends"]
	if !ok {
		return "", false, nil
	}
	base, _ = v.(string)
	if base == "" {
		return "", true, fmt.Errorf("device.extends is the id of the device file to change")
	}
	if _, ok := dev["id"]; ok {
		return "", true, fmt.Errorf("an overlay takes the id of the file it extends; drop device.id")
	}
	return base, true, nil
}

// stripExtends returns m without [device] extends (and without [device] at
// all when that was its only key), the form merged onto the base.
func stripExtends(m map[string]any) map[string]any {
	out := cloneTable(m)
	dev, _ := out["device"].(map[string]any)
	delete(dev, "extends")
	if len(dev) == 0 {
		delete(out, "device")
	}
	return out
}

// namesKeyboardNode reports whether a decoded file gives any button a
// keyboard_node, which only a file reviewed into the binary may.
func namesKeyboardNode(m map[string]any) []string {
	var ids []string
	buttons, _ := m["buttons"].([]map[string]any)
	for i, b := range buttons {
		if _, ok := b["keyboard_node"]; ok {
			id, _ := b["id"].(string)
			if id == "" {
				id = fmt.Sprintf("#%d", i+1)
			}
			ids = append(ids, id)
		}
	}
	return slices.Clip(ids)
}
