package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"kl/internal/validate"
)

// The only wrapper allowed is one explicitly labelled JSON code block.
// Look for fence lines, not backticks within quoted JSON strings.
func unwrapJSON(data []byte) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8")
	}
	if json.Valid(data) {
		return data, nil
	}
	var body []byte
	open, closed := false, false
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("```")) {
			switch {
			case !open && string(trimmed) == "```json":
				open = true
			case open && !closed && string(trimmed) == "```":
				closed = true
			default:
				return nil, errors.New("expected exactly one json fence")
			}
		} else if open && !closed {
			body = append(body, line...)
			body = append(body, '\n')
		} else if json.Valid(trimmed) || bytes.HasPrefix(trimmed, []byte("{")) || string(trimmed) == "[" {
			return nil, errors.New("additional JSON outside fence")
		}
	}
	if !closed || !json.Valid(body) {
		return nil, errors.New("expected a single complete JSON value")
	}
	return body, nil
}

// A duplicate key anywhere makes the answer ambiguous, even if a different
// schema violation would have stopped item decoding before reaching that key.
func answerJSON(data []byte) ([]byte, error) {
	raw, err := unwrapJSON(data)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return raw, uniqueKeys(dec)
}

func uniqueKeys(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil || (token != json.Delim('{') && token != json.Delim('[')) {
		return err
	}
	seen := make(map[string]bool)
	for dec.More() {
		if token == json.Delim('{') {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name := key.(string) // unwrapJSON already checked JSON syntax.
			if seen[name] {
				return errors.New("duplicate key")
			}
			seen[name] = true
		}
		if err := uniqueKeys(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// Check the exact key tokens at each schema level. Decoding directly into a
// Go struct would allow duplicate or case-folded keys and null strings.
func object(data []byte, fields map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return errors.New("expected object")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		if !ok {
			return errors.New("expected key")
		}
		dst, ok := fields[name]
		if !ok {
			return fmt.Errorf("unknown key %q", name)
		}
		if dst == nil {
			return fmt.Errorf("duplicate key %q", name)
		}
		fields[name] = nil
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, dst) != nil {
			return fmt.Errorf("invalid type for %q", name)
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	var missing []string
	for name, dst := range fields {
		if dst != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return fmt.Errorf("missing keys: %s", strings.Join(missing, ", "))
	}
	return nil
}

func decodeAnswer(data []byte) ([]json.RawMessage, error) {
	raw, err := answerJSON(data)
	if err != nil {
		return nil, err
	}
	var items []json.RawMessage
	var reason string
	if err := object(raw, map[string]any{"items": &items, "none_reason": &reason}); err != nil {
		return nil, err
	}
	if len(items) == 0 && strings.TrimSpace(reason) == "" {
		return nil, errors.New("empty items require none_reason")
	}
	if len(items) > 0 && reason != "" {
		return nil, errors.New("nonempty items require empty none_reason")
	}
	return items, nil
}

func decodeItem(raw json.RawMessage) (Draft, error) {
	var d Draft
	var citations []json.RawMessage
	err := object(raw, map[string]any{
		"title": &d.Title, "kind": &d.Kind, "feature": &d.Feature,
		"basis": &d.Basis, "body": &d.Body, "evidence": &citations,
	})
	if err != nil {
		// A schema error can precede the descriptive fields. Keep readable
		// metadata for the retry without trusting it for validation.
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil {
			_ = json.Unmarshal(fields["title"], &d.Title)
			_ = json.Unmarshal(fields["kind"], &d.Kind)
			_ = json.Unmarshal(fields["feature"], &d.Feature)
		}
		return d, err
	}
	for i, c := range citations {
		var e validate.Evidence
		if cause := object(c, map[string]any{"loc": &e.Loc, "quote": &e.Quote}); cause != nil {
			return d, fmt.Errorf("evidence[%d]: %w", i+1, cause)
		}
		d.Evidence = append(d.Evidence, e)
	}
	return d, nil
}
