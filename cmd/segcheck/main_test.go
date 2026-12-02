package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Allan-Nava/segcheck/internal/finding"
	"github.com/Allan-Nava/segcheck/internal/media/mediatest"
	"github.com/Allan-Nava/segcheck/internal/output"
)

// The CLI carries the invariant the README leads with — exit 0 whenever the
// check ran, non-zero only when --exit-on asks for it — and until this file
// existed nothing asserted it. Everything here goes through run(), which is
// main() with the process boundary taken out: argv in, writers in, exit code
// out.

const (
	frameDur  = int64(3600)   // 25fps on the 90kHz clock
	segFrames = 50            // 50 frames = exactly 2s
	segTicks  = int64(180000) // 2s in 90kHz ticks
	// The synthetic segments carry one small PES per frame, so a realistic
	// BANDWIDTH would be over-declared by 50x and the bitrate check would
	// rightly say so.
	syntheticBandwidth = 50_000
)

// origin serves a one-variant HLS stream of count 2s segments. When gapAt is
// positive, that segment and every later one start half a second late, with
// nothing in the manifest declaring it.
func origin(t *testing.T, count, gapAt int) string {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=1280x720,CODECS=\"avc1.640028\"\n720p/index.m3u8\n", syntheticBandwidth)
	})
	mux.HandleFunc("/720p/index.m3u8", func(w http.ResponseWriter, _ *http.Request) {
		var b strings.Builder
		b.WriteString("#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:0\n")
		for i := 0; i < count; i++ {
			fmt.Fprintf(&b, "#EXTINF:2.000,\nseg%d.ts\n", i)
		}
		b.WriteString("#EXT-X-ENDLIST\n")
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte(b.String()))
	})
	for i := 0; i < count; i++ {
		i := i
		mux.HandleFunc(fmt.Sprintf("/720p/seg%d.ts", i), func(w http.ResponseWriter, _ *http.Request) {
			start := int64(i) * segTicks
			if gapAt > 0 && i >= gapAt {
				start += segTicks / 4
			}
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write(mediatest.TSWithSPS(start, frameDur, segFrames, mediatest.SPSFor(1280, 720)))
		})
	}
	return srv.URL + "/master.m3u8"
}

func exec(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestRun_VersionAndHelp(t *testing.T) {
	for _, arg := range []string{"version", "--version", "-v"} {
		code, out, _ := exec(t, arg)
		if code != 0 {
			t.Errorf("%q exited %d, want 0", arg, code)
		}
		if !strings.Contains(out, "segcheck") {
			t.Errorf("%q printed %q, which does not name the tool", arg, out)
		}
	}
	for _, arg := range []string{"help", "--help", "-h"} {
		code, out, _ := exec(t, arg)
		if code != 0 {
			t.Errorf("%q exited %d, want 0", arg, code)
		}
		if !strings.Contains(out, "Usage:") {
			t.Errorf("%q did not print the usage", arg)
		}
	}
}

func TestRun_UsageErrorsExitTwo(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string // a fragment stderr must contain, so the message is useful
	}{
		{"no arguments", nil, "Usage:"},
		{"unknown command", []string{"lint"}, `"lint"`},
		{"check without a URL", []string{"check"}, "needs a manifest URL"},
		{"two URLs", []string{"check", "a", "b"}, "one manifest URL"},
		{"bad --from", []string{"check", "http://x/m.m3u8", "--from", "sideways"}, "--from"},
		{"bad --output", []string{"check", "http://x/m.m3u8", "--output", "yaml"}, "--output"},
		{"bad --exit-on", []string{"check", "http://x/m.m3u8", "--exit-on", "meh"}, "--exit-on"},
		{"negative --segments", []string{"check", "http://x/m.m3u8", "--segments", "-1"}, "--segments"},
		{"malformed --header", []string{"check", "http://x/m.m3u8", "--header", "no-colon"}, "header"},
		{"unknown flag", []string{"check", "http://x/m.m3u8", "--nope"}, "nope"},
		{"negative --watch", []string{"check", "http://x/m.m3u8", "--watch", "-5s"}, "--watch"},
		{"negative --parts", []string{"check", "http://x/m.m3u8", "--parts", "-1"}, "--parts"},
		{"unknown --profile", []string{"check", "http://x/m.m3u8", "--profile", "netflix"}, "--profile"},
		{"negative --clear-lead", []string{"check", "http://x/m.m3u8", "--clear-lead", "-2s"}, "--clear-lead"},
		{"empty --pop", []string{"check", "http://x/m.m3u8", "--pop", "  "}, "--pop"},
		{"zero --stall-tolerance", []string{"check", "http://x/m.m3u8", "--watch", "30s", "--stall-tolerance", "0"}, "--stall-tolerance"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := exec(t, tc.args...)
			if code != 2 {
				t.Errorf("exited %d, want 2 (a usage error is not a finding)", code)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("stderr does not mention %q, so the user cannot tell what is wrong:\n%s", tc.want, stderr)
			}
		})
	}
}

// --watch reaches the analysis. A VOD playlist has no live edge, so the loop
// returns without waiting — which is what makes this assertable in a unit test
// at all, and is also the behaviour an operator who pointed --watch at the wrong
// URL needs to see.
func TestRun_WatchOnVODSaysThereIsNoEdge(t *testing.T) {
	url := origin(t, 4, 0)
	code, stdout, stderr := exec(t, "check", url, "--watch", "30s", "--output", "json", "--no-color")
	if code != 0 {
		t.Fatalf("exited %d, want 0\nstderr: %s", code, stderr)
	}

	var res finding.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("--output json is not parseable: %v\n%s", err, stdout)
	}
	var said bool
	for _, f := range res.Findings {
		if f.Check == "watch" {
			said = true
			if f.Status != finding.OK {
				t.Errorf("watching a VOD playlist reported %s: %s", f.Status, f.Message)
			}
		}
	}
	if !said {
		t.Errorf("--watch produced no watch finding at all:\n%s", stdout)
	}
}

// The headline rule: a check that ran is a success, however bad the findings.
func TestRun_ExitsZeroOnAStreamFullOfDefects(t *testing.T) {
	url := origin(t, 4, 2) // an undeclared half-second gap from segment 2 on
	code, stdout, stderr := exec(t, "check", url, "--output", "json", "--no-color")
	if code != 0 {
		t.Fatalf("exited %d, want 0 — findings are output, not failure\nstderr: %s", code, stderr)
	}

	var res finding.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("--output json is not parseable: %v\n%s", err, stdout)
	}
	if finding.Worst(res.Findings) != finding.BAD {
		t.Fatalf("worst finding is %s, want BAD — the planted gap was not reported", finding.Worst(res.Findings))
	}
}

func TestRun_ExitOnGatesOnTheWorstFinding(t *testing.T) {
	dirty := origin(t, 4, 2)
	clean := origin(t, 4, 0)

	if code, _, _ := exec(t, "check", dirty, "--exit-on", "bad", "--output", "json"); code != 1 {
		t.Errorf("--exit-on bad on a stream with a BAD finding exited %d, want 1", code)
	}
	if code, _, _ := exec(t, "check", clean, "--exit-on", "bad", "--output", "json"); code != 0 {
		t.Errorf("--exit-on bad on a clean stream exited %d, want 0", code)
	}
	// ERROR outranks BAD, so a BAD stream must not trip an ERROR threshold.
	if code, _, _ := exec(t, "check", dirty, "--exit-on", "error", "--output", "json"); code != 0 {
		t.Errorf("--exit-on error on a stream whose worst finding is BAD exited %d, want 0", code)
	}
	// The threshold is case-insensitive, as validate() accepts.
	if code, _, _ := exec(t, "check", dirty, "--exit-on", "BAD", "--output", "json"); code != 1 {
		t.Errorf("--exit-on BAD (upper case) exited %d, want 1", code)
	}
}

// `check <url> --flags` is the order everyone types, and Go's flag package stops
// at the first non-flag argument. If this regresses, every flag after the URL is
// silently ignored — the worst kind of bug, because the run still succeeds.
func TestRun_FlagsAfterTheURLAreHonoured(t *testing.T) {
	url := origin(t, 6, 0)

	_, before, _ := exec(t, "check", "--segments", "2", url, "--output", "json")
	_, after, _ := exec(t, "check", url, "--segments", "2", "--output", "json")

	var b, a finding.Result
	if err := json.Unmarshal([]byte(before), &b); err != nil {
		t.Fatalf("flags before the URL: %v", err)
	}
	if err := json.Unmarshal([]byte(after), &a); err != nil {
		t.Fatalf("flags after the URL: %v", err)
	}
	if a.Segments != 2 {
		t.Errorf("--segments after the URL sampled %d segments, want 2: the flag was ignored", a.Segments)
	}
	if a.Segments != b.Segments {
		t.Errorf("flag order changed the result: %d segments before the URL, %d after", b.Segments, a.Segments)
	}
}

func TestRun_OutputFormats(t *testing.T) {
	url := origin(t, 3, 0)

	_, jsonOut, _ := exec(t, "check", url, "--output", "json")
	if !strings.HasPrefix(strings.TrimSpace(jsonOut), "{") {
		t.Errorf("--output json did not produce an object: %.60q", jsonOut)
	}

	_, mdOut, _ := exec(t, "check", url, "--output", "markdown")
	if !strings.Contains(mdOut, "# segcheck") || !strings.Contains(mdOut, "| Status |") {
		t.Errorf("--output markdown is not the report shape:\n%.200s", mdOut)
	}

	// The metrics formats go to a timer, not to a person: a textfile collector
	// or an OTLP ingest. Both are never coloured and both have to carry the run
	// itself, or a dashboard cannot tell a healthy stream from a dead cron job.
	_, promOut, _ := exec(t, "check", url, "--output", "prometheus")
	if !strings.Contains(promOut, "# TYPE segcheck_up gauge") {
		t.Errorf("--output prometheus is not the exposition format:\n%.300s", promOut)
	}
	if !strings.Contains(promOut, `stream="`+url+`"`) {
		t.Errorf("--output prometheus does not label the stream it checked:\n%.300s", promOut)
	}
	if strings.Contains(promOut, "\x1b[") {
		t.Errorf("--output prometheus emitted ANSI escapes")
	}

	_, otlpOut, _ := exec(t, "check", url, "--output", "otlp")
	if !strings.HasPrefix(strings.TrimSpace(otlpOut), `{"resourceMetrics"`) {
		t.Errorf("--output otlp is not an ExportMetricsServiceRequest: %.80q", otlpOut)
	}

	_, textOut, _ := exec(t, "check", url, "--no-color")
	if strings.Contains(textOut, "\x1b[") {
		t.Errorf("--no-color still emitted ANSI escapes")
	}
	if !strings.Contains(textOut, "continuity") {
		t.Errorf("text output does not name the checks that ran:\n%.200s", textOut)
	}
}

// A rendered report is never coloured when it is going somewhere other than a
// terminal — JSON and markdown get piped into incident docs.
func TestUseColor_HonoursNoColorAndTheEnvironment(t *testing.T) {
	if useColor(true) {
		t.Error("--no-color did not disable colour")
	}
	t.Setenv("NO_COLOR", "1")
	if useColor(false) {
		t.Error("NO_COLOR is set and colour was still enabled")
	}
}

// SC-22: the content key is given by name, never by value. A key in argv lands in
// shell history, in the process list and in every CI log that echoes its own
// invocation — and unlike a password it cannot be rotated without re-encrypting the
// content.
func TestResolveKeyMaterial(t *testing.T) {
	raw := bytes.Repeat([]byte{0x2A}, 16)
	dir := t.TempDir()

	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Sixteen raw bytes, and the same key written as hex the way a key server hands
	// it out — with and without a prefix, and with the trailing newline a file that
	// came out of a shell will carry.
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"raw", raw},
		{"hex", []byte("2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a")},
		{"hex with a prefix", []byte("0x2A2A2A2A2A2A2A2A2A2A2A2A2A2A2A2A")},
		{"hex with a newline", []byte("2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a\n")},
	} {
		t.Run("file/"+tc.name, func(t *testing.T) {
			got, err := resolveKeyMaterial(write(tc.name, tc.body), "")
			if err != nil {
				t.Fatalf("resolveKeyMaterial: %v", err)
			}
			if !bytes.Equal(got, raw) {
				t.Errorf("key = %x, want %x", got, raw)
			}
		})
	}

	t.Setenv("SEGCHECK_TEST_KEY", "2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a")
	if got, err := resolveKeyMaterial("", "SEGCHECK_TEST_KEY"); err != nil || !bytes.Equal(got, raw) {
		t.Errorf("from the environment: %x/%v", got, err)
	}

	// Neither given is not an error: most runs are of unencrypted streams.
	if got, err := resolveKeyMaterial("", ""); err != nil || got != nil {
		t.Errorf("with neither flag: %x/%v", got, err)
	}

	for _, tc := range []struct {
		name      string
		file, env string
	}{
		{"both flags", write("both", raw), "SEGCHECK_TEST_KEY"},
		{"a file that is not there", filepath.Join(dir, "absent"), ""},
		{"an unset variable", "", "SEGCHECK_TEST_KEY_ABSENT"},
		{"a file of the wrong length", write("short", []byte("abc")), ""},
		{"32 characters that are not hex", write("nothex", []byte(strings.Repeat("z", 32))), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveKeyMaterial(tc.file, tc.env)
			if err == nil {
				t.Fatal("accepted something that is not a key")
			}
			// The message must never quote the material it rejected: one that echoed
			// the key would put it in the very logs these flags exist to keep it out of.
			for _, secret := range []string{"2a2a", "2A2A", string(raw)} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error quotes the key material: %v", err)
				}
			}
		})
	}
}

// A key that cannot be read is a usage error, and the message must not quote what it
// tried to read.
func TestRun_UnreadableKeyIsAUsageError(t *testing.T) {
	var stdout, stderr strings.Builder
	code := run([]string{"check", "https://example.test/master.m3u8", "--key-file", "/nonexistent/key.bin"}, &stdout, &stderr)
	if code != 2 {
		t.Errorf("exit code = %d, want 2 for a usage error", code)
	}
	if !strings.Contains(stderr.String(), "--key-file") {
		t.Errorf("stderr does not name the flag: %q", stderr.String())
	}
}

// --pop is repeatable and keeps the order it was given, so a finding names the
// edge the operator named.
func TestPOPFlag(t *testing.T) {
	var p popFlag
	if err := p.Set(" 203.0.113.7 "); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := p.Set("edge.example:8443"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if len(p) != 2 || p[0] != "203.0.113.7" || p[1] != "edge.example:8443" {
		t.Errorf("popFlag = %v, want both in order and trimmed", p)
	}
	if err := p.Set("   "); err == nil {
		t.Error("an empty --pop was accepted")
	}
	if p.String() != "" {
		t.Errorf("String() = %q, want empty: it exists only to satisfy flag.Value", p.String())
	}
}

// ---------- Slack (SC-28) ----------

// Without a webhook configured, `--output slack` is a renderer like every other
// one: the payload goes to stdout, where it can be inspected or piped.
func TestRun_OutputSlackPrintsThePayloadWhenNoWebhookIsSet(t *testing.T) {
	t.Setenv(slackWebhookEnv, "")
	code, out, errOut := exec(t, "check", origin(t, 4, 0), "--output", "slack", "--segments", "1")

	if code != 0 {
		t.Fatalf("exit %d, want 0: %s", code, errOut)
	}
	var payload struct {
		Blocks []map[string]any `json:"blocks"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("stdout is not the Block Kit payload (%v):\n%s", err, out)
	}
	if len(payload.Blocks) == 0 {
		t.Error("the payload carries no blocks")
	}
}

// With one configured, segcheck delivers it. The URL is a credential and is
// never a flag, so the environment is the only way in.
func TestRun_OutputSlackPostsToTheWebhookFromTheEnvironment(t *testing.T) {
	var gotBody, gotType, gotAgent string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody, gotType, gotAgent = string(b), r.Header.Get("Content-Type"), r.Header.Get("User-Agent")
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(hook.Close)
	t.Setenv(slackWebhookEnv, hook.URL)

	code, out, errOut := exec(t, "check", origin(t, 4, 0), "--output", "slack", "--segments", "1")

	if code != 0 {
		t.Fatalf("exit %d, want 0: %s", code, errOut)
	}
	if gotType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotType)
	}
	if !strings.Contains(gotAgent, "segcheck/") {
		t.Errorf("User-Agent = %q, want it to identify segcheck", gotAgent)
	}
	if !strings.Contains(gotBody, "\"blocks\"") {
		t.Errorf("the webhook did not receive a Block Kit payload:\n%s", gotBody)
	}
	// The payload went to Slack, so stdout says what happened rather than
	// repeating it: a CI log holding the whole message twice is noise.
	if strings.Contains(out, "\"blocks\"") {
		t.Errorf("the payload was printed as well as posted:\n%s", out)
	}
	if !strings.Contains(out, "Slack") {
		t.Errorf("stdout does not say the report was delivered:\n%s", out)
	}
}

// A webhook that rejects the payload means the report never arrived, which is
// segcheck failing to do what it was told rather than a finding about the
// stream — so it exits non-zero and says what Slack said. What it must never
// print is the URL: that is the credential, and stderr is a CI log.
func TestRun_AFailedSlackPostIsReportedWithoutEchoingTheURL(t *testing.T) {
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("invalid_payload"))
	}))
	t.Cleanup(hook.Close)
	t.Setenv(slackWebhookEnv, hook.URL+"/services/T000/B000/xoxb-secret")

	code, _, errOut := exec(t, "check", origin(t, 4, 0), "--output", "slack", "--segments", "1")

	if code == 0 {
		t.Error("a rejected webhook exited 0: nothing says the report never arrived")
	}
	if !strings.Contains(errOut, "invalid_payload") {
		t.Errorf("stderr does not carry what Slack said:\n%s", errOut)
	}
	if strings.Contains(errOut, "xoxb-secret") {
		t.Errorf("the webhook URL was echoed into stderr:\n%s", errOut)
	}
}

// A webhook that is not a URL at all is a configuration mistake, and the message
// has to name the variable to look at without printing what is in it.
func TestRun_AnUnusableSlackWebhookNamesTheVariableNotTheValue(t *testing.T) {
	t.Setenv(slackWebhookEnv, "http://\x7f-secret-control-char/")

	code, _, errOut := exec(t, "check", origin(t, 4, 0), "--output", "slack", "--segments", "1")

	if code == 0 {
		t.Error("an unusable webhook exited 0")
	}
	if !strings.Contains(errOut, slackWebhookEnv) {
		t.Errorf("stderr does not name the variable to fix:\n%s", errOut)
	}
	if strings.Contains(errOut, "secret-control-char") {
		t.Errorf("the value was echoed into stderr:\n%s", errOut)
	}
}

// Nothing listening. The report never arrived, so it exits non-zero and says
// why — with the transport's reason, not the URL in front of it.
func TestRun_ASlackPostThatNeverCompletesIsReported(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := dead.URL
	dead.Close()
	t.Setenv(slackWebhookEnv, url+"/services/T000/B000/xoxb-secret")

	code, _, errOut := exec(t, "check", origin(t, 4, 0), "--output", "slack", "--segments", "1")

	if code == 0 {
		t.Error("a webhook nothing answered exited 0")
	}
	if !strings.Contains(errOut, "did not complete") {
		t.Errorf("stderr does not say the request failed:\n%s", errOut)
	}
	if strings.Contains(errOut, "xoxb-secret") {
		t.Errorf("the webhook URL was echoed into stderr:\n%s", errOut)
	}
}

// transportReason exists to strip the URL a *url.Error prints. Both arms matter:
// the wrapped case is what actually happens, and the bare case is what keeps a
// future error type from returning nothing.
func TestTransportReason(t *testing.T) {
	inner := errors.New("connect: connection refused")
	wrapped := &url.Error{Op: "Post", URL: "https://hooks.slack.com/services/T/B/xoxb-secret", Err: inner}
	if got := transportReason(wrapped); got != inner.Error() {
		t.Errorf("transportReason(url.Error) = %q, want %q", got, inner.Error())
	}
	if got := transportReason(wrapped); strings.Contains(got, "xoxb-secret") {
		t.Errorf("the URL survived into the reason: %q", got)
	}
	if got := transportReason(inner); got != inner.Error() {
		t.Errorf("transportReason(plain) = %q, want it unchanged", got)
	}
	// A *url.Error with nothing wrapped falls through to the whole message
	// rather than to an empty string.
	empty := &url.Error{Op: "Post", URL: "https://hooks.slack.com/x"}
	if got := transportReason(empty); got == "" {
		t.Error("a url.Error with no inner error produced an empty reason")
	}
}

// ---------- --baseline (SC-41) ----------

// The gate the item is for: save a run, break the stream, and the second run
// says what changed rather than only what is wrong.
func TestRun_BaselineReportsWhatChanged(t *testing.T) {
	clean := origin(t, 4, 0)
	dir := t.TempDir()
	saved := filepath.Join(dir, "baseline.json")

	code, out, errOut := exec(t, "check", clean, "--output", "json", "--segments", "4")
	if code != 0 {
		t.Fatalf("the baseline run exited %d: %s", code, errOut)
	}
	if err := os.WriteFile(saved, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}

	// The same origin, now with an undeclared gap from segment 2 on.
	dirty := origin(t, 4, 2)
	code, out, errOut = exec(t, "check", dirty, "--segments", "4", "--baseline", saved)
	if code != 0 {
		t.Fatalf("exit %d, want 0 without --exit-on: %s", code, errOut)
	}
	if !strings.Contains(out, "baseline") {
		t.Fatalf("no baseline finding in the report:\n%s", out)
	}
	if !strings.Contains(out, "continuity") {
		t.Errorf("the diff does not name the check that regressed:\n%s", out)
	}
}

// Comparing a run against itself must say nothing, or every scheduled job grows
// a permanent baseline finding and stops meaning anything.
func TestRun_BaselineAgainstAnIdenticalRunIsQuiet(t *testing.T) {
	url := origin(t, 4, 0)
	dir := t.TempDir()
	saved := filepath.Join(dir, "baseline.json")

	_, out, _ := exec(t, "check", url, "--output", "json", "--segments", "4")
	if err := os.WriteFile(saved, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}

	_, out, _ = exec(t, "check", url, "--segments", "4", "--baseline", saved)
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, " baseline ") {
			t.Errorf("an unchanged run produced a baseline finding: %q", line)
		}
	}
}

// The whole value of merging the diff into the findings: --exit-on gates on a
// regression without needing to know it came from a comparison.
func TestRun_BaselineRegressionCanGateTheBuild(t *testing.T) {
	dir := t.TempDir()
	saved := filepath.Join(dir, "baseline.json")

	_, out, _ := exec(t, "check", origin(t, 4, 0), "--output", "json", "--segments", "4")
	if err := os.WriteFile(saved, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, _ := exec(t, "check", origin(t, 4, 2), "--segments", "4", "--baseline", saved, "--exit-on", "bad")
	if code == 0 {
		t.Error("a regression against the baseline did not gate the build")
	}
}

// A baseline that cannot be read is a usage error, not a finding: proceeding
// would compare against an empty run and report every check as newly appeared,
// which is a wall of noise that looks like the stream changed completely.
func TestRun_AnUnreadableBaselineIsAUsageError(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "not-json.txt")
	if err := os.WriteFile(bad, []byte("🟢 OK ladder master\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := exec(t, "check", origin(t, 4, 0), "--segments", "1", "--baseline", bad)
	if code == 0 {
		t.Error("an unreadable baseline exited 0")
	}
	if !strings.Contains(errOut, "--baseline") {
		t.Errorf("stderr does not name the flag to fix:\n%s", errOut)
	}

	code, _, errOut = exec(t, "check", origin(t, 4, 0), "--segments", "1", "--baseline", filepath.Join(dir, "absent.json"))
	if code == 0 {
		t.Error("a missing baseline file exited 0")
	}
	if !strings.Contains(errOut, "--baseline") {
		t.Errorf("stderr does not name the flag to fix:\n%s", errOut)
	}
}

// ---------- --summary-file (SC-107) ----------

// The verdict for whatever runs segcheck in a Pod: the file is the termination message, read
// back from the Pod's status. It comes on top of the normal output, whatever its format.
func TestRun_SummaryFileHoldsTheVerdict(t *testing.T) {
	dirty := origin(t, 4, 2)
	path := filepath.Join(t.TempDir(), "termination-log")
	code, out, errOut := exec(t, "check", dirty, "--segments", "4", "--output", "markdown", "--summary-file", path)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "|") {
		t.Errorf("the chosen output is still written: %q", out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > output.SummaryLimit {
		t.Errorf("%d bytes, over %d", len(b), output.SummaryLimit)
	}
	var s output.SummaryReport
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	if s.Worst != finding.BAD || len(s.Problems) == 0 || s.Problems[0].Status != finding.BAD {
		t.Errorf("the planted gap must be the verdict: %+v", s)
	}
}

// Asked to write the verdict and unable to: segcheck failed to do what it was told.
func TestRun_AnUnwritableSummaryFileExitsOne(t *testing.T) {
	clean := origin(t, 4, 0)
	code, _, errOut := exec(t, "check", clean, "--segments", "4", "--summary-file", filepath.Join(t.TempDir(), "no", "such", "dir"))
	if code != 1 || !strings.Contains(errOut, "--summary-file") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}
