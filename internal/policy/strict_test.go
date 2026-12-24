package policy

import (
	"strings"
	"testing"
)

func TestStrictJSON(t *testing.T) {
	if !strictJSON([]byte(`{"key":[null,1,{},false]}`)) {
		t.Fatal("valid object")
	}
	for _, bad := range []string{`{"n":1,"\u006e":2}`, `{"n":[{"x":1,"x":2}]}`, `{}{}`, `null`, `{"a":"\ud800"}`, `{"a":` + strings.Repeat("[", 65) + strings.Repeat("]", 65) + "}"} {
		if strictJSON([]byte(bad)) {
			t.Fatal("accepted malformed object")
		}
	}
}
