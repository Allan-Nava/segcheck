package output

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Allan-Nava/segcheck/internal/finding"
)

func TestSummary_IsSmallAndWorstFirst(t *testing.T) {
	res := sample()
	finding.SortWorstFirst(res.Findings)
	b, err := Summary(res, "v9.9.9", SummaryLimit)
	if err != nil {
		t.Fatal(err)
	}
	var s SummaryReport
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	if s.Tool != "segcheck" || s.Version != "v9.9.9" || s.Source != res.Source {
		t.Errorf("header %+v", s)
	}
	if s.Worst != finding.BAD || s.Counts[finding.BAD] != 1 || s.Counts[finding.WARN] != 1 {
		t.Errorf("worst %s, counts %v", s.Worst, s.Counts)
	}
	if len(s.Problems) == 0 || s.Problems[0].Status != finding.BAD || s.Problems[0].Target != "1080p seg 41" {
		t.Errorf("problems %+v", s.Problems)
	}
	for _, p := range s.Problems {
		if p.Status == finding.OK {
			t.Errorf("an OK finding is not a problem: %+v", p)
		}
	}
}

func TestSummary_FitsTheLimitAndSaysWhatItLeftOut(t *testing.T) {
	// Two hundred problems with long messages: far over 4 KiB as they are. The summary must
	// fit, keep the worst, and count the rest, so 15 shown never reads as 15 in all.
	res := finding.Result{Source: "https://cdn.example/master.m3u8"}
	for i := range 200 {
		res.Findings = append(res.Findings, finding.Finding{
			Check: "continuity", Target: fmt.Sprintf("720p seg %d", i), Status: finding.BAD,
			Message: strings.Repeat("a gap that goes on and on ", 20),
		})
	}
	res.Findings[150].Status = finding.ERROR
	finding.SortWorstFirst(res.Findings)
	b, err := Summary(res, "v1", SummaryLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > SummaryLimit {
		t.Fatalf("%d bytes, over the %d limit", len(b), SummaryLimit)
	}
	var s SummaryReport
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Worst != finding.ERROR || s.Problems[0].Status != finding.ERROR {
		t.Errorf("the worst must survive the cut: %s, first %+v", s.Worst, s.Problems[0])
	}
	if s.Omitted == 0 || len(s.Problems)+s.Omitted != 200 {
		t.Errorf("shown %d + omitted %d, want 200", len(s.Problems), s.Omitted)
	}
	if len(s.Problems[0].Message) > summaryMessageMax {
		t.Errorf("message of %d bytes, cap %d", len(s.Problems[0].Message), summaryMessageMax)
	}
}

func TestSummary_ACleanRunHasNoProblems(t *testing.T) {
	res := finding.Result{Source: "u", Findings: []finding.Finding{{Check: "ladder", Target: "720p", Status: finding.OK, Message: "fine"}}}
	b, err := Summary(res, "v1", SummaryLimit)
	if err != nil {
		t.Fatal(err)
	}
	var s SummaryReport
	_ = json.Unmarshal(b, &s)
	if s.Worst != finding.OK || len(s.Problems) != 0 || s.Counts[finding.OK] != 1 {
		t.Errorf("got %+v", s)
	}
}

func TestSummary_CutsAMessageOnACharacter(t *testing.T) {
	// 'è' is two bytes: a cut at a fixed byte count would land inside one and write invalid
	// UTF-8 into a JSON document.
	res := finding.Result{Source: "u", Findings: []finding.Finding{
		{Check: "duration", Target: "720p", Status: finding.WARN, Message: strings.Repeat("è", 300)},
	}}
	b, err := Summary(res, "v1", SummaryLimit)
	if err != nil {
		t.Fatal(err)
	}
	var s SummaryReport
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	m := s.Problems[0].Message
	if !utf8.ValidString(m) || !strings.HasSuffix(m, "…") || len(m) > summaryMessageMax {
		t.Errorf("message %q (%d bytes)", m, len(m))
	}
}

func TestSummary_ALimitTooSmallForTheHeaderIsAnError(t *testing.T) {
	res := finding.Result{Source: strings.Repeat("x", 100), Findings: []finding.Finding{
		{Check: "continuity", Target: "720p", Status: finding.BAD, Message: "gap"},
	}}
	if _, err := Summary(res, "v1", 64); err == nil {
		t.Fatal("a summary that cannot fit must be an error, not a silently empty file")
	}
}
