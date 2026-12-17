package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportOptionalAndLocal(t *testing.T) {
	dir := t.TempDir()
	if p := loadSupportProfile(dir); p != (supportProfile{}) {
		t.Fatal("unconfigured app has a sponsor")
	}
	put(t, dir, "FUNDING.yml", []byte("github: test-misdirected"))
	if p := loadSupportProfile(dir); p != (supportProfile{}) {
		t.Fatal("read an unrelated file")
	}
	file := put(t, dir, filepath.Join(".github", "FUNDING.yml"), []byte("\ufeff# Test only\r\ngithub: \"sample-311\"\r\n"))
	p := loadSupportProfile(dir)
	label, u := p.destination()
	if label != "GitHub Sponsors" || u != "https://github.com/sponsors/sample-311" {
		t.Fatal("wrong provider", label)
	}
	if e := os.WriteFile(file, []byte("ko_fi: 'demo_311'"), 0600); e != nil {
		t.Fatal(e)
	}
	b, newURL := loadSupportProfile(dir).destination()
	if b != "Ko-fi" || newURL != "https://ko-fi.com/demo_311" {
		t.Fatal("unsupported profile", b)
	}
	// A configuration change cannot change the destination already shown.
	if _, url := p.destination(); url != u {
		t.Fatal("displayed page changed")
	}
	if e := os.WriteFile(file, []byte(strings.Repeat(" ", fundingLimit)+"github: abc"), 0600); e != nil {
		t.Fatal(e)
	}
	if p := loadSupportProfile(dir); p != (supportProfile{}) {
		t.Fatal("large input")
	}
}
func TestSupportRequiresConfirmation(t *testing.T) {
	profile := parseSupportProfile([]byte("github: sample-311"))
	const want = "https://github.com/sponsors/sample-311"
	asks, opens := 0, 0
	yes := false
	ask := func(s string) bool {
		asks++
		if !strings.Contains(s, want) || !strings.Contains(s, "optional") {
			t.Fatal("missing consent details")
		}
		return yes
	}
	open := func(url string) bool {
		opens++
		if url != want {
			t.Fatal("unexpected destination")
		}
		return true
	}
	if profile.visit(ask, open) || asks != 1 || opens != 0 {
		t.Fatal("cancel did not stop")
	}
	yes = true
	if !profile.visit(ask, open) || asks != 2 || opens != 1 {
		t.Fatal("missing approval")
	}
	if (supportProfile{}).visit(ask, open) || asks != 2 || opens != 1 {
		t.Fatal("no profile should be inert")
	}
	if profile.visit(ask, func(string) bool { return false }) {
		t.Fatal("failed browser launch claimed success")
	}
}
func TestSupportRejectsBadConfiguration(t *testing.T) {
	for _, line := range []string{"", "# no provider", "github: YOUR-USERNAME", "custom: https://example.org", "github: xyz\nko_fi: abc", "ko_fi: aaa\nko_fi: bbb", "github: unknown/extra", "github: abc?source=file", "ko_fi: foo@bar", "ko_fi: demo;more", "github: https://github.com/sponsors/example", "github: no--name", "github: -name", "github: owner-", "github: [a,b]", "github: null", "ko_fi: 1%2e", "ko_fi: x#test", "github: user\x00data", "github: me" + strings.Repeat("z", 38), "github: x\rko_fi: y", "github: example", "ko_fi: username", "paypal: a", "github: \"sample-311\" # extra"} {
		if a := parseSupportProfile([]byte(line)); a != (supportProfile{}) {
			t.Fatalf("unexpected link for %q", line)
		}
	}
}

//go:embed MANUAL.txt
var embeddedCreditGuide string

func TestCreditMatchesManual(t *testing.T) {
	if !strings.Contains(embeddedCreditGuide, developerCredit) || !strings.Contains(embeddedCreditGuide, "Version "+version) {
		t.Fatal("manual version or attribution")
	}
}
