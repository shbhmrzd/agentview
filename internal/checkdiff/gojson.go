package checkdiff

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// ParseGo parses a bounded go test -json stream. Output text is never retained.
func ParseGo(data []byte) (Run, error) {
	if len(data) > MaxBytes {
		return Run{}, errors.New("go test JSON exceeds size limit")
	}
	if !utf8.Valid(data) {
		return Run{}, errors.New("invalid go test JSON encoding")
	}
	run := Run{Tests: make(map[ID]Status)}
	starts, terminals := map[string]bool{}, map[string]Status{}
	paused := map[string]bool{}
	packageStarted, packages := map[string]bool{}, map[string]Status{}
	failedTest := map[string]bool{}
	testsByPackage := map[string]int{}
	reader := bufio.NewReader(bytes.NewReader(data))
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				return Run{}, errors.New("empty go test JSON record")
			}
			ev, e := decodeGoEvent(line)
			if e != nil {
				return Run{}, errors.New("malformed go test JSON record")
			}
			if ev.action == "build-output" || ev.action == "build-fail" {
				if ev.test != "" {
					return Run{}, errors.New("unexpected test identity on build event")
				}
				if ev.action == "build-fail" {
					run.Failed, run.Incomplete = true, true
				}
			} else if ev.action == "output" {
				if !packageStarted[ev.pkg] || packages[ev.pkg] != "" {
					return Run{}, errors.New("output outside package run")
				}
			} else if ev.test != "" {
				if !packageStarted[ev.pkg] || packages[ev.pkg] != "" {
					return Run{}, errors.New("test event outside package run")
				}
				key := ev.pkg + "\x00" + ev.test
				switch ev.action {
				case "run":
					if starts[key] || terminals[key] != "" {
						return Run{}, errors.New("duplicate or ambiguous test event")
					}
					starts[key] = true
					if len(starts) > MaxTests {
						return Run{}, errors.New("go test JSON exceeds test limit")
					}
				case "pause", "cont":
					if !starts[key] || terminals[key] != "" || ev.action == "pause" && paused[key] || ev.action == "cont" && !paused[key] {
						return Run{}, errors.New("parallel event without active test")
					}
					paused[key] = ev.action == "pause"
				case "pass", "fail", "skip":
					if !starts[key] || terminals[key] != "" || paused[key] {
						return Run{}, errors.New("test terminal event without unique start")
					}
					st := map[string]Status{"pass": Passed, "fail": Failed, "skip": Skipped}[ev.action]
					terminals[key] = st
					run.Tests[ID{Suite: ev.pkg, Name: ev.test}] = st
					testsByPackage[ev.pkg]++
					if st == Failed {
						run.Failed = true
						failedTest[ev.pkg] = true
					}
				default:
					return Run{}, errors.New("unsupported go test JSON action")
				}
			} else {
				switch ev.action {
				case "start":
					if packageStarted[ev.pkg] || packages[ev.pkg] != "" {
						return Run{}, errors.New("duplicate package start")
					}
					packageStarted[ev.pkg] = true
				case "pass", "fail", "skip":
					if !packageStarted[ev.pkg] || packages[ev.pkg] != "" {
						return Run{}, errors.New("package terminal event without unique start")
					}
					st := map[string]Status{"pass": Passed, "fail": Failed, "skip": Skipped}[ev.action]
					packages[ev.pkg] = st
					if st == Failed {
						run.Failed = true
					}
				default:
					return Run{}, errors.New("unsupported go test JSON action")
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return Run{}, errors.New("truncated go test JSON")
		}
	}
	if len(packages) == 0 {
		return Run{}, errors.New("missing package terminal event")
	}
	for p, st := range packages {
		if st == Failed && !failedTest[p] {
			run.Incomplete = true
		}
		if st == Passed && failedTest[p] {
			return Run{}, errors.New("package passed with failed test")
		}
		if st == Skipped && testsByPackage[p] > 0 {
			return Run{}, errors.New("skipped package contains test records")
		}
	}
	for key := range starts {
		p, _, _ := strings.Cut(key, "\x00")
		if terminals[key] == "" {
			return Run{}, errors.New("test missing terminal event")
		}
		if packages[p] == "" {
			return Run{}, errors.New("missing package terminal event")
		}
	}
	for p := range packageStarted {
		if packages[p] == "" {
			return Run{}, errors.New("package missing terminal event")
		}
	}
	return run, nil
}

type goEvent struct{ action, pkg, test string }

// Decode through token iteration so duplicate keys and case aliases cannot be
// silently overwritten by encoding/json for identity fields.
func decodeGoEvent(line []byte) (goEvent, error) {
	var ev goEvent
	d := json.NewDecoder(bytes.NewReader(line))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return ev, errors.New("bad object")
	}
	seen := map[string]bool{}
	for d.More() {
		t, e := d.Token()
		if e != nil {
			return ev, e
		}
		key, ok := t.(string)
		if !ok {
			return ev, errors.New("bad key")
		}
		canonical := strings.ToLower(key)
		if seen[canonical] {
			return ev, errors.New("duplicate field")
		}
		seen[canonical] = true
		var value json.RawMessage
		if e = d.Decode(&value); e != nil {
			return ev, e
		}
		var s string
		if canonical == "action" || canonical == "package" || canonical == "importpath" || canonical == "test" {
			if e = json.Unmarshal(value, &s); e != nil || strings.TrimSpace(s) == "" || len(s) > 4096 || strings.ContainsAny(s, "\x00\r\n\ufffd") {
				return ev, errors.New("invalid go test event field")
			}
		}
		switch canonical {
		case "action":
			ev.action = s
		case "package", "importpath":
			if ev.pkg != "" && ev.pkg != s {
				return ev, errors.New("conflicting package fields")
			}
			ev.pkg = s
		case "test":
			ev.test = s
		}
	}
	if _, err = d.Token(); err != nil {
		return ev, err
	}
	if _, err = d.Token(); err != io.EOF {
		return ev, errors.New("trailing JSON")
	}
	build := ev.action == "build-output" || ev.action == "build-fail"
	if ev.action == "" || ev.pkg == "" || build != seen["importpath"] || build == seen["package"] {
		return ev, errors.New("missing identity")
	}
	return ev, nil
}
