package task

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"kl/internal/model"
	"kl/internal/validate"
)

var idSlot = regexp.MustCompile(`\{(kind|feature|num(:[0-9]+)?)\}`)

func (d Draft) candidateID(cfg *validate.Config, number int) (string, error) {
	template := cfg.IDs
	if template == "" {
		template = "{kind}-{feature}-{num:03}"
	}
	var invalid bool
	id := idSlot.ReplaceAllStringFunc(template, func(slot string) string {
		switch slot {
		case "{kind}":
			return cfg.Kinds[d.Kind]
		case "{feature}":
			return d.Feature
		case "{num}":
			return strconv.Itoa(number)
		default:
			width, err := strconv.Atoi(slot[5 : len(slot)-1])
			// MatchID uses Go regexp, which limits counted repetitions to 1000.
			if err != nil || width > 1000 || width < len(strconv.Itoa(number)) {
				invalid = true
				return ""
			}
			return fmt.Sprintf("%0*d", width, number)
		}
	})
	if invalid || !filepath.IsLocal(id) || strings.ContainsAny(id, "/\\\x00") {
		return "", errors.New("invalid candidate ID or number overflow")
	}
	return id, nil
}

// Keep parser-only line fields out of the YAML.
type citation struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Loc    string `json:"loc"`
	Quote  string `json:"quote"`
}

type frontmatter struct {
	ID, Kind, Title    string
	VerificationStatus string `yaml:"verification_status"`
	Basis              string
	Evidence           []citation
	Links              []validate.Link
}

func (d Draft) candidate(cfg *validate.Config, doc model.Document, number int) (string, []byte, error) {
	id, err := d.candidateID(cfg, number)
	if err != nil {
		return "", nil, err
	}
	fm := frontmatter{
		ID: id, Kind: d.Kind, Title: d.Title, VerificationStatus: "unverified_candidate",
		Basis: d.Basis, Links: []validate.Link{},
	}
	for _, e := range d.Evidence {
		fm.Evidence = append(fm.Evidence, citation{e.Source, e.Path, e.SHA256, e.Loc, e.Quote})
	}
	header, err := yaml.Marshal(fm)
	if err != nil {
		return "", nil, err
	}
	data := []byte("---\n" + string(header) + "---\n" + d.Body)
	item, issues := validate.ParseItem(id+".md", data, cfg)
	if len(issues) == 0 {
		issues = validate.ValidateAgainstDocuments([]*validate.Item{item}, []model.Document{doc})
	}
	if len(issues) > 0 {
		return "", nil, errors.New(issues[0].String())
	}
	if item.ID != id || item.Kind != d.Kind || item.Title != d.Title ||
		item.VerificationStatus != fm.VerificationStatus || item.Basis != d.Basis ||
		item.Body != d.Body || len(item.Links) != 0 || len(item.Evidence) != len(d.Evidence) {
		return "", nil, errors.New("candidate changed during round trip")
	}
	for i, e := range item.Evidence {
		e.Line = 0
		if e != d.Evidence[i] {
			return "", nil, errors.New("evidence changed during round trip")
		}
	}
	return id, data, nil
}
