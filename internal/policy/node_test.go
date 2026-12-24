package policy

import (
	"reflect"
	"testing"
)

func TestNodeSignalsPackageScripts(t *testing.T) {
	tests := []struct {
		name          string
		before, after string
		want          []string
	}{
		{"test command changed", `{"scripts":{"test":"jest"}}`, `{"scripts":{"test":"jest --runInBand"}}`, []string{nodeTestCommandChanged}},
		{"test alias removed", `{"scripts":{"test:unit":"jest"}}`, `{"scripts":{}}`, []string{nodeTestCommandChanged}},
		{"pretest added", `{"scripts":{"test":"jest"}}`, `{"scripts":{"test":"jest","pretest":"prepare"}}`, []string{nodeTestCommandChanged}},
		{"unrelated script", `{"scripts":{"build":"one"}}`, `{"scripts":{"build":"two"}}`, []string{}},
		{"package jest config changed", `{"jest":{"passWithNoTests":false}}`, `{"jest":{"passWithNoTests":true}}`, []string{nodeTestConfigChanged}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodeSignals("package.json", []byte(tt.before), []byte(tt.after))
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNodeSignalsJestRiskChanges(t *testing.T) {
	tests := []struct {
		name          string
		before, after string
		want          []string
	}{
		{"positive coverage minimum lowered", `{"coverageThreshold":{"global":{"branches":80,"lines":75}}}`, `{"coverageThreshold":{"global":{"branches":70,"lines":75}}}`, []string{nodeCoverageReduced}},
		{"negative uncovered maximum loosened", `{"coverageThreshold":{"global":{"statements":-10}}}`, `{"coverageThreshold":{"global":{"statements":-20}}}`, []string{nodeCoverageReduced}},
		{"coverage metric removed", `{"coverageThreshold":{"global":{"lines":80}}}`, `{"coverageThreshold":{"global":{}}}`, []string{nodeCoverageReduced}},
		{"global threshold removed", `{"coverageThreshold":{"global":{"lines":80}}}`, `{"coverageThreshold":{}}`, []string{nodeCoverageReduced}},
		{"ignore patterns changed", `{"testPathIgnorePatterns":["dist"]}`, `{"testPathIgnorePatterns":["dist","tests"]}`, []string{nodeTestConfigChanged}},
		{"coverage ignore changed", `{"coveragePathIgnorePatterns":["vendor"]}`, `{"coveragePathIgnorePatterns":["vendor","src"]}`, []string{nodeTestConfigChanged}},
		{"test match changed", `{"testMatch":["**/*.test.js"]}`, `{"testMatch":["**/*.spec.js"]}`, []string{nodeTestConfigChanged}},
		{"test regex removed", `{"testRegex":"test"}`, `{}`, []string{nodeTestConfigChanged}},
		{"pass with no tests enabled", `{"passWithNoTests":false}`, `{"passWithNoTests":true}`, []string{nodeTestConfigChanged}},
		{"stricter coverage", `{"coverageThreshold":{"global":{"lines":75,"statements":-10}}}`, `{"coverageThreshold":{"global":{"lines":80,"statements":-5}}}`, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodeSignals("jest.config.json", []byte(tt.before), []byte(tt.after))
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNodeSignalsMalformedConfig(t *testing.T) {
	tests := []struct{ path, before, after string }{
		{"package.json", `{"scripts":{"test":"jest"}}`, `{"scripts":{"test":"jest","test":"mocha"}}`},
		{"jest.config.json", `{"passWithNoTests":false}`, `{"passWithNoTests":true,"passWithNoTests":false}`},
		{"jest.config.json", `{"coverageThreshold":{"global":{"lines":80}}}`, `{"coverageThreshold":{"global":{"lines":"low"}}}`},
		{"jest.config.json", `{"coverageThreshold":{"global":{"lines":80}}}`, `{"coverageThreshold":{"global":true}}`},
	}
	for _, tt := range tests {
		got := nodeSignals(tt.path, []byte(tt.before), []byte(tt.after))
		if !reflect.DeepEqual(got, []string{configurationUnparsed}) {
			t.Errorf("%s: got %v", tt.path, got)
		}
	}
}

func TestNodeSignalsAreSortedUniqueAndPathIndependent(t *testing.T) {
	before := []byte(`{"scripts":{"test":"jest"},"jest":{"testMatch":["a"],"passWithNoTests":false}}`)
	after := []byte(`{"scripts":{"test":"other"},"jest":{"testMatch":["b"],"passWithNoTests":true}}`)
	got := nodeSignals("nested/private/package.json", before, after)
	want := []string{nodeTestCommandChanged, nodeTestConfigChanged}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
