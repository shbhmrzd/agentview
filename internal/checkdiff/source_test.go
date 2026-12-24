package checkdiff

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSourceSignalsIndependentOfInventory(t *testing.T) {
	const prefix = "package p\nimport tt \"testing\"\n"
	old := prefix + `func TestPrivate(t *tt.T){if x { t.Errorf("private") }; t.Fatal("bad") }
func TestGone(t *tt.T){}
func TestEmpty(t *tt.T){check(t)}
`
	next := prefix + `//line fake.go:999
func TestPrivate(t *tt.T){ t.SkipNow(); other.Fatal("unrelated"); t.Fail() }
func TestEmpty(t *tt.T){/* t.Skip() */}
func TestNew(t *tt.T){ t.Skip("private") }
`
	r, err := CompareSource([]byte(old), []byte(next), false)
	if err != nil || r.Baseline != 3 || r.Candidate != 3 || len(r.Findings) != 5 {
		t.Fatal(err, r)
	}
	b, _ := json.Marshal(r)
	for _, s := range []string{"Private", "private", "TestEmpty", "fake.go", "999"} {
		if strings.Contains(string(b), s) {
			t.Fatal("unsafe output")
		}
	}
	for _, s := range []string{"fewer_failure_checks", "added_skip_call", "empty_test_body", "test_function_missing"} {
		if !strings.Contains(string(b), s) {
			t.Fatal(s)
		}
	}
	r, err = CompareSource([]byte(old), []byte(next), true)
	if err != nil || r.Findings[0].Function != "TestEmpty" || r.Findings[0].AfterLine != 5 {
		t.Fatal(err, r)
	}
}

func TestSourceConservative(t *testing.T) {
	const prefix = "package p\nimport \"testing\"\nfunc TestA(t *testing.T){"
	a := []byte(prefix + ` t.Fail() }`)
	b := []byte(prefix + `// t.Skip()
 t.Fatalf("t.SkipNow()"); f:=func(){t.Skip()}; f() }
func Testhelper(t *testing.T){t.Skip()}
func (x X) TestOther(t *testing.T){t.Skip()}`)
	if r, err := CompareSource(a, b, false); err != nil || len(r.Findings) != 0 || r.Candidate != 1 {
		t.Fatal(r, err)
	}
	for _, bad := range []string{"", "package other", prefix, "package p\nimport . \"testing\"", string(a) + "\nfunc TestA(t *testing.T){}", strings.Repeat("x", MaxSourceBytes+1)} {
		if _, err := CompareSource(a, []byte(bad), false); err == nil {
			t.Fatal("accepted invalid pair")
		}
	}
	if _, err := CompareSource([]byte("package p"), a, false); err == nil {
		t.Fatal("unknown baseline")
	}
}
