package domainreview

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

const reviewLife = 2 * time.Minute

var errInput = errors.New("invalid local review command or rule")
var errReview = errors.New("no matching live review; start a fresh preview")
var errControls = errors.New("control mismatch or missing positive/independent negative sample")

type counts struct {
	WouldDeny, Unmatched, Excepted, Unrecognized, NotConfigured uint64
	ByRule                                                      map[uint16]uint64
}
type draft struct {
	cp               dp.LocalCheckpoint
	bound            dp.LocalReviewBinding
	op               dp.LocalReviewOperation
	policy           *dp.Policy
	token            string
	until            time.Time
	positives        map[uint16]bool
	exceptions       map[string]bool
	negative, failed bool
}
type session struct {
	store  ledger
	now    func() time.Time
	active string
	counts counts
	review *draft
}
type summary struct {
	Mode             string
	DNSInstalled     bool
	RevisionVersion  string
	SimulatedMatches counts
	// Nil means unmeasured, not zero refusals or verified protection.
	ActualDNSRefusals *uint64
}

func (s *session) inspect() (dp.LocalCheckpoint, error) {
	cp, err := s.store.load()
	if err != nil {
		return cp, err
	}
	current := versionID(cp)
	if s.active != current {
		s.review = nil
		s.active = current
		s.counts = counts{ByRule: make(map[uint16]uint64)}
	}
	return cp, nil
}
func ruleConfig(fields []string) (dp.Config, error) {
	if len(fields) == 0 {
		return dp.Config{}, nil
	}
	cfg := dp.Config{Enabled: true}
	if len(fields) > dp.MaxRules {
		return cfg, errInput
	}
	for _, part := range fields {
		key, name, ok := strings.Cut(part, ":")
		if !ok {
			return cfg, errInput
		}
		switch key {
		case "exact":
			cfg.Rules = append(cfg.Rules, dp.Rule{Name: name, Scope: dp.Exact})
		case "below":
			cfg.Rules = append(cfg.Rules, dp.Rule{Name: name, Scope: dp.Descendants})
		case "except":
			cfg.Exceptions = append(cfg.Exceptions, name)
		default:
			return cfg, errInput
		}
	}
	return cfg, nil
}
func (s *session) prepare(cp dp.LocalCheckpoint, args []string, op dp.LocalReviewOperation) (any, error) {
	s.review = nil
	if len(args) < 1 || args[0] != versionID(cp) {
		return nil, errConflict
	}
	base, err := cp.Anchor()
	if err != nil {
		return nil, err
	}
	var next dp.LocalCheckpoint
	switch op {
	case dp.ReviewLocalEdit:
		cfg, e := ruleConfig(args[1:])
		if e != nil {
			return nil, e
		}
		next, err = dp.PrepareLocalChange(cp, base, cfg)
	case dp.ReviewLocalRollback:
		if len(args) != 1 {
			return nil, errInput
		}
		next, err = dp.PrepareLocalRollback(cp, base)
	default:
		return nil, errInput
	}
	if err != nil {
		return nil, err
	}
	if next.Current.Version == cp.Current.Version {
		return nil, errors.New("unchanged rule list")
	}
	p, err := dp.Compile(next.Current.Config)
	if err != nil {
		return nil, err
	}
	binding, err := dp.BindLocalReview(cp, next, op)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	t := hex.EncodeToString(nonce[:])
	s.review = &draft{cp: next, bound: binding, op: op, policy: p, token: t, until: s.now().Add(reviewLife), positives: map[uint16]bool{}, exceptions: map[string]bool{}}
	// Names appear in owner-only review, never in stats or per-query logs.
	return struct {
		Token, Target  string
		List           dp.Config
		ExpiresSeconds int
	}{t, versionID(next), next.Current.Config, int(reviewLife.Seconds())}, nil
}
func (s *session) validDraft(args []string) (*draft, error) {
	d := s.review
	if d == nil || len(args) == 0 || d.token != args[0] || !s.now().Before(d.until) {
		s.review = nil
		return nil, errReview
	}
	return d, nil
}
func (s *session) check(args []string) (any, error) {
	if len(args) != 3 {
		return nil, errInput
	}
	d, err := s.validDraft(args)
	if err != nil {
		return nil, err
	}
	m := d.policy.MatchDNSName(args[2])
	ok := false
	switch args[1] {
	case "deny":
		if m.Outcome == dp.WouldDeny {
			d.positives[m.RuleID] = true
			ok = true
		}
	case "allow":
		switch m.Outcome {
		case dp.Unmatched:
			d.negative = true
			ok = true
		case dp.Excepted:
			d.exceptions[strings.ToLower(strings.TrimSuffix(args[2], "."))] = true
			ok = true
		case dp.NotConfigured:
			d.negative = true
			ok = true
		}
	default:
		return nil, errInput
	}
	if !ok {
		d.failed = true
		return nil, errControls
	}
	return struct {
		OfflineControl string
		Rule           uint16
	}{"expected-match", m.RuleID}, nil
}
func (s *session) confirm(cp dp.LocalCheckpoint, args []string) (any, error) {
	d, err := s.validDraft(args)
	s.review = nil
	if err != nil {
		return nil, err
	}
	if len(args) != 2 || args[1] != versionID(d.cp) {
		return nil, errReview
	}
	if d.failed || !d.negative || len(d.positives) != len(d.cp.Current.Config.Rules) || len(d.exceptions) != len(d.cp.Current.Config.Exceptions) {
		return nil, errControls
	}
	if err = dp.CheckLocalReview(d.bound, cp, d.cp, d.op); err != nil {
		return nil, err
	}
	if err = s.store.append(cp, d.cp); err != nil {
		return nil, err
	}
	return struct {
		SavedLocalVersion string
		DNSInstalled      bool
	}{versionID(d.cp), false}, nil
}
func bump(v uint64) uint64 {
	if v == math.MaxUint64 {
		return v
	}
	return v + 1
}
func (s *session) run(args []string) (any, error) {
	if len(args) == 0 {
		return nil, errInput
	}
	cp, err := s.inspect()
	if err != nil {
		return nil, err
	}
	tail := args[1:]
	switch args[0] {
	case "show":
		if len(tail) != 0 {
			return nil, errInput
		}
		return struct {
			Current  string
			Rules    dp.Config
			Prior    string
			HasPrior bool
		}{versionID(cp), cp.Current.Config, func() string {
			if cp.Previous == nil {
				return ""
			}
			return showVersion(cp.Previous.Version)
		}(), cp.Previous != nil}, nil
	case "edit":
		return s.prepare(cp, tail, dp.ReviewLocalEdit)
	case "rollback":
		return s.prepare(cp, tail, dp.ReviewLocalRollback)
	case "check":
		return s.check(tail)
	case "confirm":
		return s.confirm(cp, tail)
	case "cancel":
		if len(tail) != 0 {
			return nil, errInput
		}
		s.review = nil
		return "cancelled", nil
	case "sample":
		if len(tail) != 2 || tail[0] != versionID(cp) {
			return nil, errConflict
		}
		p, err := dp.Compile(cp.Current.Config)
		if err != nil {
			return nil, err
		}
		m := p.MatchDNSName(tail[1])
		switch m.Outcome {
		case dp.WouldDeny:
			s.counts.WouldDeny = bump(s.counts.WouldDeny)
			s.counts.ByRule[m.RuleID] = bump(s.counts.ByRule[m.RuleID])
		case dp.Unmatched:
			s.counts.Unmatched = bump(s.counts.Unmatched)
		case dp.Excepted:
			s.counts.Excepted = bump(s.counts.Excepted)
		case dp.Unrecognized:
			s.counts.Unrecognized = bump(s.counts.Unrecognized)
		case dp.NotConfigured:
			s.counts.NotConfigured = bump(s.counts.NotConfigured)
		}
		return "synthetic-sample-counted", nil
	case "stats":
		if len(tail) != 0 {
			return nil, errInput
		}
		return summary{"local-simulation-only", false, versionID(cp), s.counts, nil}, nil
	default:
		return nil, errInput
	}
}

// Run serves an explicit local administrative command over its caller's pipes.
// It registers no service, listener, DNS, or forwarding hook. The owner must
// supply a dedicated, OS-access-controlled directory for these local records.
func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 2 || !filepath.IsAbs(args[0]) || len(args[1]) != 32 {
		return errors.New("usage: strict-domain-review <absolute-private-directory> <32-hex-local-scope>")
	}
	raw, err := hex.DecodeString(args[1])
	if err != nil {
		return errInput
	}
	var sc dp.LocalScope
	copy(sc[:], raw)
	if _, err = dp.NewLocalCheckpoint(sc); err != nil {
		return err
	}
	info, err := os.Lstat(args[0])
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("existing private state directory required")
	}
	root, err := os.OpenRoot(args[0])
	if err != nil {
		return err
	}
	defer root.Close()
	s := &session{store: ledger{root, sc}, now: time.Now}
	if _, err = s.inspect(); err != nil {
		return err
	}
	scn := bufio.NewScanner(in)
	scn.Buffer(make([]byte, 4096), 128<<10)
	enc := json.NewEncoder(out)
	for scn.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		args := strings.Fields(scn.Text())
		if len(args) == 0 {
			continue
		}
		data, err := s.run(args)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if err = enc.Encode(struct {
			OK     bool
			Result any
			Error  string
		}{msg == "", data, msg}); err != nil {
			return fmt.Errorf("write review response: %w", err)
		}
	}
	return scn.Err()
}
