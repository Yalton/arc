package gate

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
)

// LeaksConfigEnv names a file that replaces the leaks check's default
// configuration (leaks.yaml). It is read from the gate's environment, never
// from the repository being judged.
const LeaksConfigEnv = "ARC_LEAKS_CONFIG"

//go:embed leaks.yaml
var defaultLeaksConfig []byte

// Leak actions, per class and repository visibility.
const (
	leakBlock = "block"
	leakWarn  = "warn"
	leakAllow = "allow"
	leakRule  = "rule" // warn before warn_until, block from it
)

type leaksConfig struct {
	WarnUntil string       `yaml:"warn_until"`
	SkipFiles []string     `yaml:"skip_files"`
	Names     *leakNames   `yaml:"names"`
	Commits   *leakCommits `yaml:"commits"`
	Classes   []leakClass  `yaml:"classes"`

	warnUntil time.Time
}

type leakNames struct {
	Says    string `yaml:"says"`
	Env     string `yaml:"env"`
	Public  string `yaml:"public"`
	Private string `yaml:"private"`
}

type leakClass struct {
	ID       string        `yaml:"id"`
	Says     string        `yaml:"says"`
	Fix      string        `yaml:"fix"`
	Public   string        `yaml:"public"`
	Private  string        `yaml:"private"`
	Patterns []leakPattern `yaml:"patterns"`
	// Prefixes are workstation path prefixes (host-path) beyond the home
	// directories in the patterns, e.g. the /data mount. Env names a variable whose
	// lines add to them, one prefix per line, as the names list does; unset
	// means the prefixes alone. Both are optional.
	Prefixes []string `yaml:"prefixes"`
	Env      string   `yaml:"env"`
	// Messages lets the class also judge commit message bodies (with --base
	// in a public repository). Optional; false for most classes.
	Messages bool `yaml:"messages"`

	RejectBefore string   `yaml:"reject_before"`
	RejectAfter  string   `yaml:"reject_after"`
	AllowValues  []string `yaml:"allow_values"`
	AllowPaths   []string `yaml:"allow_paths"`
	Stopwords    []string `yaml:"stopwords"`
	AllowFiles   []string `yaml:"allow_files"`
	WarnFiles    []string `yaml:"warn_files"`

	before, after *regexp.Regexp
	allowValues   []*regexp.Regexp
	allowPaths    []*regexp.Regexp
}

// leakPattern is one rule of a class. The value judged by entropy and the
// allow lists is capture group Group, or with Group 0 the first non-empty
// group, or the whole match when the pattern has no group (gitleaks'
// secretGroup). Keywords, when set, must appear in the line (any case);
// Path, when set, is a regular expression the file path must match.
type leakPattern struct {
	ID          string   `yaml:"id"`
	Pattern     string   `yaml:"pattern"`
	Group       int      `yaml:"group"`
	Entropy     float64  `yaml:"entropy"`
	Keywords    []string `yaml:"keywords"`
	Path        string   `yaml:"path"`
	AllowValues []string `yaml:"allow_values"`
	AllowPaths  []string `yaml:"allow_paths"`

	re          *regexp.Regexp
	path        *regexp.Regexp
	allowValues []*regexp.Regexp
	allowPaths  []*regexp.Regexp
}

// loadLeaksConfig reads the file named by LeaksConfigEnv, or the default.
// Any problem is an error: a check that cannot read its rules never passes.
func loadLeaksConfig(getenv func(string) string) (*leaksConfig, error) {
	data, src := defaultLeaksConfig, "built-in leaks.yaml"
	if p := getenv(LeaksConfigEnv); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("leaks: %s: %w", LeaksConfigEnv, err)
		}
		data, src = b, p
	}
	cfg, err := parseLeaksConfig(data)
	if err != nil {
		return nil, fmt.Errorf("leaks: %s: %w", src, err)
	}
	return cfg, nil
}

func parseLeaksConfig(data []byte) (*leaksConfig, error) {
	var cfg leaksConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, err
	}
	if cfg.WarnUntil != "" {
		t, err := time.Parse("2006-01-02", cfg.WarnUntil)
		if err != nil {
			return nil, fmt.Errorf("warn_until: %w", err)
		}
		cfg.warnUntil = t
	}
	if err := checkGlobs("skip_files", cfg.SkipFiles); err != nil {
		return nil, err
	}
	if n := cfg.Names; n != nil {
		if n.Env == "" {
			return nil, fmt.Errorf("names.env is empty")
		}
		if err := checkActions("names", n.Public, n.Private); err != nil {
			return nil, err
		}
	}
	if cfg.Commits != nil {
		if err := cfg.Commits.compile(); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for i := range cfg.Classes {
		c := &cfg.Classes[i]
		if c.ID == "" || seen[c.ID] {
			return nil, fmt.Errorf("classes[%d]: missing or repeated id %q", i, c.ID)
		}
		seen[c.ID] = true
		if err := c.compile(); err != nil {
			return nil, fmt.Errorf("classes[%s]: %w", c.ID, err)
		}
	}
	return &cfg, nil
}

func (c *leakClass) compile() error {
	if err := checkActions(c.ID, c.Public, c.Private); err != nil {
		return err
	}
	if len(c.Patterns) == 0 {
		return fmt.Errorf("no patterns")
	}
	var err error
	for i := range c.Patterns {
		p := &c.Patterns[i]
		if p.ID == "" {
			return fmt.Errorf("patterns[%d]: missing id", i)
		}
		if err := p.compile(); err != nil {
			return fmt.Errorf("patterns[%s]: %w", p.ID, err)
		}
	}
	if c.allowValues, err = compileAll("allow_values", c.AllowValues); err != nil {
		return err
	}
	if c.allowPaths, err = compileAll("allow_paths", c.AllowPaths); err != nil {
		return err
	}
	for i, w := range c.Stopwords {
		c.Stopwords[i] = strings.ToLower(w)
	}
	if c.before, err = optionalRegexp("reject_before", c.RejectBefore); err != nil {
		return err
	}
	if c.after, err = optionalRegexp("reject_after", c.RejectAfter); err != nil {
		return err
	}
	if err := checkGlobs("allow_files", c.AllowFiles); err != nil {
		return err
	}
	for i, p := range c.Prefixes {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("prefixes[%d]: empty prefix", i)
		}
	}
	if err := checkGlobs("warn_files", c.WarnFiles); err != nil {
		return err
	}
	return nil
}

func (p *leakPattern) compile() error {
	var err error
	if p.re, err = regexp.Compile(p.Pattern); err != nil {
		return err
	}
	if p.Group < 0 || p.Group > p.re.NumSubexp() {
		return fmt.Errorf("group %d: the pattern has %d group(s)", p.Group, p.re.NumSubexp())
	}
	if p.path, err = optionalRegexp("path", p.Path); err != nil {
		return err
	}
	for i, k := range p.Keywords {
		p.Keywords[i] = strings.ToLower(k)
	}
	if p.allowValues, err = compileAll("allow_values", p.AllowValues); err != nil {
		return err
	}
	p.allowPaths, err = compileAll("allow_paths", p.AllowPaths)
	return err
}

func optionalRegexp(key, expr string) (*regexp.Regexp, error) {
	if expr == "" {
		return nil, nil
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return re, nil
}

func compileAll(key string, exprs []string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, e := range exprs {
		re, err := regexp.Compile(e)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out = append(out, re)
	}
	return out, nil
}

func checkActions(id string, actions ...string) error {
	for _, a := range actions {
		switch a {
		case leakBlock, leakWarn, leakAllow, leakRule:
		default:
			return fmt.Errorf("%s: action %q is not block, warn, allow or rule", id, a)
		}
	}
	return nil
}

func checkGlobs(key string, globs []string) error {
	for _, g := range globs {
		if !doublestar.ValidatePattern(g) {
			return fmt.Errorf("%s: bad glob %q", key, g)
		}
	}
	return nil
}

// action resolves a class action for the day: rule warns before warn_until.
func (cfg *leaksConfig) action(policy string, now time.Time) string {
	if policy != leakRule {
		return policy
	}
	if !cfg.warnUntil.IsZero() && now.Before(cfg.warnUntil) {
		return leakWarn
	}
	return leakBlock
}
