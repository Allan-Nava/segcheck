package output

import (
	"encoding/json"
	"fmt"

	"github.com/Allan-Nava/segcheck/internal/finding"
)

// SummaryLimit is the size --summary-file stays under: 4096 bytes, what Kubernetes keeps of a
// container's termination message. A Pod that runs segcheck with
// `--summary-file /dev/termination-log` hands its verdict to whatever watches the Pod — an
// operator reads it from the Pod's status — with no log access and no write to the API (SC-107).
const SummaryLimit = 4096

// summaryMessageMax caps one problem's message in the summary, so a single long message cannot
// push every other problem out.
const summaryMessageMax = 200

// SummaryReport is what --summary-file writes: the verdict of a run, small enough for a
// termination message. The full detail stays in --output json.
type SummaryReport struct {
	Tool     string                 `json:"tool"`
	Version  string                 `json:"version"`
	Source   string                 `json:"source"`
	Worst    finding.Status         `json:"worst"`
	Counts   map[finding.Status]int `json:"counts"`
	Segments int                    `json:"segments"`
	// Problems are the findings above OK, worst first, as many as fit.
	Problems []SummaryProblem `json:"problems"`
	// Omitted counts the problems that did not fit, so a cut list never reads as the whole.
	Omitted int `json:"omitted,omitempty"`
}

// SummaryProblem is one finding above OK, in the few fields a status line needs.
type SummaryProblem struct {
	Check   string         `json:"check"`
	Target  string         `json:"target"`
	Status  finding.Status `json:"status"`
	Message string         `json:"message"`
}

// Summary renders the run as a SummaryReport of at most limit bytes. The findings are taken in
// the order they come, which every caller has already made worst first; problems are dropped
// from the end until the document fits.
func Summary(res finding.Result, version string, limit int) ([]byte, error) {
	s := SummaryReport{
		Tool: "segcheck", Version: version, Source: res.Source,
		Worst: finding.Worst(res.Findings), Counts: finding.Summarize(res.Findings),
		Segments: res.Segments, Problems: []SummaryProblem{},
	}
	for _, f := range res.Findings {
		if f.Status == finding.OK {
			continue
		}
		msg := f.Message
		if len(msg) > summaryMessageMax {
			msg = truncateUTF8(msg, summaryMessageMax-len("…")) + "…"
		}
		s.Problems = append(s.Problems, SummaryProblem{Check: f.Check, Target: f.Target, Status: f.Status, Message: msg})
	}
	total := len(s.Problems)
	for {
		s.Omitted = total - len(s.Problems)
		// Marshal cannot fail here: strings, ints and a map with string keys.
		b, _ := json.Marshal(s)
		if len(b) <= limit {
			return b, nil
		}
		if len(s.Problems) == 0 {
			return nil, fmt.Errorf("the summary is %d bytes without any problem listed, over the %d limit", len(b), limit)
		}
		s.Problems = s.Problems[:len(s.Problems)-1]
	}
}

// truncateUTF8 cuts s, longer than n bytes, to at most n without splitting a character.
func truncateUTF8(s string, n int) string {
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
