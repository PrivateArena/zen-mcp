package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"zen-mcp/internal/mcpcfg"
)

type pathCandidate struct {
	path  string
	score int
}

type candidateEntry struct {
	score  int
	exists bool
}

type PathResolver struct {
	aliasMap   map[string]string
	candidates map[string]candidateEntry
	cwd        string
}

func NewPathResolver(aliasMap map[string]string, cwd string) *PathResolver {
	return &PathResolver{aliasMap: aliasMap, candidates: map[string]candidateEntry{}, cwd: cwd}
}

// LoadAliasMap builds the alias map from map.json: every registered full path
// maps to itself and to its base name, so both `cd /full/path` and `cd zen-mcp`
// resolve.
func LoadAliasMap() map[string]string {
	data, err := os.ReadFile(mcpcfg.MapFilePath())
	if err != nil {
		return map[string]string{}
	}
	aliasMap := map[string]string{}
	for _, fullPath := range orderedMapKeys(data) {
		aliasMap[fullPath] = fullPath
		base := filepath.Base(fullPath)
		if base != "" {
			aliasMap[base] = fullPath
		}
	}
	return aliasMap
}

// orderedMapKeys returns the top-level keys of a JSON object in file order.
// Object key order in map.json is significant: duplicate base names resolve to
// the last registered path.
func orderedMapKeys(data []byte) []string {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			break
		}
		if k, ok := key.(string); ok {
			keys = append(keys, k)
		}
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
	}
	return keys
}

// Resolve resolves a workspace input to an existing root directory:
//  1. exact alias hit (registered full path or base name) when the target exists;
//  2. the literal path — the absolute input itself, or the cwd-joined relative
//     input — when it exists on disk;
//  3. path-like inputs (absolute, or containing a path separator) stop here:
//     an explicit path only ever resolves to what it literally names;
//  4. name-like inputs get base-name alias and scored fuzzy matching against
//     registered basenames.
//
// Equal-scoring candidates are broken deterministically by path order.
func (p *PathResolver) Resolve(input string) (string, bool) {
	if exact, ok := p.aliasMap[input]; ok && exists(exact) {
		return exact, true
	}

	resolvedFromCwd := input
	if !filepath.IsAbs(input) {
		resolvedFromCwd = filepath.Join(p.cwd, input)
	}
	if exists(resolvedFromCwd) {
		return resolvedFromCwd, true
	}

	if isPathLike(input) {
		return "", false
	}

	base := filepath.Base(input)
	if basMatch, ok := p.aliasMap[base]; ok && exists(basMatch) {
		return basMatch, true
	}

	lowered := strings.ToLower(input)
	tokens := p.tokenize(lowered)
	var scored []pathCandidate
	for fullPath := range p.aliasMap {
		b := strings.ToLower(filepath.Base(fullPath))
		switch {
		case b == lowered:
			scored = append(scored, pathCandidate{path: fullPath, score: 100})
		case strings.HasPrefix(b, lowered):
			scored = append(scored, pathCandidate{path: fullPath, score: 80})
		case strings.Contains(b, lowered):
			scored = append(scored, pathCandidate{path: fullPath, score: 60})
		case len(tokens) > 0:
			bTokens := p.tokenize(b)
			matchCount := 0
			for _, t := range tokens {
				for _, bt := range bTokens {
					if t == bt {
						matchCount++
						break
					}
				}
			}
			if matchCount > 0 {
				scored = append(scored, pathCandidate{path: fullPath, score: 20 + matchCount*10})
			}
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].path < scored[j].path
	})
	for _, c := range scored {
		if c.score > 0 && exists(c.path) {
			return c.path, true
		}
	}

	return "", false
}

// isPathLike reports whether the input reads as a filesystem path rather than
// a project name. Absolute inputs and inputs carrying a path separator are
// explicit requests: they must resolve to what they literally name, never to
// a fuzzy guess — a token overlap with a registered basename (the `tts` in
// `/x/tts-stacks` matching `zen-tts`) must not redirect to another directory.
// Spaces and dashes stay name characters, so multi-word queries like
// `server mcp` remain a feature.
func isPathLike(input string) bool {
	return filepath.IsAbs(input) || strings.ContainsRune(input, '/') || strings.ContainsRune(input, '\\')
}

// tokenize splits a query into lowercase word tokens. Spaces are separators so
// multi-word queries like `server mcp` can match tokenized basenames.
func (p *PathResolver) tokenize(input string) []string {
	parts := strings.FieldsFunc(strings.ToLower(input), func(r rune) bool {
		switch r {
		case '-', '_', '/', '\\', ' ':
			return true
		}
		return false
	})
	return parts
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
