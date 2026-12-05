package main

import (
	"go/parser"
	"go/token"
	"testing"
)

func findingsFor(t *testing.T, path string) []finding {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return checkFile(fset, f)
}

func TestCheckErrorCodesBad(t *testing.T) {
	got := findingsFor(t, "testdata/bad.go.txt")
	if len(got) != 12 {
		t.Fatalf("bad fixture: got %d findings, want 12: %+v", len(got), got)
	}
}

// TestGinHErrorBodyRule: every gin.H literal with an "error" key is a finding,
// even when its code is an errcode constant; gin.H without one is fine.
func TestGinHErrorBodyRule(t *testing.T) {
	ginH := 0
	for _, f := range findingsFor(t, "testdata/bad.go.txt") {
		if f.kind == "gin.H error body" {
			ginH++
		}
	}
	if ginH != 5 {
		t.Errorf("bad fixture: got %d gin.H error body findings, want 5", ginH)
	}
	for _, f := range findingsFor(t, "testdata/good.go.txt") {
		if f.kind == "gin.H error body" {
			t.Errorf("good fixture: unexpected gin.H finding at %v", f.pos)
		}
	}
}

func TestCheckErrorCodesGood(t *testing.T) {
	if got := findingsFor(t, "testdata/good.go.txt"); len(got) != 0 {
		t.Fatalf("good fixture: got %d findings, want 0: %+v", len(got), got)
	}
}

func TestSkipFile(t *testing.T) {
	for path, want := range map[string]bool{
		"api/api.go": true, "api/foo_test.go": true, "api/foo.go": false, "README.md": true,
	} {
		if skipFile(path) != want {
			t.Errorf("skipFile(%q) = %v, want %v", path, !want, want)
		}
	}
}
