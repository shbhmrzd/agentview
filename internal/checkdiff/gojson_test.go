package checkdiff

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseGoMultiplePackagesAndSubtests(t *testing.T) {
	input := strings.Join([]string{
		`{"Action":"start","Package":"example/a"}`,
		`{"Action":"run","Package":"example/a","Test":"TestOne"}`,
		`{"Action":"output","Package":"example/a","Test":"TestOne","Output":"secret output"}`,
		`{"Action":"run","Package":"example/a","Test":"TestOne/case"}`,
		`{"Action":"pass","Package":"example/a","Test":"TestOne/case","Elapsed":0}`,
		`{"Action":"pass","Package":"example/a","Test":"TestOne"}`,
		`{"Action":"pass","Package":"example/a"}`,
		`{"Action":"start","Package":"example/b"}`,
		`{"Action":"run","Package":"example/b","Test":"TestSkip"}`,
		`{"Action":"skip","Package":"example/b","Test":"TestSkip"}`,
		`{"Action":"pass","Package":"example/b"}`,
	}, "\n")
	r, err := ParseGo([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if r.Failed || r.Incomplete || r.Tests[ID{Suite: "example/a", Name: "TestOne/case"}] != Passed || r.Tests[ID{Suite: "example/b", Name: "TestSkip"}] != Skipped {
		t.Fatalf("unexpected result: %#v", r)
	}
}

func TestParseGoFailuresIncludingBuildFailure(t *testing.T) {
	for _, input := range []string{
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"TestA"}` + "\n" + `{"Action":"fail","Package":"p","Test":"TestA"}` + "\n" + `{"Action":"fail","Package":"p"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"output","Package":"p","Output":"build failed"}` + "\n" + `{"Action":"fail","Package":"p"}`,
	} {
		r, err := ParseGo([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		if !r.Failed {
			t.Fatalf("expected failure: %#v", r)
		}
	}
}

func TestParseGoParallelPauseResume(t *testing.T) {
	input := strings.Join([]string{
		`{"Action":"start","Package":"p"}`,
		`{"Action":"run","Package":"p","Test":"TestParent"}`,
		`{"Action":"pause","Package":"p","Test":"TestParent"}`,
		`{"Action":"run","Package":"p","Test":"TestParent/child"}`,
		`{"Action":"pass","Package":"p","Test":"TestParent/child"}`,
		`{"Action":"cont","Package":"p","Test":"TestParent"}`,
		`{"Action":"pass","Package":"p","Test":"TestParent"}`,
		`{"Action":"pass","Package":"p"}`,
	}, "\n")
	if _, err := ParseGo([]byte(input)); err != nil {
		t.Fatal(err)
	}
}

func TestParseGoRejectsAmbiguousAndIncompleteStreams(t *testing.T) {
	bad := []string{
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"pass","Package":"p","Test":"T"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p","Test":"T"}` + "\n" + `{"Action":"fail","Package":"p","Test":"T"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p"}` + "\n" + `{"Action":"fail","Package":"p"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p","Test":"T"}` + "\n" + `{"Action":"pass","Package":"p"}` + "\n" + `{"Action":"output","Package":"p","Output":"{`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"start","action":"fail","Package":"p"}`,
		`{"Action":"start","Package":"p"}` + "\n" + `{"Action":"run","Package":"p","Test":"T"}` + "\n" + `{"Action":"pause","Package":"p","Test":"T"}` + "\n" + `{"Action":"fail","Package":"p"}`,
	}
	for i, input := range bad {
		if _, err := ParseGo([]byte(input)); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestParseGoDoesNotExposeOutput(t *testing.T) {
	input := `{"Action":"start","Package":"p"}` + "\n" + `{"Action":"output","Package":"p","Output":"private marker"}` + "\n" + `{"Action":"pass","Package":"p"}`
	r, err := ParseGo([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(r), "private marker") {
		t.Fatal("output leaked")
	}
}

func TestGoUnattributedFailure(t *testing.T) {
	data := `{"Action":"build-output","ImportPath":"p","Output":"bad"}
{"Action":"build-fail","ImportPath":"p"}
{"Action":"start","Package":"p"}
{"Action":"fail","Package":"p"}`
	r, err := ParseGo([]byte(data))
	if err != nil || !r.Failed || !r.Incomplete {
		t.Fatal(r, err)
	}
	for _, bad := range []string{`{"Action":"start","Package":"p\u0000x"}`, `{"Action":"pass","Package":"p","Test":null}`, `{"Action":"start","ImportPath":"p"}`} {
		if _, err := decodeGoEvent([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
