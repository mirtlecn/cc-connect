package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeAgyConfig struct {
	Help        string
	HelpStderr  bool
	Models      string
	RejectFlags []string
}

type fakeAgyCommand struct {
	bin        string
	args       []string
	configPath string
}

func newFakeAgyCommand(t *testing.T, config fakeAgyConfig) fakeAgyCommand {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "agy.json")
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return fakeAgyCommand{bin: bin, args: []string{"-test.run=^TestFakeAgyCLIProcess$", "--", path}, configPath: path}
}

func writeFakeAgy(t *testing.T, help, rejectFlags string) fakeAgyCommand {
	t.Helper()
	return newFakeAgyCommand(t, fakeAgyConfig{Help: help, RejectFlags: strings.Fields(rejectFlags)})
}

func (cmd fakeAgyCommand) agent() *Agent {
	return &Agent{cmd: cmd.bin, cliExtraArgs: cmd.args, activeIdx: -1}
}

// TestFakeAgyCLIProcess runs as a separate process so CLI tests work with
// the same arguments and exit statuses on Windows and POSIX systems.
func TestFakeAgyCLIProcess(t *testing.T) {
	separator := slices.Index(os.Args, "--")
	if separator != 2 || os.Args[1] != "-test.run=^TestFakeAgyCLIProcess$" || len(os.Args) <= separator+1 {
		return
	}
	path, args := os.Args[separator+1], os.Args[separator+2:]
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config fakeAgyConfig
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if len(args) == 1 && args[0] == "--help" {
		appendFakeAgyLine(t, path+".probes", "probe")
		if config.Help == "" {
			os.Exit(1)
		}
		stream := os.Stdout
		if config.HelpStderr {
			stream = os.Stderr
		}
		fmt.Fprint(stream, config.Help)
		os.Exit(0)
	}
	if len(args) == 1 && args[0] == "models" {
		fmt.Print(config.Models)
		os.Exit(0)
	}

	appendFakeAgyLine(t, path+".args", strings.Join(args, " "))
	for _, arg := range args {
		if slices.Contains(config.RejectFlags, arg) {
			fmt.Fprintf(os.Stderr, "error: unknown flag: %s\n", arg)
			os.Exit(2)
		}
	}
	fmt.Println(`{"event":"init","conversation_id":"conv-1"}`)
	fmt.Println(`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"ok"}}`)
	os.Exit(0)
}

func appendFakeAgyLine(t *testing.T, path, line string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintln(file, line)
	closeErr := file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const fakeAgyHelpNew = `Usage: agy [options] [prompt]

Options:
  -p, --print                 Print the response and exit
      --conversation <id>     Resume a conversation
  -m, --model <model>         Model to use
      --effort <level>        Reasoning effort (low|medium|high)
      --output-format <fmt>   Output format
`

const fakeAgyHelpOld = `Usage: agy [options] [prompt]

Options:
  -p, --print                 Print the response and exit
      --conversation <id>     Resume a conversation
      --model-provider <name> Not the model flag
      --output-format <fmt>   Output format
`

// runFakeAgyTurns sends one prompt per entry and returns the recorded agy
// command lines, failing the test if a turn reports an error.
func runFakeAgyTurns(t *testing.T, cmd fakeAgyCommand, model, effort string, turns int) []string {
	t.Helper()
	isolateAgyHome(t)
	s, err := newAntigravitySession(context.Background(), cmd.bin, cmd.args, t.TempDir(), model, effort, "yolo", "", nil, 0)
	if err != nil {
		t.Fatalf("newAntigravitySession: %v", err)
	}
	defer func() { _ = s.Close() }()
	for i := 0; i < turns; i++ {
		if err := s.Send("hi", "", nil, nil); err != nil {
			t.Fatalf("Send: %v", err)
		}
		waitForCleanResult(t, s)
	}
	return readLines(t, cmd.configPath+".args")
}

func waitForCleanResult(t *testing.T, s *antigravitySession) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-s.Events():
			if ev.Error != nil {
				t.Fatalf("turn failed: %v", ev.Error)
			}
			if ev.Done {
				return
			}
		case <-deadline:
			t.Fatal("timeout waiting for result")
		}
	}
}

func TestSession_OldAgyDoesNotGetModelOrEffortFlags(t *testing.T) {
	// This agy fails the turn on --model/--effort, like a release that
	// predates them. The turn must still succeed with the flags left out.
	cmd := writeFakeAgy(t, fakeAgyHelpOld, "--model --effort")
	runs := runFakeAgyTurns(t, cmd, "gemini-3.8-flash", "high", 1)
	if len(runs) != 1 {
		t.Fatalf("expected 1 turn, got %v", runs)
	}
	if strings.Contains(runs[0], "--model") || strings.Contains(runs[0], "--effort") {
		t.Fatalf("old agy must not receive --model/--effort: %q", runs[0])
	}
}

func TestSession_NewAgyGetsModelAndEffortAndIsProbedOnce(t *testing.T) {
	cmd := writeFakeAgy(t, fakeAgyHelpNew, "")
	runs := runFakeAgyTurns(t, cmd, "gemini-3.8-flash", "HIGH", 2)
	if len(runs) != 2 {
		t.Fatalf("expected 2 turns, got %v", runs)
	}
	for _, run := range runs {
		if !strings.Contains(run, "--model gemini-3.8-flash") || !strings.Contains(run, "--effort high") {
			t.Fatalf("expected --model and --effort, got %q", run)
		}
	}
	if probes := readLines(t, cmd.configPath+".probes"); len(probes) != 1 {
		t.Fatalf("agy --help ran %d times, want 1 (cached per process)", len(probes))
	}
}

func TestSession_UnsupportedEffortValueIsNotPassed(t *testing.T) {
	// xhigh is not in this agy's list and would fail the turn if passed.
	cmd := writeFakeAgy(t, fakeAgyHelpNew, "xhigh")
	runs := runFakeAgyTurns(t, cmd, "gemini-3.8-flash", "xhigh", 1)
	if len(runs) != 1 {
		t.Fatalf("expected 1 turn, got %v", runs)
	}
	if strings.Contains(runs[0], "--effort") {
		t.Fatalf("unsupported effort must not be passed: %q", runs[0])
	}
	if !strings.Contains(runs[0], "--model gemini-3.8-flash") {
		t.Fatalf("model should still be passed: %q", runs[0])
	}
}

func TestSession_ProbeFailureDropsModelAndEffort(t *testing.T) {
	cmd := writeFakeAgy(t, "", "--model --effort")
	runs := runFakeAgyTurns(t, cmd, "gemini-3.8-flash", "high", 2)
	if len(runs) != 2 {
		t.Fatalf("expected 2 turns, got %v", runs)
	}
	for _, run := range runs {
		if strings.Contains(run, "--model") || strings.Contains(run, "--effort") {
			t.Fatalf("flags must not be passed when the probe fails: %q", run)
		}
	}
	// A failed probe is remembered for a while rather than re-run per turn.
	if probes := readLines(t, cmd.configPath+".probes"); len(probes) != 1 {
		t.Fatalf("agy --help ran %d times, want 1", len(probes))
	}
}

func TestSession_ProbeGoesThroughCmdPrefix(t *testing.T) {
	cmd := writeFakeAgy(t, fakeAgyHelpNew, "")
	runs := runFakeAgyTurns(t, cmd, "gemini-3.8-flash", "", 1)
	if len(runs) != 1 || !strings.Contains(runs[0], "--model gemini-3.8-flash") {
		t.Fatalf("expected --model through the cmd prefix, got %v", runs)
	}
	if probes := readLines(t, cmd.configPath+".probes"); len(probes) != 1 {
		t.Fatalf("agy --help ran %d times through the prefix, want 1", len(probes))
	}
}

func TestSession_NoProbeWithoutModelOrEffort(t *testing.T) {
	cmd := writeFakeAgy(t, fakeAgyHelpNew, "")
	runFakeAgyTurns(t, cmd, "", "", 1)
	if probes := readLines(t, cmd.configPath+".probes"); len(probes) != 0 {
		t.Fatalf("agy --help ran %d times, want 0 when nothing needs gating", len(probes))
	}
}

func TestParseAgyHelp(t *testing.T) {
	tests := []struct {
		name        string
		help        string
		wantModel   bool
		wantEffort  bool
		wantEfforts []string
	}{
		{name: "old agy", help: fakeAgyHelpOld},
		{name: "pipe list in description", help: fakeAgyHelpNew, wantModel: true, wantEffort: true, wantEfforts: []string{"low", "medium", "high"}},
		{
			name:       "pipe list as placeholder",
			help:       "  --model string\n  --effort <low|medium|high|xhigh>\n",
			wantModel:  true,
			wantEffort: true, wantEfforts: []string{"low", "medium", "high", "xhigh"},
		},
		{
			name:       "values listed without a pipe list",
			help:       "  --effort <EFFORT>  Reasoning effort [possible values: low, medium, high]\n",
			wantEffort: true,
		},
		{
			name:       "values not listed",
			help:       "  --model <id>    Model\n  --effort <level>  Reasoning effort (default: medium)\n  --mode <m>  One of (fast|slow)\n",
			wantModel:  true,
			wantEffort: true,
		},
		{name: "similar flags only", help: "  --model-provider x\n  --no-effort\n  --effort_budget n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseAgyHelp(tt.help)
			if got.model != tt.wantModel || got.effort != tt.wantEffort {
				t.Fatalf("model=%v effort=%v, want model=%v effort=%v", got.model, got.effort, tt.wantModel, tt.wantEffort)
			}
			if !reflect.DeepEqual(got.efforts, tt.wantEfforts) {
				t.Fatalf("efforts = %v, want %v", got.efforts, tt.wantEfforts)
			}
		})
	}
}

func TestAvailableReasoningEfforts_FromAgyHelp(t *testing.T) {
	tests := []struct {
		name string
		help string
		want []string
	}{
		{name: "listed by agy", help: "  --effort <low|high|max>  Reasoning effort\n", want: []string{"low", "high", "max"}},
		{name: "not listed falls back to the conservative set", help: "  --effort <level>  Reasoning effort\n", want: []string{"low", "medium", "high"}},
		{name: "no effort flag", help: fakeAgyHelpOld, want: nil},
		{name: "probe fails", help: "", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := writeFakeAgy(t, tt.help, "").agent()
			if got := a.AvailableReasoningEfforts(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("AvailableReasoningEfforts = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSetReasoningEffort_RejectsValueAgyDoesNotList(t *testing.T) {
	a := writeFakeAgy(t, "  --effort <low|medium|high>  Reasoning effort\n", "").agent()
	a.SetReasoningEffort("xhigh")
	if got := a.GetReasoningEffort(); got != "" {
		t.Fatalf("effort = %q, want empty for a value agy does not list", got)
	}
	a.SetReasoningEffort("medium")
	if got := a.GetReasoningEffort(); got != "medium" {
		t.Fatalf("effort = %q, want medium", got)
	}
}

// testdata/agy-1.4.9-help.txt is the verbatim output of "agy --help" from
// agy 1.4.9, which prints it on stderr and exits 0.
func TestProbeAgyCapabilities_RealAgy149Help(t *testing.T) {
	help, err := os.ReadFile(filepath.Join("testdata", "agy-1.4.9-help.txt"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := newFakeAgyCommand(t, fakeAgyConfig{Help: string(help), HelpStderr: true})
	caps := agyCapabilitiesFor(context.Background(), cmd.bin, cmd.args, nil)
	if !caps.probed || !caps.model || !caps.effort {
		t.Fatalf("caps = %+v, want probed with --model and --effort", caps)
	}
	want := []string{"low", "medium", "high", "xhigh", "max"}
	if !reflect.DeepEqual(caps.efforts, want) {
		t.Fatalf("efforts = %v, want %v", caps.efforts, want)
	}
	if got := caps.supportedEfforts(); !reflect.DeepEqual(got, want) {
		t.Fatalf("supportedEfforts = %v, want %v", got, want)
	}
}

func TestSetReasoningEffort_KeptWhenProbeFails(t *testing.T) {
	// "--help" fails, so nothing is known about this agy. The selection must
	// survive; the per-turn gate decides whether it is passed.
	a := writeFakeAgy(t, "", "").agent()
	a.SetReasoningEffort("XHigh")
	if got := a.GetReasoningEffort(); got != "xhigh" {
		t.Fatalf("effort = %q, want xhigh kept after a failed probe", got)
	}
	a.SetReasoningEffort("not a level")
	if got := a.GetReasoningEffort(); got != "" {
		t.Fatalf("effort = %q, want empty for a malformed value", got)
	}
}
