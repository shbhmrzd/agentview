package policy

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

const (
	nodeTestCommandChanged = "node_test_command_changed"
	nodeTestConfigChanged  = "node_test_config_changed"
	nodeCoverageReduced    = "node_coverage_threshold_reduced"
	configurationUnparsed  = "configuration_unparsed"
)

// nodeSignals reports policy-relevant changes in Node package and Jest
// configuration files. It deliberately returns only generic codes; input
// paths and configuration values are never included in a signal.
func nodeSignals(path string, before, after []byte) []string {
	var signals []string
	add := func(code string) { signals = append(signals, code) }

	switch {
	case path == "package.json" || strings.HasSuffix(path, "/package.json"):
		oldPkg, oldOK := parseJSONObject(before)
		newPkg, newOK := parseJSONObject(after)
		if !oldOK || !newOK {
			return []string{configurationUnparsed}
		}
		scriptsChanged, scriptsErr := scriptsChanged(oldPkg, newPkg)
		if scriptsErr {
			add(configurationUnparsed)
		} else if scriptsChanged {
			add(nodeTestCommandChanged)
		}
		oldJest, oldPresent, oldErr := jestFromPackage(oldPkg)
		newJest, newPresent, newErr := jestFromPackage(newPkg)
		if oldErr || newErr {
			add(configurationUnparsed)
		} else if oldPresent || newPresent {
			if !oldPresent {
				oldJest = map[string]json.RawMessage{}
			}
			if !newPresent {
				newJest = map[string]json.RawMessage{}
			}
			compareJest(oldJest, newJest, &signals)
		}
	case path == "jest.config.json" || strings.HasSuffix(path, "/jest.config.json"):
		oldConfig, oldOK := parseJSONObject(before)
		newConfig, newOK := parseJSONObject(after)
		if !oldOK || !newOK {
			return []string{configurationUnparsed}
		}
		compareJest(oldConfig, newConfig, &signals)
	default:
		return nil
	}
	return uniqueSorted(signals)
}

func parseJSONObject(data []byte) (map[string]json.RawMessage, bool) {
	if data == nil {
		return map[string]json.RawMessage{}, true
	}
	if !strictJSON(data) {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func scriptsChanged(oldPkg, newPkg map[string]json.RawMessage) (bool, bool) {
	oldScripts, oldOK := parseObjectField(oldPkg, "scripts")
	newScripts, newOK := parseObjectField(newPkg, "scripts")
	if !oldOK || !newOK {
		return false, true
	}
	keys := map[string]bool{}
	for k := range oldScripts {
		if relevantScript(k) {
			keys[k] = true
		}
	}
	for k := range newScripts {
		if relevantScript(k) {
			keys[k] = true
		}
	}
	changed := false
	for k := range keys {
		oldValue, oldPresent := oldScripts[k]
		newValue, newPresent := newScripts[k]
		if oldPresent && !jsonString(oldValue) || newPresent && !jsonString(newValue) {
			return false, true
		}
		if oldPresent != newPresent || !bytes.Equal(bytes.TrimSpace(oldValue), bytes.TrimSpace(newValue)) {
			changed = true
		}
	}
	return changed, false
}

func jsonString(raw json.RawMessage) bool {
	var value string
	return json.Unmarshal(raw, &value) == nil
}

func relevantScript(key string) bool {
	return key == "test" || strings.HasPrefix(key, "test:") || key == "pretest" || key == "posttest" || key == "ci" || key == "verify"
}

func parseObjectField(obj map[string]json.RawMessage, key string) (map[string]json.RawMessage, bool) {
	raw, ok := obj[key]
	if !ok {
		return map[string]json.RawMessage{}, true
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return nil, false
	}
	return value, true
}

func jestFromPackage(pkg map[string]json.RawMessage) (map[string]json.RawMessage, bool, bool) {
	raw, present := pkg["jest"]
	if !present {
		return nil, false, false
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw, &config); err != nil || config == nil {
		return nil, false, true
	}
	return config, true, false
}

func compareJest(oldConfig, newConfig map[string]json.RawMessage, signals *[]string) {
	if !validJestFields(oldConfig) || !validJestFields(newConfig) {
		*signals = append(*signals, configurationUnparsed)
		return
	}
	if thresholdReduced(oldConfig, newConfig, signals) {
		*signals = append(*signals, nodeCoverageReduced)
	}
	for _, key := range []string{"testPathIgnorePatterns", "coveragePathIgnorePatterns", "testMatch", "testRegex", "passWithNoTests"} {
		oldValue, oldPresent := oldConfig[key]
		newValue, newPresent := newConfig[key]
		if oldPresent != newPresent || !bytes.Equal(bytes.TrimSpace(oldValue), bytes.TrimSpace(newValue)) {
			*signals = append(*signals, nodeTestConfigChanged)
		}
	}
}

func validJestFields(config map[string]json.RawMessage) bool {
	for key, raw := range config {
		switch key {
		case "testPathIgnorePatterns", "coveragePathIgnorePatterns", "testMatch", "testRegex":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return false
			}
			var stringsValue []string
			var stringValue string
			if json.Unmarshal(raw, &stringsValue) != nil && json.Unmarshal(raw, &stringValue) != nil {
				return false
			}
		case "passWithNoTests":
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return false
			}
			var boolValue bool
			if json.Unmarshal(raw, &boolValue) != nil {
				return false
			}
		}
	}
	return true
}

// thresholdReduced detects a lower positive minimum or a larger absolute
// negative maximum uncovered count. Removing a previously enforced threshold
// is also a reduction in enforcement.
func thresholdReduced(oldConfig, newConfig map[string]json.RawMessage, signals *[]string) bool {
	oldRaw, oldPresent := oldConfig["coverageThreshold"]
	newRaw, newPresent := newConfig["coverageThreshold"]
	if !oldPresent || !newPresent {
		return oldPresent && !newPresent
	}
	oldThresholds, oldOK := rawObject(oldRaw)
	newThresholds, newOK := rawObject(newRaw)
	if !oldOK || !newOK {
		*signals = append(*signals, configurationUnparsed)
		return false
	}
	oldGlobalRaw, oldGlobal := oldThresholds["global"]
	newGlobalRaw, newGlobal := newThresholds["global"]
	if !oldGlobal || !newGlobal {
		return oldGlobal && !newGlobal
	}
	oldGlobalMap, oldOK := rawObject(oldGlobalRaw)
	newGlobalMap, newOK := rawObject(newGlobalRaw)
	if !oldOK || !newOK {
		*signals = append(*signals, configurationUnparsed)
		return false
	}
	reduced := false
	for metric, oldRaw := range oldGlobalMap {
		newRaw, present := newGlobalMap[metric]
		if !present {
			reduced = true
			continue
		}
		oldValue, oldOK := numericJSON(oldRaw)
		newValue, newOK := numericJSON(newRaw)
		if !oldOK || !newOK {
			*signals = append(*signals, configurationUnparsed)
			continue
		}
		if oldValue >= 0 && newValue >= 0 && newValue < oldValue || oldValue < 0 && newValue < 0 && newValue < oldValue {
			reduced = true
		}
	}
	return reduced
}

func rawObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func numericJSON(raw json.RawMessage) (float64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] == '"' || trimmed[0] == 'n' || trimmed[0] == 't' || trimmed[0] == 'f' || trimmed[0] == '{' || trimmed[0] == '[' {
		return 0, false
	}
	var value json.Number
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, false
	}
	n, err := value.Float64()
	return n, err == nil
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}
