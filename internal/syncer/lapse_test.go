package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"subsyncd/internal/domain"
)

const testSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

func TestParseReportAcceptsDocumentedSolidResult(t *testing.T) {
	payload := fixture(t, "solid.json")
	result, err := parseReport(payload)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != "solid" || result.Mode != "auto/shifted" || result.OffsetMS != 22 || result.Splits != 0 {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseReportAcceptsVersion230Report(t *testing.T) {
	result, err := parseReport(fixture(t, "solid-v2.3.json"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != "solid" || result.OffsetMS != 22 || result.Splits != 0 {
		t.Fatalf("result = %#v", result)
	}
}

// LAPSE 2.5 reports a dry run as not written and can name the
// auto/drifting+recut mode.
func TestParseReportAcceptsVersion251DryRun(t *testing.T) {
	result, err := parseReport(fixture(t, "solid-dry-run-v2.5.1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != "solid" || result.Mode != "auto/drifting+recut" || result.Parts != 2 || result.Splits != 1 {
		t.Fatalf("result = %#v", result)
	}
}

// A real LAPSE 2.6.0 dry run (a 15-cue clip shifted by 2.5 s): the report
// shape is unchanged from 2.5.1.
func TestParseReportAcceptsVersion260DryRun(t *testing.T) {
	result, err := parseReport(fixture(t, "solid-dry-run-v2.6.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != "solid" || result.Mode != "auto/shifted" || result.OffsetMS != -2642 || result.Parts != 1 || result.Splits != 0 {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseReportRejectsMalformedOrUnsafeResults(t *testing.T) {
	tests := []struct {
		name    string
		payload string
	}{
		{"truncated", `{"mode":"auto/shifted"`},
		{"trailing document", string(fixture(t, "solid.json")) + `{}`},
		{"unknown field", strings.Replace(string(fixture(t, "solid.json")), `"splits":[]`, `"splits":[],"surprise":true`, 1)},
		{"unknown verdict", strings.Replace(string(fixture(t, "solid.json")), `"solid"`, `"forced"`, 1)},
		{"nonfinite", strings.Replace(string(fixture(t, "solid.json")), `"ratio":1`, `"ratio":1e999`, 1)},
		{"confidence above one", strings.Replace(string(fixture(t, "solid.json")), `"confidence":0.455`, `"confidence":1.1`, 1)},
		{"missing snapped", strings.Replace(string(fixture(t, "solid.json")), `"snapped":0,`, ``, 1)},
		{"negative snapped", strings.Replace(string(fixture(t, "solid.json")), `"snapped":0`, `"snapped":-1`, 1)},
		{"snapped above cues", strings.Replace(string(fixture(t, "solid.json")), `"snapped":0`, `"snapped":1579`, 1)},
		{"parts mismatch", strings.Replace(string(fixture(t, "solid.json")), `"parts":1`, `"parts":2`, 1)},
		{"offsets count mismatch", strings.Replace(string(fixture(t, "solid-v2.3.json")), `"offsets":[22]`, `"offsets":[22,30]`, 1)},
		{"empty offsets", strings.Replace(string(fixture(t, "solid-v2.3.json")), `"offsets":[22]`, `"offsets":[]`, 1)},
		{"shift mode", strings.Replace(string(fixture(t, "solid-v2.3.json")), `"auto/shifted"`, `"shift"`, 1)},
		{"unknown field in v2.3 report", strings.Replace(string(fixture(t, "solid-v2.3.json")), `"offsets":[22]`, `"offsets":[22],"surprise":true`, 1)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseReport([]byte(test.payload)); err == nil {
				t.Fatal("parseReport() error = nil")
			}
		})
	}
}

// Splits must ascend and stay below "cues" (1578 in solid.json), and each
// refusal must come from the split check itself, not an earlier one.
func TestParseReportRefusesSplitsOutsideTheCues(t *testing.T) {
	for _, test := range []struct {
		name, parts, splits string
	}{
		{"unordered split", "3", "[10,9]"},
		{"split at cues", "2", "[1578]"},
		{"split past cues", "2", "[1579]"},
		{"split at zero", "2", "[0]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload := strings.Replace(strings.Replace(string(fixture(t, "solid.json")), `"parts":1`, `"parts":`+test.parts, 1), `"splits":[]`, `"splits":`+test.splits, 1)
			_, err := parseReport([]byte(payload))
			var check *reportCheckError
			if !errors.As(err, &check) || check.message != "LAPSE JSON contains invalid split positions" {
				t.Fatalf("parseReport() error = %v, want the split check", err)
			}
		})
	}
}

func TestAnalyzeUsesSafeFlagsAndRequiresSolidVerdict(t *testing.T) {
	media, subtitle := testFiles(t)
	var commands []Command
	runner := runnerFunc(func(_ context.Context, command Command) (Execution, error) {
		commands = append(commands, command)
		return Execution{Stdout: fixture(t, "solid.json"), ExitCode: 0}, nil
	})
	lapse := newTestLapse(t, runner, filepath.Dir(media))
	result, err := lapse.Analyze(context.Background(), media, subtitle)
	if err != nil || result.Verdict != "solid" {
		t.Fatalf("Analyze() = %#v, %v", result, err)
	}
	if len(commands) != 1 {
		t.Fatalf("commands = %#v", commands)
	}
	wantTail := []string{"--dry-run", "--json", "--strict", "--no-sidecar"}
	if len(commands[0].Args) != 6 || commands[0].Args[0] != media || commands[0].Args[1] == subtitle || !slices.Equal(commands[0].Args[2:], wantTail) {
		t.Fatalf("args = %#v", commands[0].Args)
	}
	if !strings.HasPrefix(commands[0].Args[1], commands[0].Dir+string(filepath.Separator)) {
		t.Fatalf("analysis subtitle %q is outside workspace %q", commands[0].Args[1], commands[0].Dir)
	}
	if _, err := os.Stat(subtitle + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("analysis touched input: %v", err)
	}

	runner = runnerFunc(func(_ context.Context, _ Command) (Execution, error) {
		return Execution{Stdout: fixture(t, "unsure.json"), ExitCode: 2}, nil
	})
	lapse = newTestLapse(t, runner, filepath.Dir(media))
	_, err = lapse.Analyze(context.Background(), media, subtitle)
	var verdictErr *VerdictError
	if !errors.As(err, &verdictErr) || verdictErr.Verdict != "unsure" {
		t.Fatalf("weak Analyze() error = %T %v", err, err)
	}
}

func TestAnalyzeAcceptsAnUnchangedDryRun(t *testing.T) {
	media, subtitle := testFiles(t)
	// A dry run of an already synchronized subtitle. LAPSE 2.3 reports it
	// written and unchanged; LAPSE 2.5 reports a dry run as not written.
	for _, test := range []struct{ name, from, to string }{
		{"v2.3", `"unchanged":false`, `"unchanged":true`},
		{"v2.5.1", `"written":true,"unchanged":false`, `"written":false,"unchanged":true`},
	} {
		t.Run(test.name, func(t *testing.T) {
			payload := strings.Replace(string(fixture(t, "solid-v2.3.json")), test.from, test.to, 1)
			lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
				return Execution{Stdout: []byte(payload), ExitCode: 0}, nil
			}), filepath.Dir(media))
			result, err := lapse.Analyze(context.Background(), media, subtitle)
			if err != nil || result.Verdict != "solid" {
				t.Fatalf("Analyze() = %#v, %v", result, err)
			}
		})
	}
}

// The written flag of a dry run differs between LAPSE versions, so Analyze
// checks the workspace itself: only the untouched copy may remain.
func TestAnalyzeRefusesADryRunThatWrote(t *testing.T) {
	media, subtitle := testFiles(t)
	for _, test := range []struct {
		name  string
		write func(t *testing.T, command Command)
	}{
		{"changed input", func(t *testing.T, command Command) {
			if err := os.WriteFile(command.Args[1], []byte(testSRT+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"removed input", func(t *testing.T, command Command) {
			if err := os.Remove(command.Args[1]); err != nil {
				t.Fatal(err)
			}
		}},
		{"sidecar", func(t *testing.T, command Command) {
			if err := os.WriteFile(filepath.Join(command.Dir, "candidate.lapse-unsure.srt"), []byte(testSRT), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			lapse := newTestLapse(t, runnerFunc(func(_ context.Context, command Command) (Execution, error) {
				test.write(t, command)
				return Execution{Stdout: fixture(t, "solid-dry-run-v2.5.1.json"), ExitCode: 0}, nil
			}), filepath.Dir(media))
			if _, err := lapse.Analyze(context.Background(), media, subtitle); err == nil || !strings.Contains(err.Error(), "dry run") {
				t.Fatalf("Analyze() error = %v, want a dry-run write refusal", err)
			}
		})
	}
}

func TestAnalyzeAcceptsAVersion251DryRun(t *testing.T) {
	media, subtitle := testFiles(t)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: fixture(t, "solid-dry-run-v2.5.1.json"), ExitCode: 0}, nil
	}), filepath.Dir(media))
	result, err := lapse.Analyze(context.Background(), media, subtitle)
	if err != nil || result.Verdict != "solid" || result.Mode != "auto/drifting+recut" {
		t.Fatalf("Analyze() = %#v, %v", result, err)
	}
}

func TestAnalyzeCandidateBypassesLapseForExactHash(t *testing.T) {
	calls := 0
	lapse := newTestLapse(t, runnerFunc(func(_ context.Context, _ Command) (Execution, error) {
		calls++
		return Execution{}, errors.New("should not run")
	}), t.TempDir())
	result, err := lapse.AnalyzeCandidate(context.Background(), domain.Candidate{ExactHash: true}, "/media/movie.mkv", "/cache/subtitle.srt")
	if err != nil || result.Verdict != "exact_hash" || calls != 0 {
		t.Fatalf("AnalyzeCandidate() = %#v, %v, calls=%d", result, err, calls)
	}
	result, err = lapse.SynchronizeCandidate(context.Background(), domain.Candidate{ExactHash: true}, "/media/movie.mkv", "/cache/subtitle.srt", "/work/output.srt")
	if err != nil || result.Verdict != "exact_hash" || calls != 0 {
		t.Fatalf("SynchronizeCandidate() = %#v, %v, calls=%d", result, err, calls)
	}
}

func TestLapseReportsItsVersionAndRejectionBaseline(t *testing.T) {
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{}, nil
	}), t.TempDir())
	if got := lapse.CompatibilityVersion(); got != "2.6.0" {
		t.Fatalf("CompatibilityVersion() = %q, want 2.6.0", got)
	}
	if got := lapse.RejectionBaseline(); got != "2.6.0" {
		t.Fatalf("RejectionBaseline() = %q, want 2.6.0", got)
	}
}

// Every LAPSE bump must record a keep-or-move decision for the rejection
// baseline; forgetting it would keep stale rejections silently.
func TestRejectionBaselineWasReviewedForThisLAPSE(t *testing.T) {
	if RejectionBaselineReviewedFor != CompatibilityVersion {
		t.Fatalf("RejectionBaselineReviewedFor = %q, CompatibilityVersion = %q: decide whether LAPSE %s moves RejectionBaseline (see docs/development/providers/lapse.md#upgrading-lapse), then set RejectionBaselineReviewedFor to %q", RejectionBaselineReviewedFor, CompatibilityVersion, CompatibilityVersion, CompatibilityVersion)
	}
}

func TestDockerfilesPinCompatibilityVersion(t *testing.T) {
	for _, name := range []string{"Dockerfile", "Dockerfile.release"} {
		payload, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		pins := regexp.MustCompile(`(?m)^ARG LAPSE_VERSION=(\S+)$`).FindAllStringSubmatch(string(payload), -1)
		if len(pins) == 0 {
			t.Fatalf("%s has no ARG LAPSE_VERSION", name)
		}
		for _, pin := range pins {
			if pin[1] != CompatibilityVersion {
				t.Errorf("%s pins LAPSE %s, CompatibilityVersion is %s", name, pin[1], CompatibilityVersion)
			}
		}
	}
}

func TestAnalyzeRejectsTimeoutNonzeroAndTruncatedOutput(t *testing.T) {
	media, subtitle := testFiles(t)
	tests := []struct {
		name      string
		execution Execution
		runErr    error
		wantIs    error
	}{
		{"timeout", Execution{}, context.DeadlineExceeded, context.DeadlineExceeded},
		{"nonzero", Execution{Stderr: []byte("decoder failed"), ExitCode: 1}, nil, nil},
		{"truncated JSON", Execution{Stdout: fixture(t, "solid.json"), StdoutTruncated: true}, nil, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lapse := newTestLapse(t, runnerFunc(func(_ context.Context, _ Command) (Execution, error) {
				return test.execution, test.runErr
			}), filepath.Dir(media))
			_, err := lapse.Analyze(context.Background(), media, subtitle)
			if err == nil || test.wantIs != nil && !errors.Is(err, test.wantIs) {
				t.Fatalf("Analyze() error = %T %v", err, err)
			}
		})
	}
}

func TestSynchronizeClassifiesUndecodableNonzeroExit(t *testing.T) {
	media, subtitle := testFiles(t)
	const stdoutToken = "private stdout fixture /private/path/token"
	const stderrToken = "private stderr fixture /private/path/token"
	tests := []struct {
		name        string
		exitCode    int
		stdout      []byte
		stderr      []byte
		stdoutEmpty bool
		stderrEmpty bool
	}{
		{name: "empty buffers", exitCode: 2, stdoutEmpty: true, stderrEmpty: true},
		{name: "stdout only", exitCode: 2, stdout: []byte(stdoutToken), stderrEmpty: true},
		{name: "stderr only", exitCode: 2, stdoutEmpty: true, stderr: []byte(stderrToken)},
		{name: "another nonzero exit", exitCode: 17, stdoutEmpty: true, stderrEmpty: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
				return Execution{ExitCode: test.exitCode, Stdout: test.stdout, Stderr: test.stderr}, nil
			}), filepath.Dir(media))
			_, err := lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
			var processExit *ProcessExitError
			if !errors.As(err, &processExit) {
				t.Fatalf("Synchronize() error = %T %v, want ProcessExitError", err, err)
			}
			if processExit.ExitCode != test.exitCode || processExit.StdoutEmpty != test.stdoutEmpty || processExit.StderrEmpty != test.stderrEmpty {
				t.Fatalf("ProcessExitError = %#v", processExit)
			}
			if message := processExit.Error(); strings.Contains(message, stdoutToken) || strings.Contains(message, stderrToken) || strings.Contains(message, media) || strings.Contains(message, subtitle) {
				t.Fatalf("ProcessExitError leaked private data: %q", message)
			}
			if test.stdoutEmpty && (processExit.Report != "" || processExit.Error() != fmt.Sprintf("LAPSE exited with code %d", test.exitCode)) {
				t.Fatalf("ProcessExitError without a report = %#v, %q", processExit, processExit.Error())
			}
			if !strings.Contains(processExit.Error(), fmt.Sprintf("%d", test.exitCode)) {
				t.Fatalf("ProcessExitError = %q, want exit code", processExit.Error())
			}
		})
	}
}

func TestSynchronizeRequiresSolidReportAndValidatedOutput(t *testing.T) {
	media, subtitle := testFiles(t)
	output := filepath.Join(t.TempDir(), "synced.srt")
	runner := runnerFunc(func(_ context.Context, command Command) (Execution, error) {
		wantTail := []string{"--output", output, "--no-backup", "--json", "--strict", "--no-sidecar"}
		if len(command.Args) != 8 || command.Args[0] != media || command.Args[1] != subtitle || !slices.Equal(command.Args[2:], wantTail) {
			t.Fatalf("args = %#v", command.Args)
		}
		if err := os.WriteFile(output, []byte(testSRT), 0o600); err != nil {
			t.Fatal(err)
		}
		return Execution{Stdout: reportJSON(t, "solid", output, true), ExitCode: 0}, nil
	})
	lapse := newTestLapse(t, runner, filepath.Dir(media))
	result, err := lapse.Synchronize(context.Background(), media, subtitle, output)
	if err != nil || result.Verdict != "solid" {
		t.Fatalf("Synchronize() = %#v, %v", result, err)
	}

	// json.Marshal sorts the keys, so "written" comes last.
	unchanged := bytes.Replace(reportJSON(t, "solid", output, true), []byte(`"written":true`), []byte(`"unchanged":true,"written":true`), 1)
	unchangedUnwritten := bytes.Replace(reportJSON(t, "solid", output, false), []byte(`"written":false`), []byte(`"unchanged":true,"written":false`), 1)
	for _, test := range []struct {
		name   string
		write  string
		stdout []byte
		exit   int
	}{
		{"missing output", "", reportJSON(t, "solid", output, true), 0},
		{"reported unchanged", testSRT, unchanged, 0},
		{"reported unchanged and unwritten", testSRT, unchangedUnwritten, 0},
		{"invalid output", "not a subtitle", reportJSON(t, "solid", output, true), 0},
		{"reported unwritten", testSRT, reportJSON(t, "solid", output, false), 0},
		{"wrong reported path", testSRT, reportJSON(t, "solid", output+".other", true), 0},
		{"weak verdict", "", fixture(t, "nothing.json"), 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "synced.srt")
			stdout := bytesReplacingPath(test.stdout, output, path)
			runner := runnerFunc(func(_ context.Context, _ Command) (Execution, error) {
				if test.write != "" {
					if err := os.WriteFile(path, []byte(test.write), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return Execution{Stdout: stdout, ExitCode: test.exit}, nil
			})
			lapse := newTestLapse(t, runner, filepath.Dir(media))
			if _, err := lapse.Synchronize(context.Background(), media, subtitle, path); err == nil {
				t.Fatal("Synchronize() error = nil")
			}
		})
	}
}

func TestFailuresRedactMediaPathsAndClassifyNoSpeech(t *testing.T) {
	media, subtitle := testFiles(t)
	runner := runnerFunc(func(_ context.Context, _ Command) (Execution, error) {
		return Execution{Stderr: []byte("No speech found in: " + media + " while reading " + subtitle), ExitCode: 1}, nil
	})
	lapse := newTestLapse(t, runner, filepath.Dir(media))
	_, err := lapse.Analyze(context.Background(), media, subtitle)
	var noSpeech *NoSpeechError
	if !errors.As(err, &noSpeech) {
		t.Fatalf("error = %T %v", err, err)
	}
	if strings.Contains(err.Error(), media) || strings.Contains(err.Error(), subtitle) {
		t.Fatalf("error leaked paths: %v", err)
	}
}

func TestLapseFailuresDoNotExposeRawProcessOutput(t *testing.T) {
	const sentinel = "private-subtitle https://example.invalid/token /unrelated/private/file"
	media, subtitle := testFiles(t)
	report := func(field, value string) []byte {
		var document map[string]any
		if err := json.Unmarshal(fixture(t, "unsure.json"), &document); err != nil {
			t.Fatal(err)
		}
		document[field] = value
		payload, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		return payload
	}
	for _, test := range []struct {
		name      string
		execution Execution
		runErr    error
		verdict   string
		noSpeech  bool
	}{
		{name: "stderr", execution: Execution{ExitCode: 1, Stderr: []byte(sentinel)}},
		{name: "no speech", execution: Execution{ExitCode: 1, Stderr: []byte("no speech found: " + sentinel)}, noSpeech: true},
		{name: "reason", execution: Execution{ExitCode: 2, Stdout: report("why", sentinel)}, verdict: "unsure"},
		{name: "nothing", execution: Execution{ExitCode: 3, Stdout: fixture(t, "nothing.json")}, verdict: "nothing"},
		{name: "unsure kept back", execution: Execution{ExitCode: 3, Stdout: fixture(t, "unsure.json")}, verdict: "unsure"},
		{name: "mode", execution: Execution{Stdout: report("mode", sentinel)}},
		{name: "unknown field", execution: Execution{Stdout: report(sentinel, "value")}},
		{name: "runner", runErr: errors.New(sentinel)},
	} {
		t.Run(test.name, func(t *testing.T) {
			lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) { return test.execution, test.runErr }), filepath.Dir(media))
			for _, synchronize := range []bool{false, true} {
				var err error
				if synchronize {
					_, err = lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
				} else {
					_, err = lapse.Analyze(context.Background(), media, subtitle)
				}
				if err == nil || strings.Contains(err.Error(), "private-subtitle") {
					t.Fatalf("unsafe or absent error: %v", err)
				}
				var noSpeech *NoSpeechError
				var verdict *VerdictError
				var processExit *ProcessExitError
				if errors.As(err, &noSpeech) != test.noSpeech || test.noSpeech && errors.As(err, &processExit) || errors.As(err, &verdict) != (test.verdict != "") || verdict != nil && verdict.Verdict != test.verdict {
					t.Fatalf("wrong failure classification: %T %v", err, err)
				}
				if test.name == "nothing" && (verdict.Result.Reference != "vad" || verdict.Result.Confidence != 0.11 || verdict.Result.Coverage != 0.4 || verdict.Result.Agreement != 0.125 || verdict.Result.Sigma != 1.2 || verdict.Result.Margin != 0.01) {
					t.Fatalf("verdict error dropped LAPSE metrics: %#v", verdict.Result)
				}
			}
		})
	}
}

func newTestLapse(t *testing.T, runner Runner, mediaRoot string) *Lapse {
	t.Helper()
	lapse, err := New(Options{Path: "/usr/local/bin/lapse", CacheDir: filepath.Join(t.TempDir(), "speech-cache"), AnalyzeTimeout: time.Second, SynchronizeTimeout: time.Second, MediaRoots: []string{mediaRoot}, Runner: runner})
	if err != nil {
		t.Fatal(err)
	}
	return lapse
}

func testFiles(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	media := filepath.Join(root, "Movie Name.mkv")
	subtitle := filepath.Join(root, "Movie Name.hr.srt")
	if err := os.WriteFile(media, []byte("media"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(subtitle, []byte(testSRT), 0o600); err != nil {
		t.Fatal(err)
	}
	return media, subtitle
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func reportJSON(t *testing.T, verdict, output string, written bool) []byte {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(fixture(t, "solid.json"), &value); err != nil {
		t.Fatal(err)
	}
	value["verdict"] = verdict
	value["output"] = output
	value["written"] = written
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func bytesReplacingPath(payload []byte, old, replacement string) []byte {
	return []byte(strings.ReplaceAll(string(payload), old, replacement))
}

type runnerFunc func(context.Context, Command) (Execution, error)

func (function runnerFunc) Run(ctx context.Context, command Command) (Execution, error) {
	return function(ctx, command)
}

func TestTimeoutScalesWithMediaSize(t *testing.T) {
	tests := []struct {
		name      string
		mediaSize int64
		rate      int64
		want      time.Duration
	}{
		{"small media keeps the configured timeout", 1 << 20, 1 << 20, time.Minute},
		{"large media gets size divided by read rate", 300 << 20, 1 << 20, 300 * time.Second},
		{"no read rate keeps the configured timeout", 300 << 20, 0, time.Minute},
		{"scaling stops at the maximum", 1 << 30, 1 << 20, 10 * time.Minute},
		{"a tiny rate cannot overflow past the maximum", 1 << 40, 1, 10 * time.Minute},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			media, subtitle := testFiles(t)
			if err := os.Truncate(media, test.mediaSize); err != nil {
				t.Fatal(err)
			}
			var got time.Duration
			runner := runnerFunc(func(ctx context.Context, _ Command) (Execution, error) {
				deadline, ok := ctx.Deadline()
				if !ok {
					t.Fatal("LAPSE context has no deadline")
				}
				got = time.Until(deadline)
				return Execution{}, context.DeadlineExceeded
			})
			lapse, err := New(Options{Path: "/usr/local/bin/lapse", CacheDir: filepath.Join(t.TempDir(), "speech-cache"), AnalyzeTimeout: time.Minute, SynchronizeTimeout: time.Minute, MinReadRate: test.rate, MaxTimeout: 10 * time.Minute, MediaRoots: []string{filepath.Dir(media)}, Runner: runner})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
			if got > test.want || got < test.want-5*time.Second {
				t.Fatalf("timeout = %v, want about %v", got, test.want)
			}
		})
	}
}

func TestTimeoutIsTypedAndParentCancellationIsNot(t *testing.T) {
	media, subtitle := testFiles(t)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{}, context.DeadlineExceeded
	}), filepath.Dir(media))
	_, err := lapse.Analyze(context.Background(), media, subtitle)
	var timeout *TimeoutError
	if !errors.As(err, &timeout) || !errors.Is(err, context.DeadlineExceeded) || timeout.Limit != time.Second {
		t.Fatalf("Analyze() error = %T %v, want TimeoutError after 1s", err, err)
	}

	parent, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-parent.Done()
	_, err = lapse.Analyze(parent, media, subtitle)
	if errors.As(err, &timeout) {
		t.Fatalf("Analyze() with an expired parent = %v, want no TimeoutError", err)
	}
}

// LAPSE 2.3.1 counts splits by the cues in the file, so every split is below
// "cues". The lapse#102 report from 2.3.0 ("cues":201, a split at 202, from a
// 203-cue subtitle) is refused as a technical failure, never a verdict, at the
// exit 2 a 2.3.0 binary used and the exit 3 of 2.3.1.
func TestSynchronizeRefusesASplitPastTheLastCue(t *testing.T) {
	media, subtitle := testFiles(t)
	for _, exitCode := range []int{2, 3} {
		t.Run(fmt.Sprintf("exit %d", exitCode), func(t *testing.T) {
			lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
				return Execution{Stdout: fixture(t, "nothing-recut.json"), ExitCode: exitCode}, nil
			}), filepath.Dir(media))
			_, err := lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
			var processExit *ProcessExitError
			if !errors.As(err, &processExit) || processExit.Report != "LAPSE JSON contains invalid split positions" || processExit.ExitCode != exitCode || processExit.StdoutEmpty {
				t.Fatalf("Synchronize() error = %T %#v, want a refused split report at exit %d", err, err, exitCode)
			}
			var verdict *VerdictError
			if errors.As(err, &verdict) {
				t.Fatalf("Synchronize() error = %v, want no verdict", err)
			}
		})
	}
}

// A solid report with a split past the last cue is protocol data LAPSE
// cannot produce: it is neither a verdict nor a process failure, and the
// subtitle LAPSE already wrote is removed instead of reaching installation.
func TestSynchronizeRemovesSolidOutputWithASplitPastTheLastCue(t *testing.T) {
	media, subtitle := testFiles(t)
	output := filepath.Join(t.TempDir(), "synced.srt")
	// json.Marshal sorts the keys, so these fields keep their fixture spelling.
	report := strings.Replace(strings.Replace(string(reportJSON(t, "solid", output, true)), `"parts":1`, `"parts":2`, 1), `"splits":[]`, `"splits":[1578]`, 1)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		if err := os.WriteFile(output, []byte(testSRT), 0o600); err != nil {
			t.Fatal(err)
		}
		return Execution{Stdout: []byte(report), ExitCode: 0}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, output)
	var processExit *ProcessExitError
	var verdict *VerdictError
	if err == nil || errors.As(err, &processExit) || errors.As(err, &verdict) {
		t.Fatalf("Synchronize() error = %T %v, want a protocol error", err, err)
	}
	if _, statErr := os.Stat(output); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("output after refusal: %v, want it removed", statErr)
	}
}

func TestSynchronizeReadsARecutVerdict(t *testing.T) {
	media, subtitle := testFiles(t)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: fixture(t, "nothing-recut-v2.3.json"), ExitCode: 3}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
	var verdict *VerdictError
	if !errors.As(err, &verdict) || verdict.Verdict != "nothing" || verdict.Result.Splits != 2 {
		t.Fatalf("Synchronize() error = %T %v, want nothing verdict with two splits", err, err)
	}
}

func TestRefusedReportNamesTheFailedCheckOnly(t *testing.T) {
	media, subtitle := testFiles(t)
	payload := strings.Replace(string(fixture(t, "nothing-recut.json")), `"splits":[107,202]`, `"splits":[202,107]`, 1)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: []byte(payload), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
	var processExit *ProcessExitError
	if !errors.As(err, &processExit) || processExit.Report != "LAPSE JSON contains invalid split positions" {
		t.Fatalf("Synchronize() error = %T %v", err, err)
	}
	if message := err.Error(); !strings.Contains(message, "invalid split positions") || strings.Contains(message, "audio does not back") || strings.Contains(message, "/tmp/out") {
		t.Fatalf("error = %q", message)
	}

	lapse = newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: []byte(`{"mode":"auto/recut","secret":"Hello"}`), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err = lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
	if !errors.As(err, &processExit) || processExit.Report != "unknown JSON field" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unknown field error = %T %v", err, err)
	}
}

// tooFewCuesReport is the LAPSE 2.3.2 too-few-cues report (lapse#126) with
// output set to path and then edited.
func tooFewCuesReport(t *testing.T, path string, edit func(map[string]any)) []byte {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(fixture(t, "too-few-cues-v2.3.2.json"), &value); err != nil {
		t.Fatal(err)
	}
	value["output"] = path
	if edit != nil {
		edit(value)
	}
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestSynchronizeReadsTooFewCues(t *testing.T) {
	media, subtitle := testFiles(t)
	output := filepath.Join(t.TempDir(), "output.srt")
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: tooFewCuesReport(t, output, nil), Stderr: []byte("Only 4 cues in " + subtitle), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, output)
	var tooFew *TooFewCuesError
	if !errors.As(err, &tooFew) || tooFew.Cues != 6 || tooFew.IgnoredCues != 2 {
		t.Fatalf("Synchronize() error = %T %#v, want too few cues (6, 2 ignored)", err, err)
	}
	var processExit *ProcessExitError
	var verdict *VerdictError
	if errors.As(err, &processExit) || errors.As(err, &verdict) {
		t.Fatalf("Synchronize() error = %T %v, want neither a process exit nor a verdict", err, err)
	}
	if message := err.Error(); strings.Contains(message, "only 4 cues") || strings.Contains(message, media) || strings.Contains(message, subtitle) || strings.Contains(message, output) {
		t.Fatalf("error leaked LAPSE text or a path: %q", message)
	}
}

// A dry run has no --output, so LAPSE reports the private copy it was given.
func TestAnalyzeReadsTooFewCues(t *testing.T) {
	media, subtitle := testFiles(t)
	lapse := newTestLapse(t, runnerFunc(func(_ context.Context, command Command) (Execution, error) {
		return Execution{Stdout: tooFewCuesReport(t, command.Args[1], nil), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Analyze(context.Background(), media, subtitle)
	var tooFew *TooFewCuesError
	if !errors.As(err, &tooFew) || tooFew.Cues != 6 {
		t.Fatalf("Analyze() error = %T %v, want too few cues", err, err)
	}
}

func TestTooFewCuesShapeIsExact(t *testing.T) {
	media, subtitle := testFiles(t)
	set := func(key string, value any) func(map[string]any) {
		return func(report map[string]any) { report[key] = value }
	}
	tests := []struct {
		name     string
		exitCode int
		edit     func(map[string]any)
		suffix   string
		// refused is true when the report must come back as a refused
		// report on a process exit.
		refused bool
	}{
		{name: "exit 3", exitCode: 3, refused: true},
		{name: "exit 0", exitCode: 0},
		{name: "written", exitCode: 2, edit: set("written", true), refused: true},
		{name: "unchanged", exitCode: 2, edit: set("unchanged", true), refused: true},
		{name: "unsure verdict", exitCode: 2, edit: set("verdict", "unsure"), refused: true},
		{name: "vad reference", exitCode: 2, edit: set("reference", "vad"), refused: true},
		{name: "two parts", exitCode: 2, edit: func(report map[string]any) {
			report["parts"], report["splits"], report["offsets"] = 2, []int{3}, []int{0, 0}
		}, refused: true},
		{name: "split with one part", exitCode: 2, edit: set("splits", []int{3}), refused: true},
		{name: "an offset", exitCode: 2, edit: set("offsets", []int{0}), refused: true},
		{name: "no cues", exitCode: 2, edit: set("cues", 0), refused: true},
		{name: "negative ignored cues", exitCode: 2, edit: set("ignored_cues", -1), refused: true},
		{name: "blank output", exitCode: 2, edit: set("output", " "), refused: true},
		{name: "missing mode", exitCode: 2, edit: func(report map[string]any) { delete(report, "mode") }, refused: true},
		{name: "unknown field", exitCode: 2, edit: set("secret", "Hello"), refused: true},
		{name: "second document", exitCode: 2, suffix: "{}", refused: true},
		{name: "another output path", exitCode: 2, edit: set("output", "/elsewhere/output.srt")},
		{name: "an offset in milliseconds", exitCode: 2, edit: set("offset_ms", 1500), refused: true},
		{name: "a stretch", exitCode: 2, edit: set("ratio", 1.001), refused: true},
		{name: "confidence", exitCode: 2, edit: set("confidence", 0.9), refused: true},
		{name: "a margin", exitCode: 2, edit: set("margin", 0.2), refused: true},
		{name: "sigma", exitCode: 2, edit: set("sigma", 12), refused: true},
		{name: "agreement", exitCode: 2, edit: set("agreement", 0.5), refused: true},
		{name: "partial coverage", exitCode: 2, edit: set("coverage", 0.4), refused: true},
		{name: "snapped cues", exitCode: 2, edit: set("snapped", 1), refused: true},
		{name: "more ignored than cues", exitCode: 2, edit: set("ignored_cues", 7), refused: true},
		{name: "no reason", exitCode: 2, edit: func(report map[string]any) { delete(report, "why") }, refused: true},
		{name: "a blank reason", exitCode: 2, edit: set("why", " "), refused: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output.srt")
			stdout := append(tooFewCuesReport(t, output, test.edit), test.suffix...)
			lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
				return Execution{Stdout: stdout, ExitCode: test.exitCode}, nil
			}), filepath.Dir(media))
			_, err := lapse.Synchronize(context.Background(), media, subtitle, output)
			var tooFew *TooFewCuesError
			var verdict *VerdictError
			if err == nil || errors.As(err, &tooFew) || errors.As(err, &verdict) {
				t.Fatalf("Synchronize() error = %T %v, want a technical failure", err, err)
			}
			var processExit *ProcessExitError
			if test.refused && (!errors.As(err, &processExit) || processExit.Report == "") {
				t.Fatalf("Synchronize() error = %T %v, want a refused report", err, err)
			}
		})
	}
}

// LAPSE echoes the mode it was asked for.
func TestTooFewCuesAcceptsAnyRequestedMode(t *testing.T) {
	media, subtitle := testFiles(t)
	output := filepath.Join(t.TempDir(), "output.srt")
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stdout: tooFewCuesReport(t, output, func(report map[string]any) { report["mode"] = "nosplit" }), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, output)
	var tooFew *TooFewCuesError
	if !errors.As(err, &tooFew) {
		t.Fatalf("Synchronize() error = %T %v, want too few cues", err, err)
	}
}

func TestSynchronizeTooFewCuesWithOutputOnDiskIsTechnical(t *testing.T) {
	media, subtitle := testFiles(t)
	output := filepath.Join(t.TempDir(), "output.srt")
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		if err := os.WriteFile(output, []byte(testSRT), 0o600); err != nil {
			t.Fatal(err)
		}
		return Execution{Stdout: tooFewCuesReport(t, output, nil), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, output)
	var tooFew *TooFewCuesError
	if err == nil || errors.As(err, &tooFew) {
		t.Fatalf("Synchronize() error = %T %v, want a technical failure", err, err)
	}
	if _, statErr := os.Lstat(output); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("output left behind: %v", statErr)
	}
}

func TestSynchronizeTooFewCuesFrom231StaysTechnical(t *testing.T) {
	media, subtitle := testFiles(t)
	lapse := newTestLapse(t, runnerFunc(func(context.Context, Command) (Execution, error) {
		return Execution{Stderr: []byte("Only 4 cues in /x.srt, that is not enough to go on."), ExitCode: 2}, nil
	}), filepath.Dir(media))
	_, err := lapse.Synchronize(context.Background(), media, subtitle, filepath.Join(t.TempDir(), "output.srt"))
	var processExit *ProcessExitError
	if !errors.As(err, &processExit) || processExit.ExitCode != 2 || !processExit.StdoutEmpty || processExit.StderrEmpty {
		t.Fatalf("Synchronize() error = %T %#v, want a stderr-only exit 2", err, err)
	}
}
