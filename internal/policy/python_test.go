package policy

import (
	"reflect"
	"testing"
)

func TestPythonSignalsCoverageFloor(t *testing.T) {
	tests := []struct {
		name, before, after string
		want                []string
	}{
		{"lower", "[report]\nfail_under = 90\n", "[report]\nfail_under = 80\n", []string{"coverage_floor_lowered"}},
		{"removed", "[coverage:report]\nfail_under=90\n", "[coverage:report]\nshow_missing = True\n", []string{"coverage_floor_removed"}},
		{"raised", "[report]\nfail_under=80\n", "[report]\nfail_under=90\n", nil},
		{"unchanged", "[report]\nfail_under=90\n", "[report]\nfail_under=90\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pythonSignals(".coveragerc", []byte(tt.before), []byte(tt.after))
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPythonSignalsCoveragePatterns(t *testing.T) {
	before := []byte("[run]\nomit =\n    legacy/*\n[report]\nexclude_lines =\n    pragma: no cover\n")
	after := []byte("[run]\nomit =\n    legacy/*\n    generated/*\n[report]\nexclude_lines =\n    pragma: no cover\n    if TYPE_CHECKING:\n")
	got := pythonSignals(".coveragerc", before, after)
	want := []string{"coverage_omit_added", "coverage_exclude_added"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPythonSignalsCoveragercAndCovFailUnder(t *testing.T) {
	got := pythonSignals(".coveragerc", []byte("[run]\nomit = old/*\n[report]\nexclude_also = old\n"), []byte("[run]\nomit =\n    old/*\n    new/*\n[report]\nexclude_also =\n    old\n    new\n"))
	if !reflect.DeepEqual(got, []string{"coverage_omit_added", "coverage_exclude_added"}) {
		t.Fatalf("got %v", got)
	}
	got = pythonSignals("pytest.ini", []byte("[pytest]\naddopts = --cov-fail-under=85 -k unit\n"), []byte("[pytest]\naddopts = --cov-fail-under 70 -k integration\n"))
	want := []string{"coverage_floor_lowered", "pytest_addopts_skip_added"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPythonSignalsInvalidAndRepeatedFloorAreUnparsed(t *testing.T) {
	for _, config := range []string{"[report]\nfail_under=NaN\n", "[report]\nfail_under=-1\n", "[report]\nfail_under=101\n", "[report]\nfail_under=80\nfail_under=70\n"} {
		got := pythonSignals(".coveragerc", []byte("[report]\nfail_under=90\n"), []byte(config))
		if !reflect.DeepEqual(got, []string{"configuration_unparsed"}) {
			t.Errorf("%q: got %v", config, got)
		}
	}
}

func TestPythonSignalsPytestSkipOptionsAndScope(t *testing.T) {
	before := []byte("[pytest]\naddopts = -q\ntestpaths = tests\n")
	after := []byte("[pytest]\naddopts = -q --ignore=tests/integration -k 'unit'\ntestpaths = tests\n    vendor_tests\nnorecursedirs = vendor\n")
	got := pythonSignals("pytest.ini", before, after)
	want := []string{"pytest_addopts_skip_added", "pytest_scope_changed"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPythonSignalsSeparateAddoptsForms(t *testing.T) {
	for _, value := range []string{"--ignore tests/slow", "-k unit", "-m unit", "--deselect tests/test_x.py::test_y", "-k=unit"} {
		got := pythonSignals("setup.cfg", nil, []byte("[tool:pytest]\naddopts = "+value+"\n"))
		if !reflect.DeepEqual(got, []string{"pytest_addopts_skip_added"}) {
			t.Errorf("addopts %q: got %v", value, got)
		}
	}
}

func TestPythonSignalsUnknownAndUnsupported(t *testing.T) {
	if got := pythonSignals("pytest.ini", []byte("[pytest]\ntestpaths = tests\n"), []byte("[pytest]\ntestpaths tests\n")); !reflect.DeepEqual(got, []string{"configuration_unparsed", "pytest_scope_changed"}) {
		t.Fatalf("got %v", got)
	}
	if got := pythonSignals("pyproject.toml", nil, []byte("[tool.pytest.ini_options]\naddopts='-k unit'")); got != nil {
		t.Fatalf("unsupported file returned %v", got)
	}
}

func TestPythonSignalsIgnoresCommentsAndValues(t *testing.T) {
	got := pythonSignals("tox.ini", []byte("[coverage:report]\nfail_under = 90 # target\n"), []byte("[coverage:report]\nfail_under = 90 ; same target\n"))
	if len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestPythonSignalsAbsentAndDeterministic(t *testing.T) {
	got := pythonSignals(".coveragerc", nil, []byte("[report]\nfail_under=0\n[coverage:run]\nomit=foo/*\n[coverage:report]\nexclude=bar\n"))
	want := []string{"coverage_omit_added", "coverage_exclude_added"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if pythonSignals("coveragerc", nil, []byte("[report]\nfail_under=0\n")) != nil {
		t.Fatal("unexpected signal for unsupported name")
	}
}
