package grammar

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
)

// seedText is the embedded grammar and construction bootstrap, the first
// curriculum in data. The engine carries no grammar content; this file is
// where the seed lives, and the daemon writes it into starter memory on first
// run, after which the memory copy competes with lived usage.
//
//go:embed seed.txt
var seedText string

// parseSeed reads the bootstrap into parameters: one per line, tab-separated
// key, value, language, and category, with blank lines and # comments
// skipped. Every entry enters at full weight, the ceiling the weighted
// competition in memory bends from.
func parseSeed() []Param {
	g, c, _ := ParsePackStrict(seedText)
	out := make([]Param, 0, len(g)+len(c))
	out = append(out, g...)
	out = append(out, c...)
	return out
}

// ParsePackStrict parses a TSV language pack (same format as seed.txt:
// key\tvalue\tlang[\tcategory], skipping blank lines and # comments) into
// grammar parameters and construction parameters. It returns an error if any
// non-comment line has fewer than 3 tab-separated columns or an empty key/lang.
func ParsePackStrict(tsv string) (grammarParams, constructionParams []Param, err error) {
	lines := strings.Split(tsv, "\n")
	for idx, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 4)
		if len(f) < 3 {
			return nil, nil, fmt.Errorf("line %d: expected at least 3 tab-separated columns (key, value, lang), got %d", idx+1, len(f))
		}
		key := strings.TrimSpace(f[0])
		lang := strings.TrimSpace(f[2])
		if key == "" || lang == "" {
			return nil, nil, fmt.Errorf("line %d: key and lang must be non-empty", idx+1)
		}
		cat := ""
		if len(f) == 4 {
			cat = strings.TrimSpace(f[3])
		}
		p := Param{Key: key, Value: f[1], Lang: lang, Category: cat, Weight: 1.0}
		if isConstruction(key) {
			constructionParams = append(constructionParams, p)
		} else {
			grammarParams = append(grammarParams, p)
		}
	}
	return grammarParams, constructionParams, nil
}

var seedOnce = sync.OnceValue(parseSeed)

// isConstruction reports whether a seed key carries a construction rather
// than a grammar parameter: an answer template (cxn), an argument-structure
// construction (acxn), or a code construction (code). All of the construction
// inventory rides the construction nodes, leaving the curriculum the engine
// proper.
func isConstruction(key string) bool {
	return strings.HasPrefix(key, "cxn:") ||
		strings.HasPrefix(key, "acxn:") ||
		strings.HasPrefix(key, "code:")
}

// CodeConstructions returns the programming-language half of the seed, the code
// entries written into starter memory beside the rest. Each key is
// "code:<name>" and the value is "<symbol> <word>", the operator and the word
// that teach the operation, two surfaces of one computation.
func CodeConstructions() []Param {
	var out []Param
	for _, p := range seedOnce() {
		if strings.HasPrefix(p.Key, "code:") {
			out = append(out, p)
		}
	}
	return out
}

// Curriculum returns the grammar half of the seed, every parameter but the
// constructions, the first curriculum the daemon writes into starter memory.
// The closed class, sortals, event verbs, principal parts, word order, suffix
// recipes, and the declarative grammar all ride here; once seeded, the engine
// reads the memory copy.
func Curriculum() []Param {
	var out []Param
	for _, p := range seedOnce() {
		if !isConstruction(p.Key) {
			out = append(out, p)
		}
	}
	return out
}

// Constructions returns the construction half of the seed, both the answer
// templates and the argument-structure constructions, written into starter
// memory beside the grammar parameters. Once seeded, the engine reads the
// memory copy, and a taught or induced construction competes with these by
// weight.
func Constructions() []Param {
	var out []Param
	for _, p := range seedOnce() {
		if isConstruction(p.Key) {
			out = append(out, p)
		}
	}
	return out
}
