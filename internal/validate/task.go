package validate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const maxTaskRetries = 2

// ValidSecretMode also guards callers that construct Config without YAML.
func (t TaskConfig) ValidSecretMode() bool {
	return t.SecretMode == "" || t.SecretMode == "omit" || (t.SecretMode == "mask" && t.Scope == "internal")
}

func parseTask(file string, node *yamlNode, task *TaskConfig) []Issue {
	if node.Kind != yamlMapping {
		return []Issue{{File: file, Line: node.Line, Code: "config.invalid_task", Message: "task must be a mapping"}}
	}
	numbers := map[string]*int{
		"seconds": &task.Seconds, "retries": &task.Retries,
		"input_kb": &task.InputKB, "output_kb": &task.OutputKB,
	}
	lists := map[string]*[]string{
		"command": &task.Command, "env": &task.Env,
		"features": &task.Features, "mask": &task.Mask,
	}
	var issues []Issue
	var modeLine int
	for _, e := range node.MapItems {
		invalid := func(line int, reason string) {
			issues = append(issues, Issue{
				File: file, Line: line, Code: "config.invalid_task_" + e.Key,
				Message: "task." + e.Key + " " + reason,
			})
		}
		v := e.Value
		switch {
		case e.Key == "scope":
			if v.Tag != "!!str" || (v.Value != "internal" && v.Value != "external") {
				invalid(v.Line, "must be internal or external")
				continue
			}
			task.Scope = v.Value
		case e.Key == "allow_external":
			if v.Tag != "!!bool" || (!strings.EqualFold(v.Value, "true") && !strings.EqualFold(v.Value, "false")) {
				invalid(v.Line, "must be a boolean")
				continue
			}
			task.AllowExternal = strings.EqualFold(v.Value, "true")
		case e.Key == "secret_mode":
			if v.Tag != "!!str" {
				invalid(v.Line, "must be a string")
				continue
			}
			task.SecretMode, modeLine = v.Value, v.Line
		case numbers[e.Key] != nil:
			n, err := strconv.Atoi(v.Value)
			if v.Tag != "!!int" || err != nil || n < 0 {
				invalid(v.Line, "must be a non-negative integer")
				continue
			}
			if e.Key == "retries" && n > maxTaskRetries {
				invalid(v.Line, fmt.Sprintf("must not exceed %d", maxTaskRetries))
				continue
			}
			*numbers[e.Key] = n
		case lists[e.Key] != nil:
			if v.Kind != yamlSequence {
				invalid(v.Line, "must be a sequence of strings")
				continue
			}
			dst := lists[e.Key]
			for i, item := range v.SeqItems {
				s := item.Value
				if item.Tag != "!!str" {
					invalid(item.Line, "entries must be strings")
					continue
				}
				switch e.Key {
				case "env":
					if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "=\x00") {
						invalid(item.Line, "entries must be environment variable names without values")
						continue
					}
				case "command":
					if (i == 0 && strings.TrimSpace(s) == "") || strings.ContainsRune(s, 0) {
						invalid(item.Line, "requires a non-empty executable and NUL-free arguments")
						continue
					}
				case "mask":
					if _, err := regexp.Compile(s); err != nil {
						invalid(item.Line, "contains an invalid regular expression")
						continue
					}
				}
				*dst = append(*dst, s)
			}
		default:
			issues = append(issues, Issue{
				File: file, Line: e.KeyLine, Code: "config.unknown_key",
				Message: fmt.Sprintf("unknown key %q in task", e.Key),
			})
		}
	}
	if !task.ValidSecretMode() {
		issues = append(issues, Issue{File: file, Line: modeLine, Code: "config.invalid_task_secret_mode",
			Message: "task.secret_mode must be omit, or mask with task.scope internal"})
	}
	return issues
}
