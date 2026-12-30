package validate

import (
	"reflect"
	"strings"
	"testing"
)

const taskBase = `version: 1
project: sample
sources: [{name: docs, type: folder, path: samples/a/docs}]
kinds: {requirement: REQ}
ids: "{kind}-{feature}-{num:03}"
links: {}
templates: templates/default
output: knowledge/
`

func TestParseTask(t *testing.T) {
	const data = taskBase + `task:
  scope: internal
  allow_external: true
  command: ['C:\도구 모음\fake.exe', '--arg', '두 단어', '']
  env: [HOME, PATH]
  seconds: 600
  retries: 2
  input_kb: 200
  output_kb: 1024
  features: [PUMP, VALVE, COMMON]
  mask: ['사번-[0-9]{6}', 'token=\w+']
`
	cfg, issues := ParseConfig("kl.yaml", []byte(data), t.TempDir())
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	want := TaskConfig{
		Scope: "internal", AllowExternal: true, Command: []string{`C:\도구 모음\fake.exe`, "--arg", "두 단어", ""},
		Env: []string{"HOME", "PATH"}, Seconds: 600, Retries: 2, InputKB: 200, OutputKB: 1024,
		Features: []string{"PUMP", "VALVE", "COMMON"}, Mask: []string{"사번-[0-9]{6}", `token=\w+`},
	}
	if !reflect.DeepEqual(cfg.Task, want) {
		t.Fatalf("got %+v, want %+v", cfg.Task, want)
	}
}

func TestTaskDefaults(t *testing.T) {
	for _, tc := range []struct {
		yaml, scope string
		retries     int
	}{
		{"", "", 2},
		{"task: {}", "", 2},
		{"task: {command: [fake]}", "", 2},
		{"task: {scope: external, retries: 0}", "external", 0},
		{"task: {seconds: 0, input_kb: 0, output_kb: 0, retries: 1}", "", 1},
	} {
		cfg, issues := ParseConfig("kl.yaml", []byte(taskBase+tc.yaml), t.TempDir())
		if len(issues) != 0 || cfg.Task.AllowExternal || cfg.Task.Scope != tc.scope || cfg.Task.Retries != tc.retries {
			t.Errorf("%q: cfg=%+v issues=%v", tc.yaml, cfg, issues)
		}
	}
}

func TestTaskInvalidFields(t *testing.T) {
	for _, tc := range []struct{ field, code string }{
		{"[]", "config.invalid_task"},
		{"{unknown_key: 1}", "config.unknown_key"},
		{"{secret_mode: mask}", "config.invalid_task_secret_mode"},
		{"{secret_mode: mask, scope: external}", "config.invalid_task_secret_mode"},
		{"{scope: internal, secret_mode: off}", "config.invalid_task_secret_mode"},
		{"{secret_mode: null}", "config.invalid_task_secret_mode"},
		{"{secret_mode: []}", "config.invalid_task_secret_mode"},
		{"{allow_external: 'true'}", "config.invalid_task_allow_external"},
		{"{allow_external: 1}", "config.invalid_task_allow_external"},
		{"{allow_external: null}", "config.invalid_task_allow_external"},
		{"{allow_external: [true]}", "config.invalid_task_allow_external"},
		{"{allow_external: !!bool yes}", "config.invalid_task_allow_external"},
		{"{scope: public}", "config.invalid_task_scope"},
		{"{scope: ''}", "config.invalid_task_scope"},
		{"{scope: internal, scope: external}", "yaml.duplicate_key"},
		{"{seconds: -1}", "config.invalid_task_seconds"},
		{"{seconds: '1'}", "config.invalid_task_seconds"},
		{"{input_kb: -1}", "config.invalid_task_input_kb"},
		{"{output_kb: -1}", "config.invalid_task_output_kb"},
		{"{retries: -1}", "config.invalid_task_retries"},
		{"{retries: 3}", "config.invalid_task_retries"},
		{"{retries: 1.5}", "config.invalid_task_retries"},
		{"{command: fake}", "config.invalid_task_command"},
		{"{command: [fake, 7]}", "config.invalid_task_command"},
		{"{env: [KEY=value]}", "config.invalid_task_env"},
		{"{features: [false]}", "config.invalid_task_features"},
		{"{mask: ['ok', '[']}", "config.invalid_task_mask"},
		{"{mask: [null]}", "config.invalid_task_mask"},
	} {
		_, issues := ParseConfig("kl.yaml", []byte(taskBase+"task: "+tc.field), t.TempDir())
		if len(issues) != 1 || issues[0].Code != tc.code || issues[0].File != "kl.yaml" ||
			issues[0].Line != strings.Count(taskBase, "\n")+1 {
			t.Errorf("%s: got %v, want %s on task line", tc.field, issues, tc.code)
		}
	}
}

func TestSecretMode(t *testing.T) {
	for _, tc := range []struct{ settings, mode string }{
		{"", ""}, {"secret_mode: ''", ""}, {"scope: external, secret_mode: omit", "omit"},
		{"secret_mode: mask, scope: internal", "mask"},
	} {
		cfg, issues := ParseConfig("kl.yaml", []byte(taskBase+"task: {"+tc.settings+"}"), t.TempDir())
		if len(issues) != 0 || cfg.Task.SecretMode != tc.mode {
			t.Errorf("%q: %v", tc.settings, issues)
		}
	}
}
