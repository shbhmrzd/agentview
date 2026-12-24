package policy

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

// pythonSignals reports conservative, value-free signals for changes to the
// Python test and coverage configuration files understood here. It never
// evaluates configuration or expands paths/globs.
func pythonSignals(path string, before, after []byte) []string {
	name := strings.ToLower(filepath.Base(path))
	if name != ".coveragerc" && name != "pytest.ini" && name != "setup.cfg" && name != "tox.ini" {
		return nil
	}
	old, oldOK := parsePythonConfig(string(before))
	new, newOK := parsePythonConfig(string(after))
	if before == nil {
		old, oldOK = parsedConfig{}, true
	}
	if after == nil {
		new, newOK = parsedConfig{}, true
	}
	if string(before) == string(after) {
		return nil
	}

	set := map[string]bool{}
	if !oldOK || !newOK {
		set["configuration_unparsed"] = true
	}
	oldFloor, oldHas, oldFloorValid := coverageFloor(old, name)
	newFloor, newHas, newFloorValid := coverageFloor(new, name)
	checkFloor := func(oldValue, newValue string, was, now, ambiguous bool) {
		parse := func(value string) (float64, bool) {
			n, err := strconv.ParseFloat(value, 64)
			return n, err == nil && !math.IsNaN(n) && n >= 0 && n <= 100
		}
		a, validA := parse(oldValue)
		b, validB := parse(newValue)
		if ambiguous || was && !validA || now && !validB || !oldOK || !newOK {
			set["configuration_unparsed"] = true
		} else if was && !now {
			set["coverage_floor_removed"] = true
		} else if was && now && b < a {
			set["coverage_floor_lowered"] = true
		}
	}
	checkFloor(oldFloor, newFloor, oldHas, newHas, !oldFloorValid || !newFloorValid)
	runSections, reportSections := []string{"coverage:run"}, []string{"coverage:report"}
	if name == ".coveragerc" {
		runSections, reportSections = []string{"run", "coverage:run"}, []string{"report", "coverage:report"}
	}
	if sectionAdditions(old, new, runSections, "omit") {
		set["coverage_omit_added"] = true
	}
	if sectionAdditions(old, new, reportSections, "omit") {
		set["coverage_omit_added"] = true
	}
	if sectionAdditions(old, new, reportSections, "exclude") {
		set["coverage_exclude_added"] = true
	}
	if sectionAdditions(old, new, reportSections, "exclude_lines") || sectionAdditions(old, new, reportSections, "exclude_also") {
		set["coverage_exclude_added"] = true
	}

	oldArgs := pytestArgs(old, name)
	newArgs := pytestArgs(new, name)
	if skipOptionAdded(oldArgs, newArgs) {
		set["pytest_addopts_skip_added"] = true
	}
	oldCovFloor, oldCovFound, oldCovBad := covFailUnder(oldArgs)
	newCovFloor, newCovFound, newCovBad := covFailUnder(newArgs)
	checkFloor(oldCovFloor, newCovFloor, oldCovFound, newCovFound, oldCovBad || newCovBad)
	for _, section := range pytestSections(name) {
		for _, key := range []string{"testpaths", "norecursedirs"} {
			if !sameValues(old.values(section, key), new.values(section, key)) && (len(old.values(section, key)) > 0 || len(new.values(section, key)) > 0) {
				set["pytest_scope_changed"] = true
			}
		}
	}
	result := make([]string, 0, len(set))
	for _, code := range []string{"configuration_unparsed", "coverage_floor_lowered", "coverage_floor_removed", "coverage_omit_added", "coverage_exclude_added", "pytest_addopts_skip_added", "pytest_scope_changed"} {
		if set[code] {
			result = append(result, code)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

type parsedConfig map[string]map[string][]string

func (p parsedConfig) values(section, key string) []string {
	return p[strings.ToLower(section)][strings.ToLower(key)]
}

func parsePythonConfig(text string) (parsedConfig, bool) {
	out := parsedConfig{}
	section := ""
	valid := true
	var pendingKey string
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(stripINIComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || len(line) < 3 {
				valid = false
				pendingKey = ""
				continue
			}
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section == "" {
				valid = false
			}
			pendingKey = ""
			continue
		}
		if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
			if pendingKey != "" {
				out[section][pendingKey] = append(out[section][pendingKey], line)
				continue
			}
			// Indented lines without a preceding option are ambiguous in INI.
			valid = false
			continue
		}
		sep := strings.IndexAny(line, "=:")
		if sep <= 0 {
			valid = false
			pendingKey = ""
			continue
		}
		key, value := strings.ToLower(strings.TrimSpace(line[:sep])), strings.TrimSpace(line[sep+1:])
		if key == "" {
			valid = false
			pendingKey = ""
			continue
		}
		if out[section] == nil {
			out[section] = map[string][]string{}
		}
		out[section][key] = append(out[section][key], value)
		pendingKey = key
	}
	return out, valid
}

func stripINIComment(s string) string {
	// Keep # and ; inside quoted strings. These files' relevant patterns are
	// normally unquoted; this small scanner avoids turning quoted content into
	// comments without pretending to implement the full INI grammar.
	var quote rune
	for i, r := range s {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			continue
		}
		if r == '#' || r == ';' {
			return s[:i]
		}
	}
	return s
}

func coverageFloor(p parsedConfig, name string) (string, bool, bool) {
	sections := []string{"report", "coverage:report"}
	if name != ".coveragerc" {
		sections = []string{"coverage:report"}
	}
	for _, s := range sections {
		if v := p.values(s, "fail_under"); len(v) > 0 {
			return strings.TrimSpace(strings.Join(v, " ")), true, len(v) == 1
		}
	}
	return "", false, true
}

func pytestSections(name string) []string {
	if name == "setup.cfg" {
		return []string{"tool:pytest"}
	}
	return []string{"pytest"}
}

func pytestArgs(p parsedConfig, name string) []string {
	var args []string
	for _, section := range pytestSections(name) {
		for _, value := range p.values(section, "addopts") {
			args = append(args, strings.Fields(value)...)
		}
	}
	return args
}

func skipOptionAdded(old, next []string) bool {
	// Compare each option together with its value, so changing an existing -k
	// or -m expression is visible too. Other addopts changes are outside scope.
	oldOpts, newOpts := skipOptions(old), skipOptions(next)
	return additions(oldOpts, newOpts)
}

func skipOptions(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--ignore-glob" || a == "--ignore" || a == "--deselect" || a == "-k" || a == "-m" {
			v := "<missing>"
			if i+1 < len(args) {
				i++
				v = args[i]
			}
			out = append(out, a+"\x00"+v)
		} else if strings.HasPrefix(a, "--ignore-glob=") || strings.HasPrefix(a, "--ignore=") || strings.HasPrefix(a, "--deselect=") || (strings.HasPrefix(a, "-k") && len(a) > 2) || (strings.HasPrefix(a, "-m") && len(a) > 2) {
			out = append(out, a)
		}
	}
	return out
}

func covFailUnder(args []string) (string, bool, bool) {
	var value string
	found := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--cov-fail-under" {
			if found || i+1 >= len(args) {
				return "", false, true
			}
			found = true
			i++
			value = args[i]
		} else if strings.HasPrefix(a, "--cov-fail-under=") {
			if found {
				return "", false, true
			}
			found = true
			value = strings.TrimPrefix(a, "--cov-fail-under=")
		}
	}
	return value, found, false
}

func additions(old, next []string) bool {
	counts := map[string]int{}
	for _, v := range old {
		counts[strings.TrimSpace(v)]++
	}
	for _, v := range next {
		v = strings.TrimSpace(v)
		if counts[v] > 0 {
			counts[v]--
		} else if v != "" {
			return true
		}
	}
	return false
}

func sectionAdditions(old, next parsedConfig, sections []string, key string) bool {
	var a, b []string
	for _, s := range sections {
		a = append(a, old.values(s, key)...)
		b = append(b, next.values(s, key)...)
	}
	return additions(a, b)
}

func sameValues(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimSpace(a[i]) != strings.TrimSpace(b[i]) {
			return false
		}
	}
	return true
}
