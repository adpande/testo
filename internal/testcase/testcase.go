package testcase

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Frontmatter struct {
	Name            string   `yaml:"name"`
	URL             string   `yaml:"url"`
	MaxSteps        int      `yaml:"max_steps"`
	Order           *int     `yaml:"order"`
	Session         *bool    `yaml:"session"`
	Parallel        *bool    `yaml:"parallel"`
	Visual          *bool    `yaml:"visual"`
	VisualThreshold *float64 `yaml:"visual_threshold"`
}

type GroupConfig struct {
	SharedSession *bool `yaml:"shared_session"`
	Parallel      *bool `yaml:"parallel"`
}

type TestCase struct {
	ID                 string
	Group              string
	Order              int
	HasOrder           bool
	FilePath           string
	Name               string
	URL                string
	MaxSteps           int
	Session            *bool
	GroupSharedSession *bool
	Parallel           *bool
	GroupParallel      *bool
	Visual             *bool
	VisualThreshold    *float64
	Body               string
}

// GroupLabel returns a display name for a test case group.
func GroupLabel(group string) string {
	if strings.TrimSpace(group) == "" {
		return "(root)"
	}
	return group
}

// Load loads a single markdown test case file or all *.md files under a directory.
func Load(target string) ([]TestCase, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, fmt.Errorf("stat test target %q: %w", target, err)
	}
	if !info.IsDir() {
		tc, err := ParseFile(target)
		if err != nil {
			return nil, err
		}
		return []TestCase{tc}, nil
	}
	return LoadDir(target)
}

// LoadDir walks dir recursively and parses all markdown (*.md) test case files,
// assigning each test case a Group based on its relative subdirectory path.
func LoadDir(dir string) ([]TestCase, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".md") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan testcases directory %q: %w", dir, err)
	}

	groupConfigs := make(map[string]GroupConfig)
	cases := make([]TestCase, 0, len(paths))
	for _, p := range paths {
		tc, err := parseFileWithBase(p, dir)
		if err != nil {
			return nil, err
		}
		if tc.Group != "" {
			gc, ok := groupConfigs[tc.Group]
			if !ok {
				loaded, gErr := loadGroupConfig(dir, tc.Group)
				if gErr != nil {
					return nil, gErr
				}
				gc = loaded
				groupConfigs[tc.Group] = gc
			}
			tc.GroupSharedSession = gc.SharedSession
			tc.GroupParallel = gc.Parallel
		}
		cases = append(cases, tc)
	}

	sort.Slice(cases, func(i, j int) bool {
		if cmp := compareGroupPaths(cases[i].Group, cases[j].Group); cmp != 0 {
			return cmp < 0
		}
		if cases[i].HasOrder != cases[j].HasOrder {
			return cases[i].HasOrder
		}
		if cases[i].HasOrder && cases[i].Order != cases[j].Order {
			return cases[i].Order < cases[j].Order
		}
		return cases[i].FilePath < cases[j].FilePath
	})

	return cases, nil
}

// FilterByGroup returns test cases belonging to group or any nested subgroup under it.
func FilterByGroup(cases []TestCase, group string) []TestCase {
	g := normalizeGroup(group)
	if g == "" {
		return cases
	}
	prefix := g + "/"
	filtered := make([]TestCase, 0, len(cases))
	for _, tc := range cases {
		if tc.Group == g || strings.HasPrefix(tc.Group, prefix) {
			filtered = append(filtered, tc)
		}
	}
	return filtered
}

// ParseFile reads a markdown test case with optional YAML frontmatter delimited by "---".
func ParseFile(path string) (TestCase, error) {
	return parseFileWithBase(path, "")
}

func parseFileWithBase(path string, baseDir string) (TestCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return TestCase{}, fmt.Errorf("read testcase %q: %w", path, err)
	}

	fmText, body := splitFrontmatter(string(raw))
	var fm Frontmatter
	if fmText != "" {
		if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
			return TestCase{}, fmt.Errorf("parse frontmatter in %q: %w", path, err)
		}
	}

	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	id := stem
	group := ""

	if baseDir != "" {
		if rel, err := filepath.Rel(baseDir, path); err == nil {
			relSlash := filepath.ToSlash(rel)
			relDir := filepath.ToSlash(filepath.Dir(rel))
			if relDir != "." && relDir != "" {
				group = relDir
			}
			id = strings.TrimSuffix(relSlash, filepath.Ext(relSlash))
		}
	}

	order, hasOrder, cleanStem := extractOrderPrefix(stem)
	if fm.Order != nil {
		order = *fm.Order
		hasOrder = true
	}

	name := strings.TrimSpace(fm.Name)
	if name == "" {
		if hasOrder && cleanStem != "" {
			name = cleanStem
		} else {
			name = stem
		}
	}

	body = strings.TrimSpace(body)
	if body == "" {
		return TestCase{}, fmt.Errorf("testcase %q has empty instructions", path)
	}

	return TestCase{
		ID:       id,
		Group:    group,
		Order:    order,
		HasOrder: hasOrder,
		FilePath: path,
		Name:     name,
		URL:      strings.TrimSpace(fm.URL),
		MaxSteps: fm.MaxSteps,
		Session:         fm.Session,
		Parallel:        fm.Parallel,
		Visual:          fm.Visual,
		VisualThreshold: fm.VisualThreshold,
		Body:            body,
	}, nil
}

// loadGroupConfig checks optional group.yaml in the group directory
// (and parent group directories) for shared_session and parallel overrides.
func loadGroupConfig(baseDir, group string) (GroupConfig, error) {
	var merged GroupConfig
	parts := strings.Split(group, "/")
	for i := len(parts); i >= 1; i-- {
		dir := filepath.Join(baseDir, filepath.Join(parts[:i]...))
		cfgPath := filepath.Join(dir, "group.yaml")
		raw, err := os.ReadFile(cfgPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return merged, fmt.Errorf("read group config %q: %w", cfgPath, err)
		}
		var gc GroupConfig
		if err := yaml.Unmarshal(raw, &gc); err != nil {
			return merged, fmt.Errorf("parse group config %q: %w", cfgPath, err)
		}
		if merged.SharedSession == nil && gc.SharedSession != nil {
			merged.SharedSession = gc.SharedSession
		}
		if merged.Parallel == nil && gc.Parallel != nil {
			merged.Parallel = gc.Parallel
		}
		if merged.SharedSession != nil && merged.Parallel != nil {
			break
		}
	}
	return merged, nil
}

// extractOrderPrefix parses leading numeric execution index prefixes such as
// "1_login" or "02-dashboard" and returns (order, hasOrder, remainingName).
func extractOrderPrefix(name string) (int, bool, string) {
	i := 0
	for i < len(name) && name[i] >= '0' && name[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(name) {
		return 0, false, name
	}
	if name[i] != '_' && name[i] != '-' {
		return 0, false, name
	}
	rest := name[i+1:]
	if rest == "" {
		return 0, false, name
	}
	n, err := strconv.Atoi(name[:i])
	if err != nil {
		return 0, false, name
	}
	return n, true, rest
}

// CompareGroupPaths compares two group folder paths segment-by-segment with numeric prefixes.
func CompareGroupPaths(a, b string) int {
	return compareGroupPaths(a, b)
}

func compareGroupPaths(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	pa := strings.Split(a, "/")
	pb := strings.Split(b, "/")
	minLen := len(pa)
	if len(pb) < minLen {
		minLen = len(pb)
	}
	for i := 0; i < minLen; i++ {
		if cmp := compareOrderedSegment(pa[i], pb[i]); cmp != 0 {
			return cmp
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	default:
		return 0
	}
}

func compareOrderedSegment(a, b string) int {
	if a == b {
		return 0
	}
	oa, hasA, _ := extractOrderPrefix(a)
	ob, hasB, _ := extractOrderPrefix(b)
	if hasA != hasB {
		if hasA {
			return -1
		}
		return 1
	}
	if hasA && oa != ob {
		if oa < ob {
			return -1
		}
		return 1
	}
	if a < b {
		return -1
	}
	return 1
}

func normalizeGroup(group string) string {
	g := filepath.ToSlash(strings.TrimSpace(group))
	g = strings.TrimPrefix(g, "./")
	g = strings.Trim(g, "/")
	if g == "." {
		return ""
	}
	return g
}

func splitFrontmatter(content string) (frontmatter string, body string) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", normalized
	}
	rest := normalized[4:]
	idx := strings.Index(rest, "\n---\n")
	if idx >= 0 {
		return rest[:idx], rest[idx+5:]
	}
	if strings.HasSuffix(rest, "\n---") {
		return strings.TrimSuffix(rest, "\n---"), ""
	}
	return "", normalized
}
