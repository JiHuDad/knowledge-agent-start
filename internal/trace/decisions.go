package trace

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	invalidDecisions = errors.New("trace-decisions.yaml: invalid decision list")
	candidateID      = regexp.MustCompile("^(LNK|MIS|GRP)-[a-f0-9]{12}$")
	shaPattern       = regexp.MustCompile("^[a-fA-F0-9]{64}$")
)

// ParseDecisions rejects extra documents, implicit scalar conversions, aliases,
// merge keys and duplicate fields. Never include raw human input in errors.
func ParseDecisions(data []byte) ([]Decision, error) {
	if !utf8.Valid(data) {
		return nil, invalidDecisions
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc, extra yaml.Node
	if dec.Decode(&doc) != nil || len(doc.Content) != 1 || dec.Decode(&extra) != io.EOF {
		return nil, invalidDecisions
	}
	root := doc.Content[0]
	if root.Kind != yaml.SequenceNode || root.ShortTag() != "!!seq" || root.Anchor != "" {
		return nil, invalidDecisions
	}
	var decisions []Decision

	for _, entry := range root.Content {
		if entry.Kind != yaml.MappingNode || entry.ShortTag() != "!!map" || entry.Anchor != "" {
			return nil, invalidDecisions
		}
		var d Decision
		fields := map[string]*string{"id": &d.ID, "decision": &d.Decision, "by": &d.By, "date": &d.Date, "candidate_sha256": &d.CandidateSHA256, "reason": &d.Reason}
		for i := 0; i < len(entry.Content); i += 2 {
			k, v := entry.Content[i], entry.Content[i+1]
			dst := fields[k.Value]
			date := k.Value == "date" && v.ShortTag() == "!!timestamp"
			// YAML may infer a number for a plain, all-digit digest. Keep
			// its original spelling, including leading zeros.
			hex := k.Value == "candidate_sha256" && v.Style == 0 && shaPattern.MatchString(v.Value)
			if dst == nil || k.ShortTag() != "!!str" || k.Anchor != "" ||
				v.Kind != yaml.ScalarNode || v.Anchor != "" || (v.ShortTag() != "!!str" && !date && !hex) {
				return nil, invalidDecisions
			}
			*dst = v.Value
			delete(fields, k.Value)
		}
		decisions = append(decisions, d)
	}
	if err := validateDecisions(decisions); err != nil {
		return nil, err
	}
	return decisions, nil
}

func validateDecisions(decisions []Decision) error {
	seen := map[string]bool{}
	for _, d := range decisions {
		_, err := time.Parse(time.DateOnly, d.Date)
		if err != nil || seen[d.ID] || !candidateID.MatchString(d.ID) ||
			!shaPattern.MatchString(d.CandidateSHA256) || strings.TrimSpace(d.By) == "" ||
			(d.Decision != "accept" && d.Decision != "reject") {
			return invalidDecisions
		}
		seen[d.ID] = true
	}
	return nil
}

// Decisions always refer to the pre-review candidate. Keep that fingerprint
// when presenting an accepted link or a human reason for a waiver.
func (e *engine) review(c *Candidate) bool {
	c.CandidateSHA256 = CandidateSHA256(*c)
	d, ok := e.decisions[c.ID]
	if !ok {
		return true
	}
	delete(e.decisions, c.ID)
	if !strings.EqualFold(d.CandidateSHA256, c.CandidateSHA256) {
		e.result.Recheck = append(e.result.Recheck, d)
		return true
	}
	if d.Decision == "reject" {
		e.result.Rejected = append(e.result.Rejected, d)
		if c.Origin == "rule:R7" || c.Origin == "rule:R3" {
			c.Reason = d.Reason
			e.result.Waived = append(e.result.Waived, *c)
		}
		return false
	}
	e.result.Accepted = append(e.result.Accepted, d)
	if strings.HasPrefix(c.ID, "LNK-") || strings.HasPrefix(c.ID, "GRP-") {
		c.Basis = "fact"
	}
	return true
}
